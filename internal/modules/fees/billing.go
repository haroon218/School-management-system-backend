package fees

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers issues gap-free document numbers (School Setup's sequences, wired in internal/app).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// period is what a batch (or preview) bills.
type period struct {
	kind  string    // monthly | installment
	month time.Time // monthly: first day of the month
	seq   int       // installment: 1-based
	issue time.Time
	due   *time.Time // monthly override
}

func (pd period) label() string {
	if pd.kind == "monthly" {
		return pd.month.Format("2006-01")
	}
	return fmt.Sprintf("I%d", pd.seq)
}

// billingContext holds what every invoice of a batch shares.
type billingContext struct {
	branchID, yearID uuid.UUID
	year             sqlc.FeesYearRow
	termStarts       []time.Time
	policy           Policy
	dueDay           int
	rules            []sqlc.RuleDiscountTypesRow
}

func setting[T any](ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID, key string, def T) T {
	raw, err := q.FeesSetting(ctx, sqlc.FeesSettingParams{TenantID: tenantID, Key: key, BranchID: &branchID})
	if err != nil {
		return def
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return def
	}
	return v
}

func (s *Service) newBillingContext(ctx context.Context, q *sqlc.Queries, tenantID, branchID, yearID uuid.UUID) (*billingContext, error) {
	y, err := openYear(ctx, q, tenantID, yearID, branchID)
	if err != nil {
		return nil, err
	}
	bc := &billingContext{branchID: branchID, yearID: yearID, year: y}
	starts, err := q.FeesTermStarts(ctx, sqlc.FeesTermStartsParams{TenantID: tenantID, AcademicYearID: yearID})
	if err != nil {
		return nil, err
	}
	for _, d := range starts {
		bc.termStarts = append(bc.termStarts, d.Time)
	}
	bc.policy = Policy{
		BestOnly:    setting(ctx, q, tenantID, branchID, "fees.discount_stacking", "stack_with_cap") == "best_only",
		CapPercentH: int64(setting(ctx, q, tenantID, branchID, "fees.discount_cap_percent", 100)) * 100,
	}
	bc.dueDay = setting(ctx, q, tenantID, branchID, "fees.invoice_due_day", 10)
	if bc.rules, err = q.RuleDiscountTypes(ctx, tenantID); err != nil {
		return nil, err
	}
	return bc, nil
}

// checkPeriod validates the period against the year.
func (bc *billingContext) checkPeriod(pd period) error {
	start, end := bc.year.StartDate.Time, bc.year.EndDate.Time
	if pd.kind == "monthly" {
		first := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
		if pd.month.Before(first) || pd.month.After(end) {
			return fieldErr("month", "in_year", "The month must fall inside the academic year.")
		}
	}
	return nil
}

func monthsBetween(a, b time.Time) int {
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}

// draftInvoice is a computed (not yet issued) invoice.
type draftInvoice struct {
	enrollment  sqlc.BillableEnrollmentsRow
	structureID uuid.UUID
	label       string
	issue, due  time.Time
	lines       []LineResult
	totals      Totals
}

// build computes one student's invoice for the period. It returns a skip reason instead when there is nothing
// to bill (no structure, wrong billing mode, nothing due this period, already invoiced).
func (s *Service) build(ctx context.Context, q *sqlc.Queries, p *auth.Principal, bc *billingContext, e sqlc.BillableEnrollmentsRow, pd period) (*draftInvoice, string, error) {
	label := pd.label()
	exists, err := q.LiveInvoiceExists(ctx, sqlc.LiveInvoiceExistsParams{
		TenantID: p.TenantID, StudentID: e.StudentID, AcademicYearID: bc.yearID, PeriodLabel: label,
	})
	if err != nil || exists {
		return nil, "already_invoiced", err
	}
	sid, err := q.StructureFor(ctx, sqlc.StructureForParams{TenantID: p.TenantID, AcademicYearID: bc.yearID, ClassID: e.ClassID, Category: e.Category})
	if database.IsNoRows(err) {
		return nil, "no_fee_structure", nil
	}
	if err != nil {
		return nil, "", err
	}
	st, err := loadStructure(ctx, q, p, sid)
	if err != nil {
		return nil, "", err
	}
	planRaw, err := q.DefaultInstallmentPlan(ctx, sqlc.DefaultInstallmentPlanParams{TenantID: p.TenantID, FeeStructureID: sid})
	hasPlan := err == nil
	if err != nil && !database.IsNoRows(err) {
		return nil, "", err
	}
	d := &draftInvoice{enrollment: e, structureID: sid, label: label, issue: pd.issue}
	var charges []ChargeLine
	switch {
	case pd.kind == "installment" && !hasPlan:
		return nil, "billed_monthly", nil // structure without a default plan is billed by monthly batches
	case pd.kind == "monthly" && hasPlan:
		return nil, "billed_by_installment", nil
	case pd.kind == "installment":
		var plan []storedInstallment
		_ = json.Unmarshal(planRaw, &plan)
		if pd.seq < 1 || pd.seq > len(plan) {
			return nil, "no_such_installment", nil
		}
		shares := make([]int64, len(plan))
		for i, x := range plan {
			shares[i] = x.PercentBP
		}
		inst := plan[pd.seq-1]
		d.due, _ = time.Parse(time.DateOnly, inst.DueDate)
		for _, l := range st.Lines {
			amt := split(l.AnnualMinor, shares)[pd.seq-1]
			charges = append(charges, ChargeLine{FeeHeadID: l.FeeHeadID, GrossMinor: amt,
				Description: fmt.Sprintf("%s — %s (%s%%)", l.FeeHeadName, inst.Label, percentNumber(inst.PercentBP))})
		}
		label := fmt.Sprintf("%s (%s%%)", inst.Label, percentNumber(inst.PercentBP))
		tl, err := s.installmentTransport(ctx, q, p.TenantID, bc, e.StudentID, pd.seq, shares, label)
		if err != nil {
			return nil, "", err
		}
		hl, err := s.installmentHostel(ctx, q, p.TenantID, bc, e.StudentID, pd.seq, shares, label)
		if err != nil {
			return nil, "", err
		}
		for _, l := range []*ChargeLine{tl, hl} {
			if l != nil {
				charges = append(charges, *l)
			}
		}
	default:
		if charges, err = s.monthlyCharges(ctx, q, p, bc, e, st, pd); err != nil {
			return nil, "", err
		}
		tl, err := s.monthlyTransport(ctx, q, p.TenantID, bc, e.StudentID, pd)
		if err != nil {
			return nil, "", err
		}
		hl, err := s.monthlyHostel(ctx, q, p.TenantID, bc, e.StudentID, pd)
		if err != nil {
			return nil, "", err
		}
		for _, l := range []*ChargeLine{tl, hl} {
			if l != nil {
				charges = append(charges, *l)
			}
		}
		d.due = time.Date(pd.month.Year(), pd.month.Month(), bc.dueDay, 0, 0, 0, 0, time.UTC)
		if pd.due != nil {
			d.due = *pd.due
		}
	}
	if d.due.Before(d.issue) {
		d.due = d.issue
	}
	charges = slices.DeleteFunc(charges, func(c ChargeLine) bool { return c.GrossMinor == 0 })
	if len(charges) == 0 {
		return nil, "nothing_due", nil
	}
	discounts, err := s.discountsFor(ctx, q, p, bc, e, pd.issue)
	if err != nil {
		return nil, "", err
	}
	d.lines, d.totals = Compute(charges, discounts, bc.policy)
	return d, "", nil
}

// monthlyCharges picks the lines due in the month: monthly lines in their months, quarterly every third month
// from the year start, term lines in a month where a term starts (no terms: the first month), and yearly /
// one-time lines the first time the student is billed (yearly: once per year; one-time: once ever).
func (s *Service) monthlyCharges(ctx context.Context, q *sqlc.Queries, p *auth.Principal, bc *billingContext,
	e sqlc.BillableEnrollmentsRow, st Structure, pd period) ([]ChargeLine, error) {
	n := monthsBetween(bc.year.StartDate.Time, pd.month)
	inYear, err := q.BilledHeads(ctx, sqlc.BilledHeadsParams{TenantID: p.TenantID, StudentID: e.StudentID, AcademicYearID: &bc.yearID})
	if err != nil {
		return nil, err
	}
	ever, err := q.BilledHeads(ctx, sqlc.BilledHeadsParams{TenantID: p.TenantID, StudentID: e.StudentID})
	if err != nil {
		return nil, err
	}
	termStart := slices.ContainsFunc(bc.termStarts, func(t time.Time) bool {
		return t.Year() == pd.month.Year() && t.Month() == pd.month.Month()
	})
	monthName := pd.month.Format("Jan 2006")
	var out []ChargeLine
	for _, l := range st.Lines {
		due := false
		switch l.Frequency {
		case "monthly":
			due = len(l.ApplicableMonths) == 0 || slices.Contains(l.ApplicableMonths, int16(pd.month.Month())) //nolint:gosec // 1..12
		case "quarterly":
			due = n%3 == 0
		case "term":
			due = termStart || (len(bc.termStarts) == 0 && n == 0)
		case "yearly":
			due = !slices.Contains(inYear, l.FeeHeadID)
		case "one_time":
			due = !slices.Contains(ever, l.FeeHeadID)
		}
		if due {
			out = append(out, ChargeLine{FeeHeadID: l.FeeHeadID, GrossMinor: l.AmountMinor, Description: l.FeeHeadName + " — " + monthName})
		}
	}
	return out, nil
}

// discountsFor collects the student's approved grants valid on the issue date plus matching rule discounts.
func (s *Service) discountsFor(ctx context.Context, q *sqlc.Queries, p *auth.Principal, bc *billingContext,
	e sqlc.BillableEnrollmentsRow, on time.Time) ([]CalcDiscount, error) {
	grants, err := q.StudentGrantedDiscounts(ctx, sqlc.StudentGrantedDiscountsParams{
		TenantID: p.TenantID, StudentID: e.StudentID, AcademicYearID: bc.yearID, OnDate: pgtype.Date{Time: on, Valid: true},
	})
	if err != nil {
		return nil, err
	}
	var out []CalcDiscount
	add := func(id uuid.UUID, name, kind string, pct *int32, amt *int64, heads []uuid.UUID, maxAmt *int64) {
		d := CalcDiscount{TypeID: id, Name: name, Fixed: kind == "fixed", HeadIDs: heads}
		if pct != nil {
			d.PercentH = int64(*pct)
		}
		if amt != nil {
			d.AmountMinor = *amt
		}
		if maxAmt != nil {
			d.MaxMinor = *maxAmt
		}
		out = append(out, d)
	}
	for _, g := range grants {
		add(g.ID, g.Name, g.Kind, g.PercentHundredths, g.AmountMinor, g.AppliesToFeeHeadIds, g.MaxAmountMinor)
	}
	for _, r := range bc.rules {
		switch r.Rule {
		case "category":
			var cfg struct{ Categories []string }
			_ = json.Unmarshal(r.RuleConfig, &cfg)
			if e.Category != nil && slices.Contains(cfg.Categories, *e.Category) {
				add(r.ID, r.Name, r.Kind, r.PercentHundredths, r.AmountMinor, r.AppliesToFeeHeadIds, r.MaxAmountMinor)
			}
		case "staff_child":
			ok, err := q.IsStaffChild(ctx, sqlc.IsStaffChildParams{TenantID: p.TenantID, StudentID: e.StudentID})
			if err != nil {
				return nil, err
			}
			if ok {
				add(r.ID, r.Name, r.Kind, r.PercentHundredths, r.AmountMinor, r.AppliesToFeeHeadIds, r.MaxAmountMinor)
			}
		case "sibling":
			order, err := q.SiblingOrder(ctx, sqlc.SiblingOrderParams{TenantID: p.TenantID, StudentID: e.StudentID})
			if err != nil {
				return nil, err
			}
			var cfg map[string]int64
			_ = json.Unmarshal(r.RuleConfig, &cfg)
			byOrd := map[int]int64{}
			for k, v := range cfg {
				var n int
				_, _ = fmt.Sscan(k, &n)
				byOrd[n] = v
			}
			if pct := siblingPercent(byOrd, slices.Index(order, e.StudentID)+1); pct > 0 {
				v := int32(pct) //nolint:gosec // ≤ 10000
				add(r.ID, r.Name, "percentage", &v, nil, r.AppliesToFeeHeadIds, r.MaxAmountMinor)
			}
		}
	}
	return out, nil
}

// issue numbers and stores a draft invoice inside tx.
func (s *Service) issue(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, bc *billingContext, d *draftInvoice, batchID *uuid.UUID) (uuid.UUID, error) {
	number, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "invoice", &bc.branchID)
	if err != nil {
		return uuid.Nil, err
	}
	id := uuid.Must(uuid.NewV7())
	if err := q.InsertInvoice(ctx, sqlc.InsertInvoiceParams{
		ID: id, TenantID: p.TenantID, BranchID: bc.branchID, AcademicYearID: bc.yearID, StudentID: d.enrollment.StudentID,
		EnrollmentID: d.enrollment.ID, FeeStructureID: &d.structureID, BatchID: batchID, Number: number,
		PeriodLabel: d.label, IssueDate: pgDate(d.issue), DueDate: pgDate(d.due), GrossMinor: d.totals.GrossMinor,
		DiscountMinor: d.totals.DiscountMinor, NetMinor: d.totals.NetMinor, CreatedBy: &p.UserID,
	}); err != nil {
		return uuid.Nil, err
	}
	for i, l := range d.lines {
		bd, _ := json.Marshal(l.Breakdown)
		if err := q.InsertInvoiceLine(ctx, sqlc.InsertInvoiceLineParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, InvoiceID: id, FeeHeadID: l.FeeHeadID, Description: l.Description,
			GrossMinor: l.GrossMinor, DiscountMinor: l.DiscountMinor, NetMinor: l.NetMinor, DiscountBreakdown: bd,
			Sort: int32(i), //nolint:gosec // few lines
		}); err != nil {
			return uuid.Nil, err
		}
	}
	// An advance (overpayment) is used up by the next invoices automatically.
	used, err := applyCredits(ctx, q, p.TenantID, d.enrollment.StudentID, id, d.totals.NetMinor)
	if err != nil {
		return uuid.Nil, err
	}
	return id, s.postIssue(ctx, tx, p.TenantID, &p.UserID, bc.branchID, id, number, d.label, d.issue, d.totals, used)
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }
