package payroll

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// One-time earnings and deductions per run, and loan/advance recovery overrides (P1, D105).

const maxAdjustments = 2000

var (
	errAdjustment   = apperr.NotFound("One-time item")
	errRunLocked    = apperr.Conflict("run_not_editable", "Reopen the run to change its one-time pay.")
	errTooManyAdjs  = apperr.Conflict("too_many_adjustments", "A run can hold up to 2000 one-time items.")
	errNotInRunCode = "not_in_run"
)

// AdjustmentInput is a one-time earning or deduction for one employee in a run.
type AdjustmentInput struct {
	EmployeeID  string `json:"employee_id" validate:"required,uuid"`
	Kind        string `json:"kind" validate:"required,oneof=earning deduction"`
	Category    string `json:"category" validate:"required,oneof=bonus arrears allowance overtime fine recovery other"`
	Label       string `json:"label" validate:"max=60"`
	AmountMinor int64  `json:"amount_minor" validate:"min=1,max=100000000000"`
	IsTaxable   bool   `json:"is_taxable"`
	Note        string `json:"note" validate:"max=200"`
}

type bulkAdjustments struct {
	Items []AdjustmentInput `json:"items" validate:"required,min=1,max=2000,dive"`
}

type recoveryInput struct {
	// AmountMinor nil clears the override (the instalment applies again); 0 skips recovery this month.
	AmountMinor *int64 `json:"amount_minor" validate:"omitempty,min=0"`
	Note        string `json:"note" validate:"max=200"`
}

// AdjustmentRow is a one-time item with what the payslip actually carries.
type AdjustmentRow struct {
	ID           uuid.UUID `json:"id"`
	EmployeeID   uuid.UUID `json:"employee_id"`
	EmployeeName string    `json:"employee_name"`
	EmployeeCode string    `json:"employee_code"`
	Kind         string    `json:"kind"`
	Category     string    `json:"category"`
	Label        string    `json:"label"`
	AmountMinor  int64     `json:"amount_minor"`
	IsTaxable    bool      `json:"is_taxable"`
	Note         string    `json:"note"`
	// AppliedMinor is what the computed payslip carries (a deduction is capped at net pay); null before compute.
	AppliedMinor *int64    `json:"applied_minor"`
	CreatedAt    time.Time `json:"created_at"`
}

// RecoveryRow is a loan or advance due this run, with its override.
type RecoveryRow struct {
	LoanID           uuid.UUID `json:"loan_id"`
	EmployeeID       uuid.UUID `json:"employee_id"`
	EmployeeName     string    `json:"employee_name"`
	EmployeeCode     string    `json:"employee_code"`
	Kind             string    `json:"kind"`
	InstallmentMinor int64     `json:"installment_minor"`
	OutstandingMinor int64     `json:"outstanding_minor"`
	OverrideMinor    *int64    `json:"override_minor"`
	Note             string    `json:"note"`
	PlannedMinor     int64     `json:"planned_minor"`
	// RecoveredMinor is what the computed payslip took (capped at net pay); null before compute.
	RecoveredMinor *int64 `json:"recovered_minor"`
}

// Adjustments is a run's one-time pay.
type Adjustments struct {
	Editable    bool            `json:"editable"`
	Computed    bool            `json:"computed"`
	Items       []AdjustmentRow `json:"items"`
	Recoveries  []RecoveryRow   `json:"recoveries"`
	EarningsMin int64           `json:"earnings_minor"`
	Deductions  int64           `json:"deductions_minor"`
}

func notFound(err, nf error) error {
	if database.IsNoRows(err) {
		return nf
	}
	return err
}

func editable(status string) bool { return status == "draft" || status == "computed" }

// runOneTime loads a run's items grouped by employee, earnings first, each kind in entry order.
func runOneTime(ctx context.Context, q *sqlc.Queries, tenantID, runID uuid.UUID) (map[uuid.UUID][]OneTime, error) {
	rows, err := q.PaList(ctx, sqlc.PaListParams{TenantID: tenantID, PayrollRunID: runID})
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]OneTime{}
	for _, r := range rows {
		out[r.EmployeeID] = append(out[r.EmployeeID], OneTime{ID: r.ID, Kind: r.Kind, Category: r.Category, Label: r.Label,
			AmountMinor: r.AmountMinor, Taxable: r.IsTaxable})
	}
	return out, nil
}

// runOverrides maps loan → override amount for a run.
func runOverrides(ctx context.Context, q *sqlc.Queries, tenantID, runID uuid.UUID) (map[uuid.UUID]sqlc.PayrollRecoveryOverride, error) {
	rows, err := q.PaOverrides(ctx, sqlc.PaOverridesParams{TenantID: tenantID, PayrollRunID: runID})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]sqlc.PayrollRecoveryOverride, len(rows))
	for _, r := range rows {
		out[r.LoanID] = r
	}
	return out, nil
}

// Adjustments lists a run's one-time items and the loans it recovers.
func (s *Service) Adjustments(ctx context.Context, p *auth.Principal, runID uuid.UUID) (Adjustments, error) {
	var out Adjustments
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, runID)
		if err != nil {
			return err
		}
		out, err = s.adjustments(ctx, q, p, r)
		return err
	})
	return out, err
}

func (s *Service) adjustments(ctx context.Context, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun) (Adjustments, error) {
	out := Adjustments{Editable: editable(r.Status), Computed: r.Status != "draft", Items: []AdjustmentRow{}, Recoveries: []RecoveryRow{}}
	rows, err := q.PaList(ctx, sqlc.PaListParams{TenantID: p.TenantID, PayrollRunID: r.ID})
	if err != nil {
		return out, err
	}
	applied := map[uuid.UUID]int64{}
	if out.Computed {
		slips, err := q.PaRunSlipLines(ctx, sqlc.PaRunSlipLinesParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return out, err
		}
		for _, sl := range slips {
			var lines []Line
			_ = json.Unmarshal(sl.Lines, &lines)
			for _, l := range lines {
				if l.RefID != nil {
					applied[*l.RefID] += l.AmountMinor
				}
			}
		}
	}
	for _, a := range rows {
		row := AdjustmentRow{ID: a.ID, EmployeeID: a.EmployeeID, EmployeeName: a.EmployeeName, EmployeeCode: a.EmployeeCode,
			Kind: a.Kind, Category: a.Category, Label: a.Label, AmountMinor: a.AmountMinor, IsTaxable: a.IsTaxable, Note: a.Note,
			CreatedAt: a.CreatedAt}
		if out.Computed {
			v := applied[a.ID]
			row.AppliedMinor = &v
		}
		if a.Kind == "earning" {
			out.EarningsMin += a.AmountMinor
		} else {
			out.Deductions += a.AmountMinor
		}
		out.Items = append(out.Items, row)
	}
	loans, err := q.PaRunLoans(ctx, sqlc.PaRunLoansParams{TenantID: p.TenantID, BranchID: r.BranchID, Period: r.Period, PayrollRunID: r.ID})
	if err != nil {
		return out, err
	}
	ovs, err := runOverrides(ctx, q, p.TenantID, r.ID)
	if err != nil {
		return out, err
	}
	took := map[uuid.UUID]int64{}
	if out.Computed {
		recs, err := q.PaRunRecoveries(ctx, sqlc.PaRunRecoveriesParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return out, err
		}
		for _, x := range recs {
			took[x.LoanID] += x.AmountMinor
		}
	}
	for _, l := range loans {
		if l.OutstandingMinor <= 0 {
			continue
		}
		row := RecoveryRow{LoanID: l.ID, EmployeeID: l.EmployeeID, EmployeeName: l.EmployeeName, EmployeeCode: l.EmployeeCode,
			Kind: l.Kind, InstallmentMinor: l.InstallmentMinor, OutstandingMinor: l.OutstandingMinor}
		if ov, ok := ovs[l.ID]; ok {
			v := ov.AmountMinor
			row.OverrideMinor, row.Note = &v, ov.Note
		}
		row.PlannedMinor = RecoveryWant(l.InstallmentMinor, l.OutstandingMinor, row.OverrideMinor)
		if out.Computed {
			v := took[l.ID]
			row.RecoveredMinor = &v
		}
		out.Recoveries = append(out.Recoveries, row)
	}
	return out, nil
}

// lockEditable locks a run for a one-time pay change.
func (s *Service) lockEditable(ctx context.Context, q *sqlc.Queries, p *auth.Principal, runID uuid.UUID) (sqlc.PayrollRun, error) {
	r, err := s.loadRun(ctx, q, p, runID) // locks the row
	if err != nil {
		return r, err
	}
	if !editable(r.Status) {
		return r, errRunLocked
	}
	return r, nil
}

// runStaff is the set of staff a run can pay (employed in its branch during the period).
func runStaff(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, r sqlc.PayrollRun) (map[uuid.UUID]sqlc.PrRunEmployeesRow, error) {
	start := r.Period.Time
	emps, err := q.PrRunEmployees(ctx, sqlc.PrRunEmployeesParams{TenantID: tenantID, BranchID: r.BranchID,
		PeriodStart: pgDate(start), PeriodEnd: pgDate(start.AddDate(0, 1, -1))})
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]sqlc.PrRunEmployeesRow, len(emps))
	for _, e := range emps {
		out[e.ID] = e
	}
	return out, nil
}

// normAdjustment checks an item against the run's staff and fills the default label.
func normAdjustment(in AdjustmentInput, staff map[uuid.UUID]sqlc.PrRunEmployeesRow, prefix string) (sqlc.PaInsertParams, []apperr.FieldError) {
	var errs []apperr.FieldError
	out := sqlc.PaInsertParams{Kind: in.Kind, Category: in.Category, Label: strings.TrimSpace(in.Label), AmountMinor: in.AmountMinor,
		IsTaxable: in.IsTaxable && in.Kind == "earning", Note: strings.TrimSpace(in.Note)}
	id, err := uuid.Parse(in.EmployeeID)
	if _, ok := staff[id]; err != nil || !ok {
		errs = append(errs, apperr.FieldError{Field: prefix + "employee_id", Code: errNotInRunCode,
			Message: "This person isn't on this run's staff for the month."})
	}
	out.EmployeeID = id
	if !validCategory(in.Kind, in.Category) {
		errs = append(errs, apperr.FieldError{Field: prefix + "category", Code: "kind",
			Message: fmt.Sprintf("%s isn't a %s category.", categoryLabels[in.Category], in.Kind)})
	}
	if out.Label == "" {
		out.Label = categoryLabels[in.Category]
	}
	return out, errs
}

// afterChange recomputes a computed run so its payslips carry the change.
func (s *Service) afterChange(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun) (Adjustments, error) {
	if r.Status == "computed" {
		if err := s.computeRun(ctx, tx, q, p, r); err != nil {
			return Adjustments{}, err
		}
		fresh, err := q.PrLockRun(ctx, sqlc.PrLockRunParams{TenantID: p.TenantID, ID: r.ID})
		if err != nil {
			return Adjustments{}, err
		}
		r = fresh
	}
	return s.adjustments(ctx, q, p, r)
}

// AddAdjustments adds one or more one-time items to a run (all or none).
func (s *Service) AddAdjustments(ctx context.Context, p *auth.Principal, runID uuid.UUID, items []AdjustmentInput, m audit.Meta) (Adjustments, error) {
	var out Adjustments
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.lockEditable(ctx, q, p, runID)
		if err != nil {
			return err
		}
		n, err := q.PaCount(ctx, sqlc.PaCountParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return err
		}
		if int(n)+len(items) > maxAdjustments {
			return errTooManyAdjs
		}
		staff, err := runStaff(ctx, q, p.TenantID, r)
		if err != nil {
			return err
		}
		var errs []apperr.FieldError
		rows := make([]sqlc.PaInsertParams, 0, len(items))
		for i, in := range items {
			row, fe := normAdjustment(in, staff, "items."+strconv.Itoa(i)+".")
			errs = append(errs, fe...)
			rows = append(rows, row)
		}
		if len(errs) > 0 {
			return apperr.Validation(errs)
		}
		var total int64
		for _, row := range rows {
			row.ID, row.TenantID, row.PayrollRunID, row.CreatedBy = uuid.Must(uuid.NewV7()), p.TenantID, r.ID, &p.UserID
			if err := q.PaInsert(ctx, row); err != nil {
				return err
			}
			total += row.AmountMinor
		}
		if out, err = s.afterChange(ctx, tx, q, p, r); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.adjustment.add", "payroll_run", r.ID, &r.BranchID, nil,
			map[string]any{"items": len(rows), "amount_minor": total}, m)
	})
	return out, err
}

// UpdateAdjustment changes a one-time item.
func (s *Service) UpdateAdjustment(ctx context.Context, p *auth.Principal, runID, id uuid.UUID, in AdjustmentInput, m audit.Meta) (Adjustments, error) {
	var out Adjustments
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.lockEditable(ctx, q, p, runID)
		if err != nil {
			return err
		}
		old, err := q.PaGet(ctx, sqlc.PaGetParams{TenantID: p.TenantID, PayrollRunID: r.ID, ID: id})
		if err != nil {
			return notFound(err, errAdjustment)
		}
		staff, err := runStaff(ctx, q, p.TenantID, r)
		if err != nil {
			return err
		}
		row, errs := normAdjustment(in, staff, "")
		if len(errs) > 0 {
			return apperr.Validation(errs)
		}
		if err := q.PaUpdate(ctx, sqlc.PaUpdateParams{TenantID: p.TenantID, ID: id, EmployeeID: row.EmployeeID, Kind: row.Kind,
			Category: row.Category, Label: row.Label, AmountMinor: row.AmountMinor, IsTaxable: row.IsTaxable, Note: row.Note}); err != nil {
			return err
		}
		if out, err = s.afterChange(ctx, tx, q, p, r); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.adjustment.update", "payroll_adjustment", id, &r.BranchID,
			map[string]any{"employee_id": old.EmployeeID, "kind": old.Kind, "label": old.Label, "amount_minor": old.AmountMinor},
			map[string]any{"employee_id": row.EmployeeID, "kind": row.Kind, "label": row.Label, "amount_minor": row.AmountMinor}, m)
	})
	return out, err
}

// DeleteAdjustment removes a one-time item.
func (s *Service) DeleteAdjustment(ctx context.Context, p *auth.Principal, runID, id uuid.UUID, m audit.Meta) (Adjustments, error) {
	var out Adjustments
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.lockEditable(ctx, q, p, runID)
		if err != nil {
			return err
		}
		old, err := q.PaGet(ctx, sqlc.PaGetParams{TenantID: p.TenantID, PayrollRunID: r.ID, ID: id})
		if err != nil {
			return notFound(err, errAdjustment)
		}
		if err := q.PaDelete(ctx, sqlc.PaDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.afterChange(ctx, tx, q, p, r); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.adjustment.delete", "payroll_adjustment", id, &r.BranchID,
			map[string]any{"employee_id": old.EmployeeID, "kind": old.Kind, "label": old.Label, "amount_minor": old.AmountMinor}, nil, m)
	})
	return out, err
}

// SetRecovery overrides (or, with a null amount, clears the override of) a loan's recovery in this run.
func (s *Service) SetRecovery(ctx context.Context, p *auth.Principal, runID, loanID uuid.UUID, in recoveryInput, m audit.Meta) (Adjustments, error) {
	var out Adjustments
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.lockEditable(ctx, q, p, runID)
		if err != nil {
			return err
		}
		loans, err := q.PaRunLoans(ctx, sqlc.PaRunLoansParams{TenantID: p.TenantID, BranchID: r.BranchID, Period: r.Period, PayrollRunID: r.ID})
		if err != nil {
			return err
		}
		var loan *sqlc.PaRunLoansRow
		for i := range loans {
			if loans[i].ID == loanID && loans[i].OutstandingMinor > 0 {
				loan = &loans[i]
			}
		}
		if loan == nil {
			return errLoan
		}
		if in.AmountMinor == nil {
			err = q.PaClearOverride(ctx, sqlc.PaClearOverrideParams{TenantID: p.TenantID, PayrollRunID: r.ID, LoanID: loanID})
		} else {
			if *in.AmountMinor > loan.OutstandingMinor {
				return fieldErr("amount_minor", "max", "That's more than the balance still owed.")
			}
			err = q.PaSetOverride(ctx, sqlc.PaSetOverrideParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, PayrollRunID: r.ID,
				LoanID: loanID, AmountMinor: *in.AmountMinor, Note: strings.TrimSpace(in.Note), CreatedBy: &p.UserID})
		}
		if err != nil {
			return err
		}
		if out, err = s.afterChange(ctx, tx, q, p, r); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.recovery.override", "employee_loan", loanID, &r.BranchID, nil,
			map[string]any{"payroll_run_id": r.ID, "amount_minor": in.AmountMinor}, m)
	})
	return out, err
}
