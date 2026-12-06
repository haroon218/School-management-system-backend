//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

// TestFamilyPortal covers the guardian views of fees and attendance (5.1).
func TestFamilyPortal(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("fam-school", "owner@fam.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	m0, _ := time.Parse(time.DateOnly, start)
	month := func(n int) string { return m0.AddDate(0, n, 0).Format("2006-01") }
	expect(t, a.do("PUT", "/branches/"+branch.String()+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")

	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	var tuition uuid.UUID
	for _, h := range heads {
		if h.Code == "TUITION" {
			tuition = h.ID
		}
	}
	var cls, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &sec), 201, "section")
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": cls.ID, "name": "G1",
		"lines": []map[string]any{{"fee_head_id": tuition, "amount_minor": 500000}}}, nil), 201, "structure")
	enrol := map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID}
	var ali, sara studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01",
		"gender": "male", "enrollment": enrol, "guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": "raza@fam.test"}}}}, &ali), 201, "ali")
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Sara", "dob": "2018-01-01",
		"gender": "female", "enrollment": enrol}, &sara), 201, "sara")

	for n := 0; n < 2; n++ {
		if b := a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(n), "issue_date": start}); b.Status != "done" {
			t.Fatalf("batch %d: %+v", n, b)
		}
	}
	var pay paymentDTO
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 700000, "mode": "cash"}, &pay), 201, "pay")
	var sarasInvoices []invoiceDTO
	expect(t, a.do("GET", "/invoices?student_id="+sara.ID.String(), tok, nil, &sarasInvoices), 200, "sara invoices")

	// Today's register: Ali late.
	var daily struct{ Date string }
	expect(t, a.do("GET", "/attendance/daily?branch_id="+branch.String(), tok, nil, &daily), 200, "daily")
	expect(t, a.do("PUT", "/attendance/sections/"+sec.ID.String(), tok, map[string]any{"date": daily.Date, "records": []map[string]any{
		{"student_id": ali.ID, "status": "late", "remarks": "traffic"}}}, nil), 200, "mark")

	// The father signs in.
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@fam.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	ptok := sess.AccessToken

	var fees struct {
		Student      struct{ ID uuid.UUID }
		BalanceMinor int64 `json:"balance_minor"`
		OverdueMinor int64 `json:"overdue_minor"`
		Invoices     []struct {
			ID           uuid.UUID
			BalanceMinor int64 `json:"balance_minor"`
			Status       string
		}
		Payments []struct {
			ID        uuid.UUID
			ReceiptNo string `json:"receipt_no"`
		}
	}
	expect(t, a.do("GET", "/my/fees?student_id="+ali.ID.String(), ptok, nil, &fees), 200, "my fees")
	if fees.Student.ID != ali.ID || fees.BalanceMinor != 300000 || len(fees.Invoices) != 2 || len(fees.Payments) != 1 ||
		fees.Payments[0].ReceiptNo != pay.ReceiptNo || fees.OverdueMinor < 0 || fees.OverdueMinor > 300000 {
		t.Fatalf("my fees: %+v", fees)
	}
	var inv struct {
		ID    uuid.UUID
		Lines []struct {
			NetMinor int64 `json:"net_minor"`
		}
	}
	expect(t, a.do("GET", "/my/fees/invoices/"+fees.Invoices[0].ID.String(), ptok, nil, &inv), 200, "my invoice")
	if inv.ID != fees.Invoices[0].ID || len(inv.Lines) != 1 || inv.Lines[0].NetMinor != 500000 {
		t.Fatalf("my invoice: %+v", inv)
	}
	var receipt paymentDTO
	expect(t, a.do("GET", "/my/fees/payments/"+pay.ID.String(), ptok, nil, &receipt), 200, "my receipt")
	if receipt.ReceiptNo != pay.ReceiptNo || len(receipt.Allocations) != 2 {
		t.Fatalf("my receipt: %+v", receipt)
	}

	// Another family's child stays hidden, and staff routes stay closed.
	expect(t, a.do("GET", "/my/fees?student_id="+sara.ID.String(), ptok, nil, nil), 404, "not my child")
	expect(t, a.do("GET", "/my/fees/invoices/"+sarasInvoices[0].ID.String(), ptok, nil, nil), 404, "not my invoice")
	expect(t, a.do("GET", "/my/fees", ptok, nil, nil), 400, "student required")
	expect(t, a.do("GET", "/invoices?student_id="+ali.ID.String(), ptok, nil, nil), 403, "staff list")

	var att struct {
		Month string
		Today *string
		Days  []struct {
			Date    string
			Status  string
			Remarks *string
		}
		Counts struct{ Late, Total int }
		Year   struct {
			AcademicYear *struct{ ID uuid.UUID } `json:"academic_year"`
			Counts       struct{ Total int }
		}
	}
	expect(t, a.do("GET", "/my/attendance?student_id="+ali.ID.String(), ptok, nil, &att), 200, "my attendance")
	if att.Month != daily.Date[:7] || att.Today == nil || *att.Today != "late" || len(att.Days) != 1 ||
		att.Days[0].Remarks == nil || *att.Days[0].Remarks != "traffic" || att.Counts.Late != 1 ||
		att.Year.AcademicYear == nil || att.Year.Counts.Total != 1 {
		t.Fatalf("my attendance: %+v", att)
	}
	other := "2001-01"
	expect(t, a.do("GET", "/my/attendance?student_id="+ali.ID.String()+"&month="+other, ptok, nil, &att), 200, "other month")
	if att.Month != other || att.Today != nil || len(att.Days) != 0 {
		t.Fatalf("empty month: %+v", att)
	}
	expect(t, a.do("GET", "/my/attendance?student_id="+ali.ID.String()+"&month=March", ptok, nil, nil), 400, "bad month")
	expect(t, a.do("GET", "/my/attendance?student_id="+sara.ID.String(), ptok, nil, nil), 404, "not my child")
}
