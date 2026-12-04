package fees

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func planOut(r sqlc.GetInstallmentPlanRow, annual int64) Plan {
	var st []storedInstallment
	_ = json.Unmarshal(r.Installments, &st)
	shares := make([]int64, len(st))
	for i, x := range st {
		shares[i] = x.PercentBP
	}
	amounts := split(annual, shares)
	out := Plan{
		ID: r.ID, FeeStructureID: r.FeeStructureID, Name: r.Name, IsDefault: r.IsDefault, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, Installments: make([]Installment, len(st)),
	}
	for i, x := range st {
		out.Installments[i] = Installment{
			Seq: x.Seq, Label: x.Label, DueDate: x.DueDate, Percent: percentNumber(x.PercentBP), AmountMinor: amounts[i],
		}
	}
	return out
}

// parseInstallments validates a schedule: due dates inside the year and strictly increasing, unique labels,
// percentages (max 2 decimals) adding up to exactly 100.
func parseInstallments(in []installmentInput, y sqlc.FeesYearRow) ([]storedInstallment, error) {
	out := make([]storedInstallment, len(in))
	var sum int64
	var prev time.Time
	labels := map[string]bool{}
	for i, x := range in {
		d, err := time.Parse(time.DateOnly, x.DueDate)
		if err != nil {
			return nil, fieldErr("installments", "date", "Use YYYY-MM-DD for due dates.")
		}
		if d.Before(y.StartDate.Time) || d.After(y.EndDate.Time) {
			return nil, fieldErr("installments", "in_year", "Due dates must fall inside the academic year.")
		}
		if i > 0 && !d.After(prev) {
			return nil, fieldErr("installments", "order", "Due dates must be in increasing order.")
		}
		label := strings.TrimSpace(x.Label)
		if labels[strings.ToLower(label)] {
			return nil, fieldErr("installments", "duplicate", "Installment labels must be unique.")
		}
		pct, ok := parsePercent(x.Percent)
		if !ok {
			return nil, fieldErr("installments", "percent", "Percent must be between 0.01 and 100, with at most 2 decimals.")
		}
		labels[strings.ToLower(label)], prev, sum = true, d, sum+pct
		out[i] = storedInstallment{Seq: i + 1, Label: label, DueDate: x.DueDate, PercentBP: pct}
	}
	if sum != 10000 {
		return nil, fieldErr("installments", "sum", "Percentages must add up to exactly 100.")
	}
	return out, nil
}

// SavePlan creates (id nil, structureID set) or updates an installment plan. Marking a plan default clears
// the previous default of the structure.
func (s *Service) SavePlan(ctx context.Context, p *auth.Principal, structureID, id *uuid.UUID, in planRequest, m audit.Meta) (Plan, error) {
	var out Plan
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var before *Plan
		if id != nil {
			r, err := q.GetInstallmentPlan(ctx, sqlc.GetInstallmentPlanParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errPlanFound
			}
			if err != nil {
				return err
			}
			structureID = &r.FeeStructureID
			b := planOut(r, 0)
			before = &b
		}
		st, err := loadStructure(ctx, q, p, *structureID)
		if err != nil {
			if id != nil && errors.Is(err, errStructureFound) {
				return errPlanFound
			}
			return err
		}
		y, err := openYear(ctx, q, p.TenantID, st.AcademicYearID, st.BranchID)
		if err != nil {
			return err
		}
		var name string
		var isDefault bool
		var raw []byte
		if before != nil {
			name, isDefault = before.Name, before.IsDefault
			r, _ := q.GetInstallmentPlan(ctx, sqlc.GetInstallmentPlanParams{TenantID: p.TenantID, ID: *id})
			raw = r.Installments
		} else if in.Name == nil || len(in.Installments) == 0 {
			return fieldErr("installments", "required", "Name and installments are required.")
		}
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.IsDefault != nil {
			isDefault = *in.IsDefault
		}
		if len(in.Installments) > 0 {
			items, err := parseInstallments(in.Installments, y)
			if err != nil {
				return err
			}
			raw, _ = json.Marshal(items)
		}
		pid := uuid.Must(uuid.NewV7())
		if id != nil {
			pid = *id
		}
		if isDefault {
			if err := q.ClearDefaultInstallmentPlan(ctx, sqlc.ClearDefaultInstallmentPlanParams{
				TenantID: p.TenantID, FeeStructureID: *structureID, KeepID: pid,
			}); err != nil {
				return err
			}
		}
		if id == nil {
			err = q.InsertInstallmentPlan(ctx, sqlc.InsertInstallmentPlanParams{
				ID: pid, TenantID: p.TenantID, FeeStructureID: *structureID, Name: name, Installments: raw,
				IsDefault: isDefault, CreatedBy: &p.UserID,
			})
		} else {
			err = q.UpdateInstallmentPlan(ctx, sqlc.UpdateInstallmentPlanParams{
				Name: name, Installments: raw, IsDefault: isDefault, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: pid,
			})
		}
		if _, dup := database.IsUniqueViolation(err); dup {
			return errPlanName
		}
		if err != nil {
			return err
		}
		r, err := q.GetInstallmentPlan(ctx, sqlc.GetInstallmentPlanParams{TenantID: p.TenantID, ID: pid})
		if err != nil {
			return err
		}
		out = planOut(r, st.AnnualTotalMinor)
		action := "fees.plan.update"
		if before == nil {
			action = "fees.plan.create"
		}
		return s.audit(ctx, tx, p, action, "installment_plan", pid, &st.BranchID, before, out, m)
	})
	return out, err
}

// DeletePlan removes an installment plan.
func (s *Service) DeletePlan(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := q.GetInstallmentPlan(ctx, sqlc.GetInstallmentPlanParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errPlanFound
		}
		if err != nil {
			return err
		}
		st, err := structureRow(ctx, q, p, r.FeeStructureID)
		if err != nil {
			return errPlanFound
		}
		if _, err := openYear(ctx, q, p.TenantID, st.AcademicYearID, st.BranchID); err != nil {
			return err
		}
		if err := q.DeleteInstallmentPlan(ctx, sqlc.DeleteInstallmentPlanParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.plan.delete", "installment_plan", id, &st.BranchID, planOut(r, 0), nil, m)
	})
}
