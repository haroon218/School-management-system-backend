//go:build integration

package app

import (
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
)

type loanDTO struct {
	ID               uuid.UUID
	Kind             string
	Status           string
	InstallmentMinor int64 `json:"installment_minor"`
	RecoveredMinor   int64 `json:"recovered_minor"`
	OutstandingMinor int64 `json:"outstanding_minor"`
	Recoveries       []struct {
		Period      string
		AmountMinor int64 `json:"amount_minor"`
	}
}

func TestPayrollLoansAndTax(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("loans-school", "owner@loans.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	teacherTok, teacher := a.inviteAndAccept(tok, "teacher@loans.test", roles["teacher"].ID)
	acctTok, _ := a.inviteAndAccept(tok, "acct@loans.test", roles["accountant"].ID)

	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	period := start.Format("2006-01")
	fy := start.Year()
	if start.Month() < time.July {
		fy--
	}
	fyQ := "?fiscal_year=" + strconv.Itoa(fy)

	var e employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Nadia",
		"joining_date": "2022-01-01", "employment_type": "permanent", "user_id": teacher.UserID}, &e), 201, "employee")
	var comps []payComponentDTO
	expect(t, a.do("GET", "/payroll/components", tok, nil, &comps), 200, "components")
	var structs []payStructureDTO
	expect(t, a.do("GET", "/payroll/structures", tok, nil, &structs), 200, "structures")
	expect(t, a.do("POST", "/payroll/employees/"+e.ID.String()+"/salary", tok, map[string]any{"structure_id": structs[0].ID,
		"effective_from": "2022-01-01", "amounts": map[string]int64{comps[0].ID.String(): 10000000}}, nil), 201, "salary")

	// Tax year setting and slabs.
	expect(t, a.do("PUT", "/settings/payroll.fiscal_year_start_month", tok, map[string]any{"value": 13}, nil), 422, "bad month")
	expect(t, a.do("PUT", "/settings/payroll.fiscal_year_start_month", tok, map[string]any{"value": 7}, nil), 200, "month")
	slabs := []map[string]any{
		{"from_minor": 0, "to_minor": 60000000},
		{"from_minor": 60000000, "to_minor": 120000000, "rate_bp": 500},
		{"from_minor": 120000000, "to_minor": 220000000, "fixed_minor": 3000000, "rate_bp": 1500},
		{"from_minor": 220000000, "fixed_minor": 18000000, "rate_bp": 2500},
	}
	rec := a.do("PUT", "/payroll/tax-slabs", tok, map[string]any{"fiscal_year": fy, "slabs": slabs[1:]}, nil)
	expect(t, rec, 422, "gap at 0")
	expect(t, a.do("PUT", "/payroll/tax-slabs", teacherTok, map[string]any{"fiscal_year": fy, "slabs": slabs}, nil), 403, "teacher slabs")
	var table struct {
		FiscalYear int `json:"fiscal_year"`
		Label      string
		From       string
		Slabs      []map[string]any
	}
	expect(t, a.do("PUT", "/payroll/tax-slabs", tok, map[string]any{"fiscal_year": fy, "slabs": slabs}, &table), 200, "slabs")
	expect(t, a.do("GET", "/payroll/tax-slabs"+fyQ, acctTok, nil, &table), 200, "get slabs")
	if len(table.Slabs) != 4 || table.From != strconv.Itoa(fy)+"-07" || table.FiscalYear != fy {
		t.Fatalf("table: %+v", table)
	}

	// Loans and advances.
	expect(t, a.do("POST", "/payroll/loans", teacherTok, map[string]any{}, nil), 403, "teacher loan")
	expect(t, a.do("POST", "/payroll/loans", acctTok, map[string]any{"employee_id": e.ID, "kind": "loan",
		"principal_minor": 2500000, "installment_minor": 3000000, "start_period": period}, nil), 422, "instalment > amount")
	var loan, adv loanDTO
	expect(t, a.do("POST", "/payroll/loans", acctTok, map[string]any{"employee_id": e.ID, "kind": "loan",
		"principal_minor": 2500000, "installment_minor": 1000000, "start_period": period, "reason": "Wedding"}, &loan), 201, "loan")
	expect(t, a.do("POST", "/payroll/loans", acctTok, map[string]any{"employee_id": e.ID, "kind": "advance",
		"principal_minor": 500000, "start_period": period}, &adv), 201, "advance")
	if loan.Status != "active" || loan.OutstandingMinor != 2500000 || adv.InstallmentMinor != 500000 {
		t.Fatalf("loans: %+v %+v", loan, adv)
	}

	// The run withholds tax and recovers both; recomputing doesn't recover twice.
	var run payRunDTO
	expect(t, a.do("POST", "/payroll/runs", acctTok, map[string]any{"branch_id": branch, "period": period}, &run), 201, "run")
	expect(t, a.do("POST", "/payroll/runs/"+run.ID.String()+"/compute", acctTok, nil, &run), 200, "recompute")
	// Taxable 148,000 (medical is exempt) → 1,776,000 a year → 30,000 + 15 % × 576,000 = 116,400 → 9,700 a month.
	sl := run.Payslips[0]
	if want := int64(37000 + 970000 + 1000000 + 500000); sl.Deductions != want || sl.NetMinor != 15800000-want {
		t.Fatalf("payslip: %+v", sl)
	}
	expect(t, a.do("GET", "/payroll/loans/"+loan.ID.String(), tok, nil, &loan), 200, "loan detail")
	expect(t, a.do("GET", "/payroll/loans/"+adv.ID.String(), tok, nil, &adv), 200, "advance detail")
	if loan.RecoveredMinor != 1000000 || len(loan.Recoveries) != 1 || loan.Recoveries[0].Period != period ||
		adv.Status != "completed" || adv.OutstandingMinor != 0 {
		t.Fatalf("recovered: %+v %+v", loan, adv)
	}
	var list []loanDTO
	expect(t, a.do("GET", "/payroll/loans?status=completed", acctTok, nil, &list), 200, "completed loans")
	if len(list) != 1 || list[0].ID != adv.ID {
		t.Fatalf("completed: %+v", list)
	}
	expect(t, a.do("POST", "/payroll/loans/"+adv.ID.String()+"/cancel", acctTok, nil, nil), 409, "completed can't cancel")

	// Paid runs feed the tax certificate.
	base := "/payroll/runs/" + run.ID.String()
	expect(t, a.do("POST", base+"/approve", tok, nil, nil), 200, "approve")
	var cert struct {
		Months []struct {
			Period   string
			TaxMinor int64 `json:"tax_minor"`
		}
		TaxableMinor int64 `json:"taxable_minor"`
		TaxMinor     int64 `json:"tax_minor"`
		Label        string
	}
	expect(t, a.do("GET", "/my/tax-certificate"+fyQ, teacherTok, nil, &cert), 200, "cert before paid")
	if len(cert.Months) != 0 {
		t.Fatalf("unpaid months counted: %+v", cert)
	}
	expect(t, a.do("POST", base+"/pay", acctTok, map[string]any{"paid_on": now.Format(time.DateOnly)}, nil), 200, "pay")
	expect(t, a.do("GET", "/my/tax-certificate"+fyQ, teacherTok, nil, &cert), 200, "my cert")
	if len(cert.Months) != 1 || cert.TaxMinor != 970000 || cert.TaxableMinor != 14800000 || cert.Months[0].Period != period {
		t.Fatalf("cert: %+v", cert)
	}
	expect(t, a.do("GET", "/my/tax-certificate/pdf"+fyQ, teacherTok, nil, nil), 200, "my cert pdf")
	expect(t, a.do("GET", "/payroll/employees/"+e.ID.String()+"/tax-certificate"+fyQ, acctTok, nil, &cert), 200, "staff cert")
	expect(t, a.do("GET", "/payroll/employees/"+e.ID.String()+"/tax-certificate", teacherTok, nil, nil), 403, "teacher staff cert")
	expect(t, a.do("GET", "/my/loans", teacherTok, nil, &list), 200, "my loans")
	if len(list) != 2 {
		t.Fatalf("my loans: %+v", list)
	}

	// Cancelling stops further recoveries but keeps what was recovered.
	expect(t, a.do("POST", "/payroll/loans/"+loan.ID.String()+"/cancel", acctTok, nil, &loan), 200, "cancel")
	if loan.Status != "cancelled" || loan.RecoveredMinor != 1000000 {
		t.Fatalf("cancelled: %+v", loan)
	}
	expect(t, a.do("POST", "/payroll/loans/"+loan.ID.String()+"/cancel", acctTok, nil, nil), 409, "cancel twice")
}
