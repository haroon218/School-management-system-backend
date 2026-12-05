//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type payRunDTO struct {
	ID           uuid.UUID
	Status       string
	Period       string
	Employees    int
	NetMinor     int64 `json:"net_minor"`
	SkippedCount int   `json:"skipped_count"`
	Skipped      []struct {
		EmployeeName string `json:"employee_name"`
		Reason       string
	}
	Payslips []struct {
		ID          uuid.UUID
		EmployeeID  uuid.UUID `json:"employee_id"`
		PayableDays float64   `json:"payable_days"`
		UnpaidDays  float64   `json:"unpaid_leave_days"`
		AbsentDays  float64   `json:"absent_days"`
		GrossMinor  int64     `json:"gross_minor"`
		Deductions  int64     `json:"deductions_minor"`
		NetMinor    int64     `json:"net_minor"`
		PayMode     string    `json:"pay_mode"`
	}
}

func TestPayrollRuns(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("payrun-school", "owner@payrun.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	teacherTok, teacher := a.inviteAndAccept(tok, "teacher@payrun.test", roles["teacher"].ID)
	acctTok, _ := a.inviteAndAccept(tok, "acct@payrun.test", roles["accountant"].ID)

	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	dim := int64(start.AddDate(0, 1, -1).Day())
	period := start.Format("2006-01")

	newEmp := func(name, joining string, user *uuid.UUID) uuid.UUID {
		var e employeeDTO
		body := map[string]any{"branch_id": branch, "first_name": name, "joining_date": joining, "employment_type": "permanent"}
		if user != nil {
			body["user_id"] = *user
		}
		expect(t, a.do("POST", "/employees", tok, body, &e), 201, "employee "+name)
		return e.ID
	}
	nadia := newEmp("Nadia", "2022-01-01", &teacher.UserID)
	joinDay := start.AddDate(0, 0, 15) // the 16th
	omar := newEmp("Omar", joinDay.Format(time.DateOnly), nil)
	newEmp("Zara", "2022-01-01", nil) // no salary → skipped

	var comps []payComponentDTO
	expect(t, a.do("GET", "/payroll/components", tok, nil, &comps), 200, "components")
	var structs []payStructureDTO
	expect(t, a.do("GET", "/payroll/structures", tok, nil, &structs), 200, "structures")
	basicID := comps[0].ID.String()
	expect(t, a.do("POST", "/payroll/employees/"+nadia.String()+"/salary", tok, map[string]any{"structure_id": structs[0].ID,
		"effective_from": "2022-01-01", "amounts": map[string]int64{basicID: 10000000}}, nil), 201, "nadia salary")
	expect(t, a.do("POST", "/payroll/employees/"+omar.String()+"/salary", tok, map[string]any{"structure_id": structs[0].ID,
		"effective_from": joinDay.Format(time.DateOnly), "amounts": map[string]int64{basicID: 6200000}}, nil), 201, "omar salary")

	// Pay accounts: Nadia by bank, Omar in cash (the default).
	expect(t, a.do("PUT", "/payroll/employees/"+nadia.String()+"/account", tok, map[string]any{"pay_mode": "bank"}, nil), 422, "bank needs details")
	var acct struct {
		PayMode       string  `json:"pay_mode"`
		AccountNumber *string `json:"account_number"`
	}
	expect(t, a.do("PUT", "/payroll/employees/"+nadia.String()+"/account", tok, map[string]any{"pay_mode": "bank",
		"bank_name": "HBL", "account_title": "Nadia K", "account_number": "pk36 scbl 0000 0011 2345 6702"}, &acct), 200, "account")
	if *acct.AccountNumber != "PK36SCBL0000001123456702" {
		t.Fatalf("account: %+v", acct)
	}
	expect(t, a.do("GET", "/payroll/employees/"+omar.String()+"/account", tok, nil, &acct), 200, "omar account")
	if acct.PayMode != "cash" {
		t.Fatalf("default: %+v", acct)
	}

	// Last month: Nadia had a day of unpaid leave and was absent another day.
	var types []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/leave/types", tok, nil, &types), 200, "leave types")
	var unpaid uuid.UUID
	for _, ty := range types {
		if ty.Code == "UL" {
			unpaid = ty.ID
		}
	}
	leaveDay := workday(start.Year(), start.Month(), 5)
	absentDay := workday(start.Year(), start.Month(), 9)
	var req leaveRequestDTO
	expect(t, a.do("POST", "/leave/requests", tok, map[string]any{"employee_id": nadia, "leave_type_id": unpaid,
		"from_date": leaveDay, "to_date": leaveDay}, &req), 201, "unpaid leave")
	expect(t, a.do("POST", "/leave/requests/"+req.ID.String()+"/approve", tok, nil, nil), 200, "approve leave")
	expect(t, a.do("PUT", "/staff-attendance", tok, map[string]any{"branch_id": branch, "date": absentDay,
		"records": []map[string]any{{"employee_id": nadia, "status": "absent"}}}, nil), 200, "absent")

	// Runs.
	future := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0).Format("2006-01")
	expect(t, a.do("POST", "/payroll/runs", tok, map[string]any{"branch_id": branch, "period": future}, nil), 422, "future")
	expect(t, a.do("GET", "/payroll/runs", teacherTok, nil, nil), 403, "teacher runs")
	var run payRunDTO
	expect(t, a.do("POST", "/payroll/runs", acctTok, map[string]any{"branch_id": branch, "period": period}, &run), 201, "create run")
	rec := a.do("POST", "/payroll/runs", tok, map[string]any{"branch_id": branch, "period": period}, nil)
	expect(t, rec, 409, "dup run")
	wantCode(t, rec.Body.String(), "run_exists")
	if run.Status != "computed" || run.Employees != 2 || run.SkippedCount != 1 || run.Skipped[0].Reason != "no_salary" || len(run.Payslips) != 2 {
		t.Fatalf("run: %+v", run)
	}
	slip := map[uuid.UUID]int{}
	for i, p := range run.Payslips {
		slip[p.EmployeeID] = i
	}
	n := run.Payslips[slip[nadia]]
	// Standard: 100,000 basic + 45,000 HRA + 10,000 medical + 3,000 conveyance; EOBI 370; 2 days lost at gross/dim.
	oneDay := (15800000*2 + dim) / (2 * dim)
	if n.GrossMinor != 15800000 || n.UnpaidDays != 1 || n.AbsentDays != 1 || n.PayableDays != float64(dim-2) ||
		n.Deductions != 37000+2*oneDay || n.NetMinor != 15800000-37000-2*oneDay || n.PayMode != "bank" {
		t.Fatalf("nadia: %+v (dim %d)", n, dim)
	}
	o := run.Payslips[slip[omar]]
	days := dim - 15
	if o.PayableDays != float64(days) || o.GrossMinor != (6200000*days+dim/2)/dim+(2790000*days+dim/2)/dim+(620000*days+dim/2)/dim+(300000*days+dim/2)/dim {
		t.Fatalf("omar prorated: %+v (dim %d)", o, dim)
	}

	base := "/payroll/runs/" + run.ID.String()
	expect(t, a.do("GET", base+"/bank-file.csv", tok, nil, nil), 409, "bank file before approval")
	expect(t, a.do("POST", base+"/approve", acctTok, nil, nil), 403, "accountant can't approve")
	expect(t, a.do("POST", base+"/approve", tok, nil, &run), 200, "approve")
	expect(t, a.do("POST", base+"/compute", acctTok, nil, nil), 409, "approved can't recompute")
	expect(t, a.do("POST", base+"/reopen", tok, nil, &run), 200, "reopen")
	expect(t, a.do("POST", base+"/compute", acctTok, nil, &run), 200, "recompute")
	expect(t, a.do("POST", base+"/approve", tok, nil, &run), 200, "approve again")
	for _, p := range run.Payslips { // recomputing replaces the payslips
		if p.EmployeeID == nadia {
			n = p
		} else {
			o = p
		}
	}

	rec = a.do("GET", base+"/bank-file.csv", acctTok, nil, nil)
	expect(t, rec, 200, "bank file")
	csv := rec.Body.String()
	if !strings.Contains(csv, "PK36SCBL0000001123456702") || strings.Contains(csv, "Omar") || strings.Count(csv, "\n") != 2 {
		t.Fatalf("csv: %s", csv)
	}
	expect(t, a.do("GET", base+"/payslips.pdf", acctTok, nil, nil), 200, "payslips pdf")
	expect(t, a.do("GET", base+"/payslips/"+n.ID.String(), acctTok, nil, nil), 200, "payslip")
	expect(t, a.do("GET", base+"/payslips/"+n.ID.String()+"/pdf", acctTok, nil, nil), 200, "payslip pdf")

	// Paying notifies Nadia, who can then see and download her own payslip (and no one else's).
	expect(t, a.do("DELETE", base, tok, nil, nil), 409, "approved can't be deleted")
	expect(t, a.do("POST", base+"/pay", acctTok, map[string]any{"paid_on": start.AddDate(0, 1, 0).Format(time.DateOnly),
		"reference": "HBL batch 42"}, &run), 200, "pay")
	if run.Status != "paid" {
		t.Fatalf("paid: %+v", run)
	}
	var mine []struct {
		ID       uuid.UUID
		Period   string
		NetMinor int64 `json:"net_minor"`
	}
	expect(t, a.do("GET", "/my/payslips", teacherTok, nil, &mine), 200, "my payslips")
	if len(mine) != 1 || mine[0].ID != n.ID || mine[0].Period != period || mine[0].NetMinor != n.NetMinor {
		t.Fatalf("mine: %+v", mine)
	}
	expect(t, a.do("GET", "/my/payslips/"+n.ID.String()+"/pdf", teacherTok, nil, nil), 200, "my pdf")
	expect(t, a.do("GET", "/my/payslips/"+o.ID.String(), teacherTok, nil, nil), 404, "someone else's")
	var inbox []struct{ Title string }
	expect(t, a.do("GET", "/my/notifications", teacherTok, nil, &inbox), 200, "inbox")
	found := false
	for _, it := range inbox {
		found = found || strings.HasPrefix(it.Title, "Payslip for ")
	}
	if !found {
		t.Fatalf("no payslip notification: %+v", inbox)
	}
	expect(t, a.do("POST", base+"/lock", tok, nil, &run), 200, "lock")
	expect(t, a.do("POST", base+"/reopen", tok, nil, nil), 409, "locked")

	var list []payRunDTO
	expect(t, a.do("GET", "/payroll/runs?year="+start.Format("2006"), acctTok, nil, &list), 200, "list")
	if len(list) != 1 || list[0].Status != "locked" {
		t.Fatalf("list: %+v", list)
	}
}
