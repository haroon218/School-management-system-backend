//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAutoPosting(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("auto-school", "owner@auto.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	m0, _ := time.Parse(time.DateOnly, start)
	month := func(n int) string { return m0.AddDate(0, n, 0).Format("2006-01") }

	balances := func() map[string]int64 {
		t.Helper()
		var chart []acctDTO
		expect(t, a.do("GET", "/accounts/chart", tok, nil, &chart), 200, "chart")
		out := map[string]int64{}
		for _, c := range chart {
			if c.SystemKey != nil {
				out[*c.SystemKey] = c.BalanceMinor
			}
		}
		return out
	}
	journals := func(source string) []journalDTO {
		t.Helper()
		var list []journalDTO
		expect(t, a.do("GET", "/accounts/journals?limit=100&source_type="+source, tok, nil, &list), 200, "journals "+source)
		return list
	}
	balanced := func(what string) {
		t.Helper()
		var tb struct{ Balanced bool }
		expect(t, a.do("GET", "/accounts/trial-balance?from=2000-01-01", tok, nil, &tb), 200, "tb")
		if !tb.Balanced {
			t.Fatalf("%s: trial balance out", what)
		}
	}

	// ── Fees ──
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
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
	}, &ali), 201, "ali")
	for n := range 3 {
		b := a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(n), "issue_date": start})
		if b.Status != "done" {
			t.Fatalf("batch %d: %+v", n, b)
		}
	}
	if inv := journals("fee_invoice"); len(inv) != 3 || inv[0].TotalMinor != 500000 || inv[0].Status != "posted" {
		t.Fatalf("invoice postings: %+v", inv)
	}
	b := balances()
	if b["fees_receivable"] != 1500000 || b["fee_income"] != 1500000 {
		t.Fatalf("after billing: %v", b)
	}

	// Cash 700,000 then a 900,000 transfer (100,000 becomes an advance), then the transfer bounces.
	var p1, p2 struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 700000, "mode": "cash"}, &p1), 201, "cash")
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 900000, "mode": "bank_transfer"}, &p2), 201, "transfer")
	b = balances()
	if b["cash"] != 700000 || b["bank"] != 900000 || b["fees_receivable"] != -100000+100000 || b["fee_advances"] != 100000 {
		t.Fatalf("after payments: %v", b)
	}
	expect(t, a.do("POST", "/payments/"+p2.ID.String()+"/reverse", tok, map[string]any{"reason": "bounced"}, nil), 200, "reverse")
	if rev := journals("fee_reversal"); len(rev) != 1 || rev[0].TotalMinor != 900000 {
		t.Fatalf("reversal postings: %+v", rev)
	}
	b = balances()
	if b["bank"] != 0 || b["fee_advances"] != 0 || b["fees_receivable"] != 800000 {
		t.Fatalf("after reversal: %v", b)
	}
	if pay := journals("fee_payment"); len(pay) != 2 || pay[0].Status != "reversed" {
		t.Fatalf("payment postings: %+v", pay)
	}

	// Voiding the unpaid third invoice takes it back off the books.
	var list []invoiceDTO
	expect(t, a.do("GET", "/invoices?student_id="+ali.ID.String()+"&period="+month(2), tok, nil, &list), 200, "invoice")
	expect(t, a.do("POST", "/invoices/"+list[0].ID.String()+"/void", tok, map[string]any{"reason": "left"}, nil), 200, "void")
	b = balances()
	if b["fees_receivable"] != 300000 || b["fee_income"] != 1000000 {
		t.Fatalf("after void: %v", b)
	}
	balanced("fees")

	// ── Payroll ──
	var e employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Nadia",
		"joining_date": "2022-01-01", "employment_type": "permanent"}, &e), 201, "employee")
	var comps []payComponentDTO
	expect(t, a.do("GET", "/payroll/components", tok, nil, &comps), 200, "components")
	var structs []payStructureDTO
	expect(t, a.do("GET", "/payroll/structures", tok, nil, &structs), 200, "structures")
	expect(t, a.do("POST", "/payroll/employees/"+e.ID.String()+"/salary", tok, map[string]any{"structure_id": structs[0].ID,
		"effective_from": "2022-01-01", "amounts": map[string]int64{comps[0].ID.String(): 10000000}}, nil), 201, "salary")

	var loan struct{ ID uuid.UUID }
	now := time.Now().UTC()
	runStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	expect(t, a.do("POST", "/payroll/loans", tok, map[string]any{"employee_id": e.ID, "kind": "loan", "principal_minor": 3000000,
		"installment_minor": 1000000, "start_period": runStart.Format("2006-01")}, &loan), 201, "loan")
	if b = balances(); b["staff_loans"] != 3000000 || b["cash"] != 700000-3000000 {
		t.Fatalf("after loan: %v", b)
	}

	var run payRunDTO
	expect(t, a.do("POST", "/payroll/runs", tok, map[string]any{"branch_id": branch, "period": runStart.Format("2006-01")}, &run), 201, "run")
	base := "/payroll/runs/" + run.ID.String()
	expect(t, a.do("POST", base+"/approve", tok, nil, &run), 200, "approve")
	b = balances()
	net := run.NetMinor
	if b["salaries_payable"] != net || b["staff_loans"] != 2000000 || b["salaries_expense"] <= net ||
		b["salaries_expense"] != net+1000000+b["tax_payable"]+b["deductions_payable"] {
		t.Fatalf("after accrual (net %d): %v", net, b)
	}
	expect(t, a.do("POST", base+"/reopen", tok, nil, nil), 200, "reopen")
	if b = balances(); b["salaries_payable"] != 0 || b["salaries_expense"] != 0 || b["staff_loans"] != 3000000 {
		t.Fatalf("after reopen: %v", b)
	}
	expect(t, a.do("POST", base+"/approve", tok, nil, &run), 200, "approve again")
	expect(t, a.do("POST", base+"/pay", tok, map[string]any{"paid_on": runStart.AddDate(0, 1, 0).Format(time.DateOnly)}, nil), 200, "pay")
	b = balances()
	if b["salaries_payable"] != 0 || b["cash"] != 700000-3000000-net {
		t.Fatalf("after pay: %v", b)
	}
	if pr := journals("payroll"); len(pr) != 5 { // loan, accrual (reversed), its reversal, accrual, payment
		t.Fatalf("payroll postings: %d", len(pr))
	}
	if rv := journals("reversal"); len(rv) != 0 {
		t.Fatalf("payroll reversal is a payroll entry, not a manual reversal: %+v", rv)
	}

	// Cancelling the loan writes off what's left.
	expect(t, a.do("POST", "/payroll/loans/"+loan.ID.String()+"/cancel", tok, nil, nil), 200, "cancel loan")
	if b = balances(); b["staff_loans"] != 0 {
		t.Fatalf("after cancel: %v", b)
	}
	balanced("payroll")
}
