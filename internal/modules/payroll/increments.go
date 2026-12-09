package payroll

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Bulk increments (P4, D108): one rule raises the latest salary of every chosen person as a new revision from an
// effective date. A date back in months already approved is settled as arrears on the next run.

const maxIncrementRows = 2000

var errNothingToApply = apperr.Rule("nothing_to_apply", "No one in this selection can take the increment.")

type incrementRequest struct {
	Label           string   `json:"label" validate:"omitempty,max=80"`
	EffectiveFrom   string   `json:"effective_from" validate:"required,datetime=2006-01-02"`
	Mode            string   `json:"mode" validate:"required,oneof=percent fixed"`
	Target          string   `json:"target" validate:"required,oneof=basic earnings"`
	RateBp          *int32   `json:"rate_bp" validate:"omitempty,min=-5000,max=20000"`
	AmountMinor     *int64   `json:"amount_minor"`
	RoundToMinor    int64    `json:"round_to_minor" validate:"min=0,max=100000000"`
	BranchID        *string  `json:"branch_id" validate:"omitempty,uuid"`
	DepartmentIDs   []string `json:"department_ids" validate:"omitempty,max=200,dive,uuid"`
	DesignationIDs  []string `json:"designation_ids" validate:"omitempty,max=200,dive,uuid"`
	StructureIDs    []string `json:"structure_ids" validate:"omitempty,max=200,dive,uuid"`
	EmploymentTypes []string `json:"employment_types" validate:"omitempty,max=4,dive,oneof=permanent contract visiting probation"`
	EmployeeIDs     []string `json:"employee_ids" validate:"omitempty,max=2000,dive,uuid"`
}

// IncrementRow is one person in a preview.
type IncrementRow struct {
	EmployeeID      uuid.UUID `json:"employee_id"`
	FullName        string    `json:"full_name"`
	EmployeeCode    string    `json:"employee_code"`
	BranchName      string    `json:"branch_name"`
	DepartmentName  string    `json:"department_name"`
	DesignationName string    `json:"designation_name"`
	StructureName   string    `json:"structure_name"`
	CurrentFrom     *Date     `json:"current_from"`
	GrossBefore     int64     `json:"gross_before_minor"`
	GrossAfter      int64     `json:"gross_after_minor"`
	// Skip is why the person can't take it: no_salary, not_after_latest, before_joining, after_exit,
	// structure_inactive, no_change or a salary rule code.
	Skip *string `json:"skip"`

	structureID uuid.UUID
	amounts     map[string]int64
	breakdown   Breakdown
	latestID    uuid.UUID
}

// IncrementPreview is what an increment would do.
type IncrementPreview struct {
	Rows        []IncrementRow `json:"rows"`
	Employees   int            `json:"employees"`
	Skipped     int            `json:"skipped"`
	GrossBefore int64          `json:"gross_before_minor"`
	GrossAfter  int64          `json:"gross_after_minor"`
	// ArrearsMonths counts months from the effective date already approved on the old salary for these staff;
	// they're paid as arrears on the next run.
	ArrearsMonths int `json:"arrears_months"`
}

// Increment is an applied batch.
type Increment struct {
	ID            uuid.UUID      `json:"id"`
	Label         string         `json:"label"`
	EffectiveFrom Date           `json:"effective_from"`
	Mode          string         `json:"mode"`
	Target        string         `json:"target"`
	RateBp        *int32         `json:"rate_bp"`
	AmountMinor   *int64         `json:"amount_minor"`
	RoundToMinor  int64          `json:"round_to_minor"`
	Filters       map[string]any `json:"filters"`
	Employees     int32          `json:"employees"`
	Live          int32          `json:"live"`
	GrossBefore   int64          `json:"gross_before_minor"`
	GrossAfter    int64          `json:"gross_after_minor"`
	CreatedByName string         `json:"created_by_name"`
	CreatedAt     time.Time      `json:"created_at"`
}

func (in incrementRequest) rule() (IncrementRule, error) {
	r := IncrementRule{Mode: in.Mode, Target: in.Target, RoundTo: in.RoundToMinor}
	switch in.Mode {
	case "percent":
		if in.RateBp == nil || *in.RateBp == 0 {
			return r, fieldErr("rate_bp", "required", "Enter the increment percentage.")
		}
		if in.AmountMinor != nil {
			return r, fieldErr("amount_minor", "not_allowed", "A percentage increment has no amount.")
		}
		r.RateBp = *in.RateBp
	case "fixed":
		if in.Target != "basic" {
			return r, fieldErr("target", "basic_only", "A fixed amount is added to basic pay.")
		}
		if in.AmountMinor == nil || *in.AmountMinor == 0 {
			return r, fieldErr("amount_minor", "required", "Enter the amount to add.")
		}
		if *in.AmountMinor < -100_000_000_00 || *in.AmountMinor > 100_000_000_00 {
			return r, fieldErr("amount_minor", "range", "That amount is too large.")
		}
		if in.RateBp != nil {
			return r, fieldErr("rate_bp", "not_allowed", "A fixed increment has no percentage.")
		}
		r.Amount = *in.AmountMinor
	}
	return r, nil
}

func uuids(in []string) []uuid.UUID {
	if len(in) == 0 {
		return nil
	}
	out := make([]uuid.UUID, len(in))
	for i, s := range in {
		out[i] = uuid.MustParse(s)
	}
	return out
}

func skip(code string) *string { return &code }

// incrementPreview prices the increment for everyone in the filters.
func (s *Service) incrementPreview(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in incrementRequest) (
	IncrementPreview, time.Time, error) {
	out := IncrementPreview{Rows: []IncrementRow{}}
	from, _ := time.Parse(time.DateOnly, in.EffectiveFrom)
	rule, err := in.rule()
	if err != nil {
		return out, from, err
	}
	params := sqlc.IncCandidatesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, DepartmentIds: uuids(in.DepartmentIDs),
		DesignationIds: uuids(in.DesignationIDs), StructureIds: uuids(in.StructureIDs), EmployeeIds: uuids(in.EmployeeIDs)}
	if len(in.EmploymentTypes) > 0 {
		params.EmploymentTypes = in.EmploymentTypes
	}
	if in.BranchID != nil {
		b := uuid.MustParse(*in.BranchID)
		if !p.CanAccessBranch(b) {
			return out, from, apperr.NotFound("Branch")
		}
		params.BranchID = &b
	}
	rows, err := q.IncCandidates(ctx, params)
	if err != nil {
		return out, from, err
	}
	if len(rows) > maxIncrementRows {
		return out, from, apperr.Rule("too_many_staff", "Narrow the selection to at most 2000 staff at a time.")
	}
	comps, err := s.components(ctx, q, p.TenantID)
	if err != nil {
		return out, from, err
	}
	cc := make([]Component, len(comps))
	fixed := map[uuid.UUID]bool{}
	var basicID uuid.UUID
	for i, c := range comps {
		cc[i] = calcComponent(c)
		fixed[c.ID] = c.Calc != "percent_of_basic"
		if c.IsBasic {
			basicID = c.ID
		}
	}
	type st struct {
		active bool
		lines  []StructureLine
	}
	structs := map[uuid.UUID]*st{}
	var ok []uuid.UUID
	for _, c := range rows {
		row := IncrementRow{EmployeeID: c.EmployeeID, FullName: c.FullName, EmployeeCode: c.EmployeeCode,
			BranchName: c.BranchName, DepartmentName: c.DepartmentName, DesignationName: c.DesignationName,
			StructureName: c.StructureName, GrossBefore: c.GrossMinor}
		switch {
		case !c.HasSalary:
			row.Skip = skip("no_salary")
		case !from.After(c.EffectiveFrom.Time):
			row.Skip = skip("not_after_latest")
		case from.Before(c.JoiningDate.Time):
			row.Skip = skip("before_joining")
		case c.ExitDate.Valid && from.After(c.ExitDate.Time):
			row.Skip = skip("after_exit")
		}
		if c.HasSalary {
			d := fromPG(c.EffectiveFrom)
			row.CurrentFrom = &d
		}
		if row.Skip == nil {
			sx, seen := structs[c.SalaryStructureID]
			if !seen {
				stRow, err := q.PayGetStructure(ctx, sqlc.PayGetStructureParams{TenantID: p.TenantID, ID: c.SalaryStructureID})
				if err != nil {
					return out, from, err
				}
				lines, err := structureLines(ctx, q, p.TenantID, c.SalaryStructureID)
				if err != nil {
					return out, from, err
				}
				sx = &st{active: stRow.IsActive, lines: lines}
				structs[c.SalaryStructureID] = sx
			}
			var lines []Line
			_ = json.Unmarshal(c.Lines, &lines)
			amounts := map[string]int64{}
			_ = json.Unmarshal(c.Amounts, &amounts)
			newAmounts := IncrementAmounts(rule, lines, fixed, basicID, amounts)
			parsed, _ := parseAmounts(newAmounts)
			b, err := Compute(cc, sx.lines, parsed)
			var ae *apperr.Error
			switch {
			case !sx.active:
				row.Skip = skip("structure_inactive")
			case errors.As(err, &ae):
				row.Skip = skip(ae.Code)
			case err != nil:
				return out, from, err
			case b.GrossMinor == c.GrossMinor:
				row.Skip = skip("no_change")
			default:
				row.GrossAfter = b.GrossMinor
				row.structureID, row.amounts, row.breakdown, row.latestID = c.SalaryStructureID, newAmounts, b, c.SalaryID
			}
		}
		if row.Skip == nil {
			out.Employees++
			out.GrossBefore += row.GrossBefore
			out.GrossAfter += row.GrossAfter
			ok = append(ok, c.EmployeeID)
		} else {
			out.Skipped++
			row.GrossAfter = row.GrossBefore
		}
		out.Rows = append(out.Rows, row)
	}
	if len(ok) > 0 {
		latest, err := q.IncLatestPeriod(ctx, sqlc.IncLatestPeriodParams{TenantID: p.TenantID, EmployeeIds: ok})
		if err != nil {
			return out, from, err
		}
		eff := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
		if l := latest.Time; !l.Before(eff) {
			out.ArrearsMonths = (l.Year()-eff.Year())*12 + int(l.Month()-eff.Month()) + 1
		}
	}
	return out, from, nil
}

// PreviewIncrement shows who an increment reaches and their new gross, without saving.
func (s *Service) PreviewIncrement(ctx context.Context, p *auth.Principal, in incrementRequest) (IncrementPreview, error) {
	var out IncrementPreview
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, _, err = s.incrementPreview(ctx, q, p, in)
		return err
	})
	return out, err
}

// ApplyIncrement adds a revision for everyone the preview accepts, as one batch.
func (s *Service) ApplyIncrement(ctx context.Context, p *auth.Principal, in incrementRequest, m audit.Meta) (Increment, error) {
	var out Increment
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		pv, from, err := s.incrementPreview(ctx, q, p, in)
		if err != nil {
			return err
		}
		if pv.Employees == 0 {
			return errNothingToApply
		}
		label := strings.TrimSpace(in.Label)
		if label == "" {
			label = "Increment from " + from.Format("2 January 2006")
		}
		filters, _ := json.Marshal(map[string]any{"branch_id": in.BranchID, "department_ids": in.DepartmentIDs,
			"designation_ids": in.DesignationIDs, "structure_ids": in.StructureIDs,
			"employment_types": in.EmploymentTypes, "employee_ids": in.EmployeeIDs})
		id := uuid.Must(uuid.NewV7())
		if err := q.IncInsert(ctx, sqlc.IncInsertParams{ID: id, TenantID: p.TenantID, Label: label,
			EffectiveFrom: pgDate(from), Mode: in.Mode, Target: in.Target, RateBp: in.RateBp, AmountMinor: in.AmountMinor,
			RoundToMinor: in.RoundToMinor, Filters: filters, Employees: int32(pv.Employees), //nolint:gosec // ≤ 2000
			GrossBeforeMinor: pv.GrossBefore, GrossAfterMinor: pv.GrossAfter, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		end := pgDate(from.AddDate(0, 0, -1))
		for _, r := range pv.Rows {
			if r.Skip != nil {
				continue
			}
			if err := q.PayCloseSalary(ctx, sqlc.PayCloseSalaryParams{EffectiveTo: end, TenantID: p.TenantID, ID: r.latestID}); err != nil {
				return err
			}
			amountsJSON, _ := json.Marshal(r.amounts)
			linesJSON, _ := json.Marshal(r.breakdown.Lines)
			if err := q.PayInsertSalary(ctx, sqlc.PayInsertSalaryParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				EmployeeID: r.EmployeeID, SalaryStructureID: r.structureID, EffectiveFrom: pgDate(from), Amounts: amountsJSON,
				Lines: linesJSON, GrossMinor: r.breakdown.GrossMinor, DeductionsMinor: r.breakdown.DeductionsMinor,
				NetMinor: r.breakdown.NetMinor, Reason: &label, CreatedBy: &p.UserID, IncrementID: &id}); err != nil {
				return err
			}
		}
		out = Increment{ID: id, Label: label, EffectiveFrom: Date{from}, Mode: in.Mode, Target: in.Target, RateBp: in.RateBp,
			AmountMinor: in.AmountMinor, RoundToMinor: in.RoundToMinor, Employees: int32(pv.Employees), //nolint:gosec // ≤ 2000
			Live: int32(pv.Employees), GrossBefore: pv.GrossBefore, GrossAfter: pv.GrossAfter, //nolint:gosec // ≤ 2000
			CreatedAt: s.clock.Now()}
		_ = json.Unmarshal(filters, &out.Filters)
		return s.audit(ctx, tx, p, "payroll.increment.apply", "payroll_increment", id, nil, nil,
			map[string]any{"label": label, "effective_from": in.EffectiveFrom, "mode": in.Mode, "target": in.Target,
				"rate_bp": in.RateBp, "amount_minor": in.AmountMinor, "employees": pv.Employees,
				"gross_before_minor": pv.GrossBefore, "gross_after_minor": pv.GrossAfter}, m)
	})
	return out, err
}

// Increments lists applied batches, newest first; live counts revisions of the batch still on record.
func (s *Service) Increments(ctx context.Context, p *auth.Principal) ([]Increment, error) {
	out := []Increment{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.IncList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			x := Increment{ID: r.ID, Label: r.Label, EffectiveFrom: fromPG(r.EffectiveFrom), Mode: r.Mode, Target: r.Target,
				RateBp: r.RateBp, AmountMinor: r.AmountMinor, RoundToMinor: r.RoundToMinor, Employees: r.Employees,
				Live: r.Live, GrossBefore: r.GrossBeforeMinor, GrossAfter: r.GrossAfterMinor,
				CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt}
			_ = json.Unmarshal(r.Filters, &x.Filters)
			out = append(out, x)
		}
		return nil
	})
	return out, err
}

func (h *handler) increments(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Increments(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) previewIncrement(w http.ResponseWriter, r *http.Request) {
	var in incrementRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PreviewIncrement(r.Context(), auth.MustPrincipal(r.Context()), in)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) applyIncrement(w http.ResponseWriter, r *http.Request) {
	var in incrementRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ApplyIncrement(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

