package fees

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// StructureFilter narrows the structure list.
type StructureFilter struct {
	BranchID, AcademicYearID, ClassID *uuid.UUID
}

// ListStructures returns structures (with line counts) visible to the caller.
func (s *Service) ListStructures(ctx context.Context, p *auth.Principal, f StructureFilter) ([]StructureSummary, error) {
	arg := sqlc.ListFeeStructuresParams{TenantID: p.TenantID, BranchID: f.BranchID, AcademicYearID: f.AcademicYearID, ClassID: f.ClassID}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	out := []StructureSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.ListFeeStructures(ctx, arg)
		for _, r := range rows {
			out = append(out, StructureSummary(r))
		}
		return err
	})
	return out, err
}

// GetStructure returns a structure with lines, the annual total and installment plans.
func (s *Service) GetStructure(ctx context.Context, p *auth.Principal, id uuid.UUID) (Structure, error) {
	var out Structure
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = loadStructure(ctx, q, p, id)
		return err
	})
	return out, err
}

func structureRow(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.GetFeeStructureRow, error) {
	r, err := q.GetFeeStructure(ctx, sqlc.GetFeeStructureParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return r, errStructureFound
	}
	return r, err
}

func loadStructure(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Structure, error) {
	r, err := structureRow(ctx, q, p, id)
	if err != nil {
		return Structure{}, err
	}
	out := Structure{Lines: []Line{}, Plans: []Plan{}}
	out.ID, out.BranchID, out.AcademicYearID, out.ClassID, out.ClassName = r.ID, r.BranchID, r.AcademicYearID, r.ClassID, r.ClassName
	out.StudentCategory, out.Name, out.IsActive, out.CreatedAt, out.UpdatedAt = r.StudentCategory, r.Name, r.IsActive, r.CreatedAt, r.UpdatedAt
	terms, err := q.FeesTermCount(ctx, sqlc.FeesTermCountParams{TenantID: p.TenantID, AcademicYearID: r.AcademicYearID})
	if err != nil {
		return out, err
	}
	lines, err := q.ListFeeStructureLines(ctx, sqlc.ListFeeStructureLinesParams{TenantID: p.TenantID, FeeStructureID: id})
	if err != nil {
		return out, err
	}
	for _, l := range lines {
		ln := Line{
			ID: l.ID, FeeHeadID: l.FeeHeadID, FeeHeadName: l.FeeHeadName, FeeHeadCode: l.FeeHeadCode, AmountMinor: l.AmountMinor,
			Frequency: l.Frequency, ApplicableMonths: l.ApplicableMonths, DueDay: l.DueDay,
		}
		ln.AnnualMinor = l.AmountMinor * int64(timesPerYear(l.Frequency, l.ApplicableMonths, terms))
		out.AnnualTotalMinor += ln.AnnualMinor
		out.Lines = append(out.Lines, ln)
		out.LineCount++
	}
	plans, err := q.ListInstallmentPlans(ctx, sqlc.ListInstallmentPlansParams{TenantID: p.TenantID, FeeStructureID: id})
	if err != nil {
		return out, err
	}
	for _, pl := range plans {
		out.Plans = append(out.Plans, planOut(sqlc.GetInstallmentPlanRow(pl), out.AnnualTotalMinor))
	}
	return out, nil
}

// timesPerYear is how often a line is charged in a year (terms: the year's term count, at least 1).
func timesPerYear(freq string, months []int16, terms int32) int {
	switch freq {
	case "monthly":
		if len(months) > 0 {
			return len(months)
		}
		return 12
	case "term":
		return max(int(terms), 1)
	}
	return frequencies[freq]
}

// openYear checks the year exists in the branch and isn't closed.
func openYear(ctx context.Context, q *sqlc.Queries, tenantID, yearID, branchID uuid.UUID) (sqlc.FeesYearRow, error) {
	y, err := q.FeesYear(ctx, sqlc.FeesYearParams{TenantID: tenantID, ID: yearID})
	if database.IsNoRows(err) || (err == nil && y.BranchID != branchID) {
		return y, fieldErr("academic_year_id", "exists", "Academic year not found in this branch.")
	}
	if err == nil && y.Status == "closed" {
		return y, errYearClosed
	}
	return y, err
}

func category(s *string) *string {
	t := trimPtr(s)
	if t != nil {
		c := strings.ToLower(strings.ReplaceAll(*t, " ", "_"))
		t = &c
	}
	return t
}

// CreateStructure adds a fee structure (optionally with lines) for a class in a year.
func (s *Service) CreateStructure(ctx context.Context, p *auth.Principal, in structureRequest, m audit.Meta) (Structure, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	classID, _ := uuid.Parse(in.ClassID)
	if !p.CanAccessBranch(branchID) {
		return Structure{}, errBranchScope
	}
	var out Structure
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if _, err := openYear(ctx, q, p.TenantID, yearID, branchID); err != nil {
			return err
		}
		cb, err := q.FeesClassBranch(ctx, sqlc.FeesClassBranchParams{TenantID: p.TenantID, ID: classID})
		if database.IsNoRows(err) || (err == nil && cb != branchID) {
			return fieldErr("class_id", "exists", "Class not found in this branch.")
		}
		if err != nil {
			return err
		}
		active := in.IsActive == nil || *in.IsActive
		id := uuid.Must(uuid.NewV7())
		err = q.InsertFeeStructure(ctx, sqlc.InsertFeeStructureParams{
			ID: id, TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID, ClassID: classID,
			StudentCategory: category(in.StudentCategory), Name: strings.TrimSpace(in.Name), IsActive: active, CreatedBy: &p.UserID,
		})
		if _, dup := database.IsUniqueViolation(err); dup {
			return errStructureDup
		}
		if err != nil {
			return err
		}
		if err := saveLines(ctx, q, p, id, in.Lines); err != nil {
			return err
		}
		if out, err = loadStructure(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.structure.create", "fee_structure", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateStructure renames, re-categorises or (de)activates a structure.
func (s *Service) UpdateStructure(ctx context.Context, p *auth.Principal, id uuid.UUID, in structurePatch, m audit.Meta) (Structure, error) {
	var out Structure
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadStructure(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p.TenantID, before.AcademicYearID, before.BranchID); err != nil {
			return err
		}
		name, cat, active := before.Name, before.StudentCategory, before.IsActive
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.StudentCategory != nil {
			cat = category(in.StudentCategory)
		}
		if in.IsActive != nil {
			active = *in.IsActive
		}
		err = q.UpdateFeeStructure(ctx, sqlc.UpdateFeeStructureParams{
			Name: name, StudentCategory: cat, IsActive: active, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		})
		if _, dup := database.IsUniqueViolation(err); dup {
			return errStructureDup
		}
		if err != nil {
			return err
		}
		if out, err = loadStructure(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.structure.update", "fee_structure", id, &out.BranchID, before.StructureSummary, out.StructureSummary, m)
	})
	return out, err
}

// ReplaceLines sets the structure's lines. Lines are matched by fee head, so their IDs stay stable.
func (s *Service) ReplaceLines(ctx context.Context, p *auth.Principal, id uuid.UUID, in linesRequest, m audit.Meta) (Structure, error) {
	var out Structure
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadStructure(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p.TenantID, before.AcademicYearID, before.BranchID); err != nil {
			return err
		}
		if err := saveLines(ctx, q, p, id, in.Lines); err != nil {
			return err
		}
		if out, err = loadStructure(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.structure.lines", "fee_structure", id, &out.BranchID, before.Lines, out.Lines, m)
	})
	return out, err
}

func saveLines(ctx context.Context, q *sqlc.Queries, p *auth.Principal, structureID uuid.UUID, in []lineRequest) error {
	ids := make([]uuid.UUID, 0, len(in))
	for _, l := range in {
		hid, _ := uuid.Parse(l.FeeHeadID)
		if slices.Contains(ids, hid) {
			return fieldErr("lines", "duplicate", "A fee head appears twice.")
		}
		ids = append(ids, hid)
	}
	heads := map[uuid.UUID]string{}
	if len(ids) > 0 {
		rows, err := q.ListFeeHeads(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, h := range rows {
			heads[h.ID] = h.Frequency
		}
	}
	for i, l := range in {
		freq, ok := heads[ids[i]]
		if !ok {
			return fieldErr("lines", "fee_head", "Fee head not found.")
		}
		if l.Frequency != nil {
			freq = *l.Frequency
		}
		months := l.ApplicableMonths
		if len(months) > 0 {
			if freq != "monthly" {
				return fieldErr("lines", "months", "applicable_months only applies to monthly fees.")
			}
			months = slices.Clone(months)
			slices.Sort(months)
			months = slices.Compact(months)
		} else {
			months = nil
		}
		if err := q.UpsertFeeStructureLine(ctx, sqlc.UpsertFeeStructureLineParams{
			ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, FeeStructureID: structureID, FeeHeadID: ids[i],
			AmountMinor: l.AmountMinor, Frequency: freq, ApplicableMonths: months, DueDay: l.DueDay,
			Sort: int32(i), //nolint:gosec // ≤ 50
		}); err != nil {
			return err
		}
	}
	return q.DeleteFeeStructureLinesExcept(ctx, sqlc.DeleteFeeStructureLinesExceptParams{
		TenantID: p.TenantID, FeeStructureID: structureID, KeepHeadIds: ids,
	})
}

// DeleteStructure removes a structure (lines and plans go with it). Blocked once invoices reference it (1.13).
func (s *Service) DeleteStructure(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := loadStructure(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p.TenantID, before.AcademicYearID, before.BranchID); err != nil {
			return err
		}
		if err := q.DeleteFeeStructure(ctx, sqlc.DeleteFeeStructureParams{TenantID: p.TenantID, ID: id}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return apperr.Conflict("fee_structure_in_use", "Invoices use this structure; deactivate it instead.")
			}
			return err
		}
		return s.audit(ctx, tx, p, "fees.structure.delete", "fee_structure", id, &before.BranchID, before, nil, m)
	})
}
