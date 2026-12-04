//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type batchDTO struct {
	ID            uuid.UUID
	Status        string
	PeriodLabel   string `json:"period_label"`
	TotalInvoices int    `json:"total_invoices"`
	TotalNetMinor int64  `json:"total_net_minor"`
	Skipped       []struct {
		StudentID uuid.UUID `json:"student_id"`
		Reason    string
	}
	Error *string
}

type invoiceDTO struct {
	ID            uuid.UUID
	StudentID     uuid.UUID `json:"student_id"`
	Number        string
	PeriodLabel   string `json:"period_label"`
	DueDate       string `json:"due_date"`
	GrossMinor    int64  `json:"gross_minor"`
	DiscountMinor int64  `json:"discount_minor"`
	NetMinor      int64  `json:"net_minor"`
	BalanceMinor  int64  `json:"balance_minor"`
	Status        string
	Lines         []struct {
		FeeHeadID         uuid.UUID `json:"fee_head_id"`
		GrossMinor        int64     `json:"gross_minor"`
		DiscountMinor     int64     `json:"discount_minor"`
		DiscountBreakdown []struct {
			Name        string
			AmountMinor int64 `json:"amount_minor"`
		} `json:"discount_breakdown"`
	}
}

func (a *testAPI) runBatch(tok string, req map[string]any) batchDTO {
	a.t.Helper()
	var b batchDTO
	expect(a.t, a.do("POST", "/invoice-batches", tok, req, &b), 202, "create batch")
	deadline := time.Now().Add(15 * time.Second)
	for b.Status == "queued" || b.Status == "running" {
		if time.Now().After(deadline) {
			a.t.Fatalf("batch stuck in %s", b.Status)
		}
		time.Sleep(50 * time.Millisecond)
		expect(a.t, a.do("GET", "/invoice-batches/"+b.ID.String(), tok, nil, &b), 200, "poll batch")
	}
	return b
}

func TestInvoiceGeneration(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("inv-school", "owner@inv.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	m0, _ := time.Parse(time.DateOnly, start)
	month := func(n int) string { return m0.AddDate(0, n, 0).Format("2006-01") }

	var heads []feeHeadDTO
	expect(t, a.do("POST", "/fee-heads/defaults", tok, nil, &heads), 200, "heads")
	code := map[string]uuid.UUID{}
	for _, h := range heads {
		code[h.Code] = h.ID
	}
	var g1, g2, g3 struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &g1), 201, "g1")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &g2), 201, "g2")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 3", "code": "G3"}, &g3), 201, "g3")

	// G1 billed monthly: tuition every month + annual charge once a year. G2 billed by installments (halves).
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": g1.ID, "name": "G1",
		"lines": []map[string]any{{"fee_head_id": code["TUITION"], "amount_minor": 500000}, {"fee_head_id": code["ANNUAL"], "amount_minor": 1200000}},
	}, nil), 201, "g1 structure")
	var s2 feeStructureDTO
	expect(t, a.do("POST", "/fee-structures", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "class_id": g2.ID, "name": "G2",
		"lines": []map[string]any{{"fee_head_id": code["TUITION"], "amount_minor": 400000}},
	}, &s2), 201, "g2 structure")
	expect(t, a.do("POST", "/fee-structures/"+s2.ID.String()+"/installment-plans", tok, map[string]any{
		"name": "Halves", "is_default": true, "installments": []map[string]any{
			{"label": "H1", "due_date": addDays(t, start, 14), "percent": 50}, {"label": "H2", "due_date": addDays(t, start, 180), "percent": 50}}}, nil), 201, "plan")

	admit := func(cls uuid.UUID, first, adm string, guardians []map[string]any) studentDTO {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": first, "dob": "2018-01-01", "gender": "male", "admission_date": adm,
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls}, "guardians": guardians,
		}, &s), 201, "admit "+first)
		return s
	}
	ali := admit(g1.ID, "Ali", addDays(t, start, -400), []map[string]any{{"relationship": "father", "guardian": map[string]any{"full_name": "Raza", "phone": "+923001111111"}}})
	sara := admit(g1.ID, "Sara", addDays(t, start, -10), []map[string]any{{"relationship": "father", "guardian_id": ali.Guardians[0].GuardianID}})
	bilal := admit(g2.ID, "Bilal", addDays(t, start, -10), nil)
	zed := admit(g3.ID, "Zed", addDays(t, start, -10), nil)

	// Discounts: Ali has a 20% merit grant; the sibling rule gives the second child 10%.
	var merit, sib discountTypeDTO
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{"name": "Merit", "code": "MERIT", "kind": "percentage", "percent": 20}, &merit), 201, "merit")
	expect(t, a.do("POST", "/discount-types", tok, map[string]any{
		"name": "Sibling", "code": "SIB", "kind": "percentage", "rule": "sibling", "rule_config": map[string]any{"2": 10}}, &sib), 201, "sibling")
	expect(t, a.do("POST", "/student-discounts", tok, map[string]any{
		"student_id": ali.ID, "discount_type_id": merit.ID, "academic_year_id": year, "reason": "Top of class"}, nil), 201, "grant")

	// Preview is computed without issuing.
	var pv struct {
		NetMinor   int64  `json:"net_minor"`
		SkipReason string `json:"skip_reason"`
	}
	expect(t, a.do("POST", "/invoices/preview", tok, map[string]any{
		"student_id": ali.ID, "academic_year_id": year, "kind": "monthly", "month": month(0), "issue_date": start}, &pv), 200, "preview")
	if pv.NetMinor != 1360000 {
		t.Fatalf("preview: %+v", pv)
	}
	expect(t, a.do("POST", "/invoice-batches", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": "1999-01"}, nil), 422, "month outside year")
	expect(t, a.do("POST", "/invoice-batches", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "kind": "installment"}, nil), 422, "installment without seq")

	// Batch preview: same totals as the run below, per class, nothing issued.
	var bp struct {
		Students, Invoices int
		AlreadyInvoiced    int   `json:"already_invoiced"`
		NetMinor           int64 `json:"net_minor"`
		Classes            []struct {
			ClassID  uuid.UUID `json:"class_id"`
			Invoices int
			NetMinor int64 `json:"net_minor"`
		}
		Skipped []struct{ Reason string }
	}
	expect(t, a.do("POST", "/invoice-batches/preview", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(0), "issue_date": start}, &bp), 200, "batch preview")
	if bp.Students != 4 || bp.Invoices != 2 || bp.NetMinor != 1360000+1530000 || len(bp.Skipped) != 2 ||
		len(bp.Classes) != 1 || bp.Classes[0].ClassID != g1.ID || bp.Classes[0].Invoices != 2 {
		t.Fatalf("batch preview: %+v", bp)
	}
	expect(t, a.do("POST", "/invoice-batches/preview", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": "1999-01"}, nil), 422, "preview month outside year")

	// Month 1: Ali 1,700,000 − 20% = 1,360,000; Sara − 10% = 1,530,000. Bilal (installments) and Zed (no structure) skipped.
	b := a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(0), "issue_date": start})
	if b.Status != "done" || b.TotalInvoices != 2 || b.TotalNetMinor != 1360000+1530000 || len(b.Skipped) != 2 {
		t.Fatalf("batch 1: %+v", b)
	}
	reasons := map[uuid.UUID]string{}
	for _, s := range b.Skipped {
		reasons[s.StudentID] = s.Reason
	}
	if reasons[bilal.ID] != "billed_by_installment" || reasons[zed.ID] != "no_fee_structure" {
		t.Fatalf("skipped: %+v", b.Skipped)
	}
	var invs []invoiceDTO
	expect(t, a.do("GET", "/invoices?batch_id="+b.ID.String(), tok, nil, &invs), 200, "list")
	if len(invs) != 2 || invs[0].Number == invs[1].Number || invs[0].Number[:4] != "INV-" {
		t.Fatalf("invoices: %+v", invs)
	}
	// Class and overdue filters.
	var byClass []invoiceDTO
	expect(t, a.do("GET", "/invoices?class_id="+g2.ID.String(), tok, nil, &byClass), 200, "by class")
	if len(byClass) != 0 {
		t.Fatalf("g2 has no monthly invoices: %+v", byClass)
	}
	expect(t, a.do("GET", "/invoices?class_id="+g1.ID.String(), tok, nil, &byClass), 200, "by class")
	if len(byClass) != 2 {
		t.Fatalf("g1 invoices: %+v", byClass)
	}
	var overdue []invoiceDTO
	expect(t, a.do("GET", "/invoices?overdue=true&batch_id="+b.ID.String(), tok, nil, &overdue), 200, "overdue")
	wantOverdue := 0
	if invs[0].DueDate < time.Now().UTC().Format(time.DateOnly) {
		wantOverdue = 2
	}
	if len(overdue) != wantOverdue {
		t.Fatalf("overdue: got %d want %d", len(overdue), wantOverdue)
	}
	var aliInv invoiceDTO
	for _, i := range invs {
		if i.StudentID == ali.ID {
			expect(t, a.do("GET", "/invoices/"+i.ID.String(), tok, nil, &aliInv), 200, "get")
		}
	}
	if aliInv.NetMinor != 1360000 || aliInv.BalanceMinor != 1360000 || aliInv.Status != "issued" || len(aliInv.Lines) != 2 ||
		len(aliInv.Lines[0].DiscountBreakdown) != 1 || aliInv.Lines[0].DiscountBreakdown[0].AmountMinor != 100000 ||
		aliInv.DueDate != m0.Format("2006-01")+"-10" {
		t.Fatalf("ali invoice: %+v", aliInv)
	}

	// Preview after the run: everyone in G1 is already invoiced.
	expect(t, a.do("POST", "/invoice-batches/preview", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(0)}, &bp), 200, "preview again")
	if bp.Invoices != 0 || bp.AlreadyInvoiced != 2 {
		t.Fatalf("preview after run: %+v", bp)
	}

	// Idempotent: running the month again issues nothing.
	b = a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(0)})
	if b.Status != "done" || b.TotalInvoices != 0 {
		t.Fatalf("rerun: %+v", b)
	}

	// Month 2: yearly charge isn't billed again. Scope to one class.
	b = a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(1), "class_ids": []uuid.UUID{g1.ID}})
	if b.TotalInvoices != 2 || b.TotalNetMinor != 400000+450000 || len(b.Skipped) != 0 {
		t.Fatalf("month 2: %+v", b)
	}

	// Installment 1 bills Bilal half the annual tuition; monthly students are skipped.
	b = a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "installment", "installment_seq": 1, "issue_date": start})
	if b.TotalInvoices != 1 || b.TotalNetMinor != 400000*12/2 {
		t.Fatalf("installment: %+v", b)
	}
	b = a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "installment", "installment_seq": 3})
	if b.TotalInvoices != 0 {
		t.Fatalf("installment 3: %+v", b)
	}

	// Void → the period can be billed again with a new number; a void invoice can't be voided twice.
	expect(t, a.do("POST", "/invoices/"+aliInv.ID.String()+"/void", tok, map[string]any{"reason": "wrong discount"}, &aliInv), 200, "void")
	if aliInv.Status != "void" {
		t.Fatalf("void: %+v", aliInv)
	}
	expect(t, a.do("POST", "/invoices/"+aliInv.ID.String()+"/void", tok, map[string]any{"reason": "again"}, nil), 422, "void twice")
	b = a.runBatch(tok, map[string]any{"branch_id": branch, "academic_year_id": year, "kind": "monthly", "month": month(0)})
	if b.TotalInvoices != 1 || b.TotalNetMinor != 1360000 {
		t.Fatalf("reissue: %+v", b)
	}
	expect(t, a.do("GET", "/invoices?student_id="+ali.ID.String()+"&status=issued", tok, nil, &invs), 200, "ali issued")
	if len(invs) != 2 {
		t.Fatalf("ali issued: %+v", invs)
	}

	// Issued invoices are immutable at the database level.
	err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE invoices SET net_minor = 1 WHERE id = $1", invs[0].ID)
		return err
	})
	if err == nil {
		t.Fatal("amount change should be rejected")
	}
	err = database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM invoice_lines WHERE invoice_id = $1", invs[0].ID)
		return err
	})
	if err == nil {
		t.Fatal("line delete should be rejected")
	}

	// Permissions: a teacher can't see invoices.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "t@inv.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/invoices", teacherTok, nil, nil), 403, "teacher")
	_ = sara
}
