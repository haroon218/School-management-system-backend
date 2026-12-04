//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type ageingDTO struct {
	OutstandingMinor int64 `json:"outstanding_minor"`
	CurrentMinor     int64 `json:"current_minor"`
	D1To30Minor      int64 `json:"d1_30_minor"`
	D31To60Minor     int64 `json:"d31_60_minor"`
	D61To90Minor     int64 `json:"d61_90_minor"`
	D90PlusMinor     int64 `json:"d90_plus_minor"`
}

func (a ageingDTO) sum() int64 {
	return a.CurrentMinor + a.D1To30Minor + a.D31To60Minor + a.D61To90Minor + a.D90PlusMinor
}

func TestDashboards(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("dash-school", "owner@dash.test")
	loc, _ := time.LoadLocation("Asia/Karachi") // the school's time zone (signup)
	today := time.Now().In(loc)
	todayStr := today.Format(time.DateOnly)

	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	var tuition uuid.UUID
	for _, h := range heads {
		if h.Code == "TUITION" {
			tuition = h.ID
		}
	}
	var cls struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "G1",
		"lines": []map[string]any{{"fee_head_id": tuition, "amount_minor": 500000}}}, nil), 201, "structure")
	var ali, sara studentDTO
	for _, s := range []struct {
		name string
		dst  *studentDTO
	}{{"Ali", &ali}, {"Sara", &sara}} {
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": s.name, "dob": "2018-01-01", "gender": "male", "admission_date": todayStr,
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID}}, s.dst), 201, "admit "+s.name)
	}

	// An earlier month (already overdue) when the year started before this month, and this month issued today.
	m0, _ := time.Parse(time.DateOnly, start)
	overdue := m0.Format("2006-01") < today.Format("2006-01")
	if overdue {
		a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": m0.Format("2006-01"), "issue_date": start})
	}
	a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": today.Format("2006-01"), "issue_date": todayStr})
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 300000, "mode": "cash"}, nil), 201, "pay ali")
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": sara.ID, "amount_minor": 200000, "mode": "bank_transfer"}, nil), 201, "pay sara")

	var admin struct {
		AsOf     string `json:"as_of"`
		Students struct {
			Active                 int32
			NewAdmissionsThisMonth int32 `json:"new_admissions_this_month"`
		}
		EnrolmentTrend []struct{ Students int32 } `json:"enrolment_trend"`
		Fees           struct {
			BilledThisMonthMinor    int64     `json:"billed_this_month_minor"`
			CollectedThisMonthMinor int64     `json:"collected_this_month_minor"`
			CollectedTodayMinor     int64     `json:"collected_today_minor"`
			Ageing                  ageingDTO `json:"ageing"`
		}
		UpcomingEvents []any `json:"upcoming_events"`
		Currency       string
	}
	expect(t, a.do("GET", "/dashboard/admin", tok, nil, &admin), 200, "admin")
	billed := int64(1000000)
	outstanding := billed - 500000
	if overdue {
		outstanding += 1000000
	}
	if admin.AsOf != todayStr || admin.Students.Active != 2 || admin.Students.NewAdmissionsThisMonth != 2 ||
		len(admin.EnrolmentTrend) != 1 || admin.EnrolmentTrend[0].Students != 2 || admin.Fees.BilledThisMonthMinor != billed ||
		admin.Fees.CollectedTodayMinor != 500000 || admin.Fees.CollectedThisMonthMinor != 500000 ||
		admin.Fees.Ageing.OutstandingMinor != outstanding || admin.Fees.Ageing.sum() != outstanding ||
		admin.UpcomingEvents == nil || admin.Currency != "PKR" {
		t.Fatalf("admin: %+v", admin)
	}

	var acc struct {
		Today struct {
			TotalMinor int64 `json:"total_minor"`
			ByMode     []struct {
				Mode        string
				AmountMinor int64 `json:"amount_minor"`
			} `json:"by_mode"`
		}
		ThisMonthMinor int64     `json:"this_month_minor"`
		Ageing         ageingDTO `json:"ageing"`
		Defaulters     []struct {
			StudentID    uuid.UUID `json:"student_id"`
			OverdueMinor int64     `json:"overdue_minor"`
			DaysOverdue  int       `json:"days_overdue"`
		}
		RecentPayments []struct {
			ReceiptNo string `json:"receipt_no"`
		} `json:"recent_payments"`
	}
	roles := a.roles(tok)
	accTok, _ := a.inviteAndAccept(tok, "acc@dash.test", roles["accountant"].ID)
	expect(t, a.do("GET", "/dashboard/accountant?branch_id="+branch.String(), accTok, nil, &acc), 200, "accountant")
	if acc.Today.TotalMinor != 500000 || len(acc.Today.ByMode) != 2 || acc.Today.ByMode[0].Mode != "cash" ||
		acc.ThisMonthMinor != 500000 || len(acc.RecentPayments) != 2 || acc.Ageing.OutstandingMinor != outstanding {
		t.Fatalf("accountant: %+v", acc)
	}
	if overdue && (len(acc.Defaulters) != 2 || acc.Defaulters[0].OverdueMinor != 500000 || acc.Defaulters[0].DaysOverdue <= 0) {
		t.Fatalf("defaulters: %+v", acc.Defaulters)
	}
	if !overdue && len(acc.Defaulters) != 0 {
		t.Fatalf("defaulters: %+v", acc.Defaulters)
	}

	expect(t, a.do("GET", "/dashboard/admin?branch_id=nope", tok, nil, nil), 400, "bad branch")
	teacherTok, _ := a.inviteAndAccept(tok, "t@dash.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/dashboard/admin", teacherTok, nil, nil), 403, "teacher")
}
