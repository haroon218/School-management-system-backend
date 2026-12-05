//go:build integration

package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type paymentDTO struct {
	ID          uuid.UUID
	ReceiptNo   string `json:"receipt_no"`
	AmountMinor int64  `json:"amount_minor"`
	Status      string
	CreditMinor int64 `json:"credit_minor"`
	Allocations []struct {
		InvoiceID   uuid.UUID `json:"invoice_id"`
		AmountMinor int64     `json:"amount_minor"`
	}
}

type ledgerDTO struct {
	Students []struct{ ID uuid.UUID }
	Entries  []struct {
		Kind         string
		DebitMinor   int64 `json:"debit_minor"`
		CreditMinor  int64 `json:"credit_minor"`
		BalanceMinor int64 `json:"balance_minor"`
	}
	BalanceMinor         int64 `json:"balance_minor"`
	AvailableCreditMinor int64 `json:"available_credit_minor"`
}

func TestPayments(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("pay-school", "owner@pay.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	m0, _ := time.Parse(time.DateOnly, start)
	month := func(n int) string { return m0.AddDate(0, n, 0).Format("2006-01") }
	due0 := m0.Format("2006-01") + "-10"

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
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
		"guardians":  []map[string]any{{"relationship": "father", "guardian": map[string]any{"full_name": "Raza", "phone": "+923002222222"}}},
	}, &ali), 201, "ali")
	father := ali.Guardians[0].GuardianID
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Sara", "dob": "2019-01-01", "gender": "female",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID},
		"guardians":  []map[string]any{{"relationship": "father", "guardian_id": father}},
	}, &sara), 201, "sara")

	bill := func(n int) {
		b := a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(n), "issue_date": start})
		if b.Status != "done" {
			t.Fatalf("batch %d: %+v", n, b)
		}
	}
	bill(0)
	bill(1)
	inv := func(student uuid.UUID, n int) invoiceDTO {
		var list []invoiceDTO
		expect(t, a.do("GET", "/invoices?student_id="+student.String()+"&period="+month(n), tok, nil, &list), 200, "find invoice")
		for _, i := range list {
			if i.Status != "void" {
				var full invoiceDTO
				expect(t, a.do("GET", "/invoices/"+i.ID.String(), tok, nil, &full), 200, "get invoice")
				return full
			}
		}
		t.Fatalf("no invoice for %s %s", student, month(n))
		return invoiceDTO{}
	}
	ali0, ali1 := inv(ali.ID, 0), inv(ali.ID, 1)
	sara0, sara1 := inv(sara.ID, 0), inv(sara.ID, 1)

	// FIFO: 700,000 pays month 0 in full and 200,000 of month 1. A retry with the same key returns the same receipt.
	pay := map[string]any{"student_id": ali.ID, "amount_minor": 700000, "mode": "cash", "payer_guardian_id": father, "idempotency_key": "ali-pay-0001"}
	var p1, again paymentDTO
	expect(t, a.do("POST", "/payments", tok, pay, &p1), 201, "pay")
	if p1.ReceiptNo[:4] != "RCT-" || len(p1.Allocations) != 2 || p1.Allocations[0].InvoiceID != ali0.ID ||
		p1.Allocations[0].AmountMinor != 500000 || p1.Allocations[1].AmountMinor != 200000 || p1.CreditMinor != 0 {
		t.Fatalf("p1: %+v", p1)
	}
	expect(t, a.do("POST", "/payments", tok, pay, &again), 201, "retry")
	if again.ID != p1.ID {
		t.Fatalf("idempotency: %s vs %s", again.ID, p1.ID)
	}
	if i := inv(ali.ID, 0); i.Status != "paid" || i.BalanceMinor != 0 {
		t.Fatalf("ali0: %+v", i)
	}
	if i := inv(ali.ID, 1); i.Status != "partially_paid" || i.BalanceMinor != 300000 {
		t.Fatalf("ali1: %+v", i)
	}

	// Validation.
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 0, "mode": "cash"}, nil), 422, "zero")
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 1, "mode": "barter"}, nil), 422, "mode")
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 1, "mode": "cash",
		"paid_at": time.Now().Add(48 * time.Hour)}, nil), 422, "future")
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": sara.ID, "amount_minor": 100, "mode": "cash",
		"allocations": []map[string]any{{"invoice_id": ali1.ID, "amount_minor": 100}}}, nil), 422, "other student's invoice")

	// Explicit allocation to Sara's month 1, leaving month 0 open.
	var p2 paymentDTO
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": sara.ID, "amount_minor": 300000, "mode": "bank_transfer",
		"reference": "TXN-1", "allocations": []map[string]any{{"invoice_id": sara1.ID, "amount_minor": 300000}}}, &p2), 201, "explicit")
	if len(p2.Allocations) != 1 || p2.Allocations[0].InvoiceID != sara1.ID {
		t.Fatalf("p2: %+v", p2)
	}

	// Overpayment: 400,000 clears Ali's month 1 (300,000) and leaves 100,000 advance, used by the next invoice.
	var p3 paymentDTO
	expect(t, a.do("POST", "/payments", tok, map[string]any{"student_id": ali.ID, "amount_minor": 400000, "mode": "cash"}, &p3), 201, "overpay")
	if p3.CreditMinor != 100000 {
		t.Fatalf("p3: %+v", p3)
	}
	var led ledgerDTO
	expect(t, a.do("GET", "/fee-ledger/students/"+ali.ID.String(), tok, nil, &led), 200, "ledger")
	if led.BalanceMinor != -100000 || led.AvailableCreditMinor != 100000 {
		t.Fatalf("advance ledger: %+v", led)
	}
	bill(2)
	if i := inv(ali.ID, 2); i.Status != "partially_paid" || i.BalanceMinor != 400000 {
		t.Fatalf("credit applied: %+v", i)
	}
	expect(t, a.do("GET", "/fee-ledger/students/"+ali.ID.String(), tok, nil, &led), 200, "ledger 2")
	if led.BalanceMinor != 400000 || led.AvailableCreditMinor != 0 || len(led.Entries) != 5 {
		t.Fatalf("ledger after credit: %+v", led)
	}

	// Reversal: the overpayment's advance is already used → refused; the first payment can be reversed.
	expect(t, a.do("POST", "/payments/"+p3.ID.String()+"/reverse", tok, map[string]any{"reason": "test"}, nil), 422, "credit used")
	var rev paymentDTO
	expect(t, a.do("POST", "/payments/"+p1.ID.String()+"/reverse", tok, map[string]any{"reason": "cheque bounced"}, &rev), 200, "reverse")
	if rev.Status != "reversed" {
		t.Fatalf("rev: %+v", rev)
	}
	expect(t, a.do("POST", "/payments/"+p1.ID.String()+"/reverse", tok, map[string]any{"reason": "again"}, nil), 409, "reverse twice")
	if i := inv(ali.ID, 0); i.Status != "issued" || i.BalanceMinor != 500000 {
		t.Fatalf("ali0 after reversal: %+v", i)
	}
	if i := inv(ali.ID, 1); i.Status != "partially_paid" || i.BalanceMinor != 200000 {
		t.Fatalf("ali1 after reversal: %+v", i)
	}
	expect(t, a.do("POST", "/invoices/"+ali1.ID.String()+"/void", tok, map[string]any{"reason": "paid invoice"}, nil), 422, "void with payments")

	// Late fees: 1,000/day after the due date, capped at 8,000; only month 0 (Ali, Sara) is overdue.
	expect(t, a.do("PUT", "/settings/fees.late_fee_policy", tok, map[string]any{"value": map[string]any{
		"enabled": true, "grace_days": 0, "type": "per_day", "amount_minor": 1000, "max_amount_minor": 8000}}, nil), 200, "policy")
	var lf struct {
		Invoices   int
		TotalMinor int64 `json:"total_minor"`
	}
	expect(t, a.do("POST", "/invoices/late-fees", tok, map[string]any{"as_of": addDays(t, due0, 5)}, &lf), 200, "late fees")
	if lf.Invoices != 2 || lf.TotalMinor != 10000 {
		t.Fatalf("late fees: %+v", lf)
	}
	expect(t, a.do("POST", "/invoices/late-fees", tok, map[string]any{"as_of": addDays(t, due0, 5)}, &lf), 200, "late fees again")
	if lf.Invoices != 0 {
		t.Fatalf("late fees rerun: %+v", lf)
	}
	expect(t, a.do("POST", "/invoices/late-fees", tok, map[string]any{"as_of": addDays(t, due0, 20)}, &lf), 200, "late fees later")
	if lf.TotalMinor != 6000 {
		t.Fatalf("late fees cap: %+v", lf)
	}
	var s0 struct {
		invoiceDTO
		FineMinor int64 `json:"fine_minor"`
		Fines     []struct{ Kind string }
	}
	expect(t, a.do("POST", "/invoices/"+sara0.ID.String()+"/waive-fine", tok, map[string]any{"amount_minor": 9000, "reason": "too much"}, nil), 422, "waive > fine")
	expect(t, a.do("POST", "/invoices/"+sara0.ID.String()+"/waive-fine", tok, map[string]any{"amount_minor": 3000, "reason": "first time"}, &s0), 200, "waive")
	if s0.FineMinor != 5000 || s0.NetMinor != 505000 || len(s0.Fines) != 3 {
		t.Fatalf("waived: %+v", s0)
	}
	expect(t, a.do("POST", "/invoices/late-fees", tok, map[string]any{"as_of": addDays(t, due0, 25)}, &lf), 200, "late fees after waiver")
	if lf.TotalMinor != 0 {
		t.Fatalf("waived amount re-charged: %+v", lf)
	}

	// Family ledger: both children; balance = sum of the two.
	var fam, saraLed ledgerDTO
	expect(t, a.do("GET", "/fee-ledger/families/"+father.String(), tok, nil, &fam), 200, "family")
	expect(t, a.do("GET", "/fee-ledger/students/"+sara.ID.String(), tok, nil, &saraLed), 200, "sara ledger")
	expect(t, a.do("GET", "/fee-ledger/students/"+ali.ID.String(), tok, nil, &led), 200, "ali ledger")
	if len(fam.Students) != 2 || fam.BalanceMinor != led.BalanceMinor+saraLed.BalanceMinor || saraLed.BalanceMinor != 505000+500000+500000-300000 {
		t.Fatalf("family: %d %d %d", fam.BalanceMinor, led.BalanceMinor, saraLed.BalanceMinor)
	}
	_ = sara1

	var list []paymentDTO
	expect(t, a.do("GET", "/payments?student_id="+ali.ID.String()+"&status=completed", tok, nil, &list), 200, "list")
	if len(list) != 1 || list[0].ID != p3.ID {
		t.Fatalf("payments: %+v", list)
	}

	// Payments of one invoice: p3 paid into ali1.
	expect(t, a.do("GET", "/payments?invoice_id="+ali1.ID.String(), tok, nil, &list), 200, "list by invoice")
	if !slices.ContainsFunc(list, func(x paymentDTO) bool { return x.ID == p3.ID }) {
		t.Fatalf("payments of ali1: %+v", list)
	}

	// Payments are immutable in the database.
	err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE payments SET amount_minor = 1 WHERE id = $1", p3.ID)
		return err
	})
	if err == nil {
		t.Fatal("payment amount change should be rejected")
	}

	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@pay.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/payments", teacherTok, nil, nil), 403, "teacher")
	expect(t, a.do("GET", "/fee-ledger/students/"+ali.ID.String(), teacherTok, nil, nil), 403, "teacher ledger")
	expect(t, a.do("GET", "/fee-defaulters", teacherTok, nil, nil), 403, "teacher defaulters")

	// Defaulters match today's overdue invoices, summed per student, with the fee payer's phone and class.
	// One more month, due on the year's first day, so something is overdue whenever today is past it.
	if b := a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(3),
		"issue_date": start, "due_date": start}); b.Status != "done" {
		t.Fatalf("batch 3: %+v", b)
	}
	var overdue []invoiceDTO
	expect(t, a.do("GET", "/invoices?overdue=true&limit=100", tok, nil, &overdue), 200, "overdue invoices")
	want := map[uuid.UUID]int64{}
	for _, i := range overdue {
		want[i.StudentID] += i.BalanceMinor
	}
	var defs []struct {
		StudentID     uuid.UUID `json:"student_id"`
		OverdueMinor  int64     `json:"overdue_minor"`
		ClassName     *string   `json:"class_name"`
		GuardianPhone *string   `json:"guardian_phone"`
		DaysOverdue   int       `json:"days_overdue"`
	}
	expect(t, a.do("GET", "/fee-defaulters?class_id="+cls.ID.String(), tok, nil, &defs), 200, "defaulters")
	if today := time.Now().UTC().Format(time.DateOnly); today > start && len(defs) == 0 {
		t.Fatalf("no defaulters on %s", today)
	}
	if len(defs) != len(want) {
		t.Fatalf("defaulters: %+v want %v", defs, want)
	}
	for i, d := range defs {
		if want[d.StudentID] != d.OverdueMinor || d.ClassName == nil || *d.ClassName != "Grade 1" ||
			d.GuardianPhone == nil || *d.GuardianPhone != "+923002222222" || d.DaysOverdue < 1 ||
			(i > 0 && d.DaysOverdue > defs[i-1].DaysOverdue) {
			t.Fatalf("defaulter %d: %+v want %d", i, d, want[d.StudentID])
		}
	}
	if len(defs) > 1 {
		var page []struct {
			StudentID uuid.UUID `json:"student_id"`
		}
		expect(t, a.do("GET", "/fee-defaulters?limit=1", tok, nil, &page), 200, "defaulters page")
		if len(page) != 1 || page[0].StudentID != defs[0].StudentID {
			t.Fatalf("defaulters page: %+v", page)
		}
	}
	expect(t, a.do("GET", "/fee-defaulters?min_days=3650", tok, nil, &defs), 200, "defaulters min days")
	if len(defs) != 0 {
		t.Fatalf("min_days: %+v", defs)
	}
	expect(t, a.do("GET", "/fee-defaulters?min_days=x", tok, nil, nil), 400, "bad min_days")

	// Overdue reminders reach the same students; a second run the same day reaches nobody twice.
	type reminderDTO struct {
		Students     int   `json:"students"`
		Invoices     int   `json:"invoices"`
		BalanceMinor int64 `json:"balance_minor"`
		DryRun       bool  `json:"dry_run"`
	}
	expect(t, a.do("POST", "/fee-reminders", teacherTok, map[string]any{"kind": "overdue"}, nil), 403, "teacher reminders")
	expect(t, a.do("POST", "/fee-reminders", tok, map[string]any{"kind": "soon"}, nil), 422, "bad kind")
	var rem reminderDTO
	expect(t, a.do("POST", "/fee-reminders", tok, map[string]any{"kind": "overdue", "class_id": cls.ID, "dry_run": true}, &rem), 200, "dry run")
	var total int64
	for _, v := range want {
		total += v
	}
	if rem.Students != len(want) || rem.BalanceMinor != total || !rem.DryRun {
		t.Fatalf("dry run: %+v want %d students, %d", rem, len(want), total)
	}
	if got := a.deliveries(tok, "&event_key=fees.overdue"); len(got) != 0 {
		t.Fatalf("dry run delivered: %+v", got)
	}
	expect(t, a.do("POST", "/fee-reminders", tok, map[string]any{"kind": "overdue", "class_id": cls.ID}, &rem), 200, "send")
	sent := a.deliveries(tok, "&event_key=fees.overdue")
	if len(want) > 0 && len(sent) == 0 {
		t.Fatalf("no overdue deliveries: %+v", sent)
	}
	expect(t, a.do("POST", "/fee-reminders", tok, map[string]any{"kind": "overdue"}, &rem), 200, "send again")
	if again := a.deliveries(tok, "&event_key=fees.overdue"); len(again) != len(sent) {
		t.Fatalf("reminded twice: %d then %d", len(sent), len(again))
	}
	expect(t, a.do("POST", "/fee-reminders", tok, map[string]any{"kind": "due", "within_days": 60, "dry_run": true}, &rem), 200, "due soon")
}
