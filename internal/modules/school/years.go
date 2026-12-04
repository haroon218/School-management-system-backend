package school

import (
	"context"
	"fmt"
	"slices"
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

var (
	errYearClosed  = apperr.Rule("year_closed", "This academic year is closed and can't be changed.")
	errYearOverlap = apperr.Rule("year_overlap", "The dates overlap another academic year of this branch.")
	errYearName    = apperr.Conflict("year_name_taken", "This branch already has an academic year with this name.")
	errDates       = apperr.Validation([]apperr.FieldError{{Field: "end_date", Code: "after", Message: "End date must be after the start date."}})
)

// maxYearDays bounds a year's length (allows 18-month transition years).
const maxYearDays = 550

// ListYears returns academic years (optionally of one branch) with their terms.
func (s *Service) ListYears(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]YearResponse, error) {
	if branchID != nil && !p.CanAccessBranch(*branchID) {
		return []YearResponse{}, nil
	}
	out := []YearResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		rows, err := q.ListAcademicYears(ctx, sqlc.ListAcademicYearsParams{TenantID: p.TenantID, BranchID: branchID})
		if err != nil {
			return err
		}
		for _, r := range rows {
			if !p.CanAccessBranch(r.BranchID) {
				continue
			}
			y := toYear(sqlc.GetAcademicYearRow(r))
			if y.Terms, err = loadTerms(ctx, q, p.TenantID, r.ID); err != nil {
				return err
			}
			out = append(out, y)
		}
		return nil
	})
	return out, err
}

// GetYear returns one year with its terms.
func (s *Service) GetYear(ctx context.Context, p *auth.Principal, id uuid.UUID) (YearResponse, error) {
	var out YearResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadYear(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func loadYear(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (YearResponse, error) {
	r, err := q.GetAcademicYear(ctx, sqlc.GetAcademicYearParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return YearResponse{}, notFound(err, "Academic year")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return YearResponse{}, apperr.NotFound("Academic year")
	}
	y := toYear(r)
	y.Terms, err = loadTerms(ctx, q, p.TenantID, id)
	return y, err
}

func loadTerms(ctx context.Context, q *sqlc.Queries, tenantID, yearID uuid.UUID) ([]TermResponse, error) {
	rows, err := q.ListTerms(ctx, sqlc.ListTermsParams{TenantID: tenantID, AcademicYearID: yearID})
	out := make([]TermResponse, 0, len(rows))
	for _, t := range rows {
		out = append(out, TermResponse{ID: t.ID, Name: t.Name, Sequence: t.Sequence, StartDate: fromPG(t.StartDate), EndDate: fromPG(t.EndDate)})
	}
	return out, err
}

func checkRange(start, end time.Time) error {
	if !end.After(start) {
		return errDates
	}
	if end.Sub(start) > maxYearDays*24*time.Hour {
		return apperr.Validation([]apperr.FieldError{{Field: "end_date", Code: "max_length",
			Message: fmt.Sprintf("An academic year can be at most %d days long.", maxYearDays)}})
	}
	return nil
}

func dateField(field, v string) (time.Time, error) {
	t, err := parseDate(v)
	if err != nil {
		return t, apperr.Validation([]apperr.FieldError{{Field: field, Code: "date", Message: "Use YYYY-MM-DD."}})
	}
	return t, nil
}

// CreateYear adds a planned year to a branch.
func (s *Service) CreateYear(ctx context.Context, p *auth.Principal, in yearRequest, m audit.Meta) (YearResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	start, err := dateField("start_date", in.StartDate)
	if err != nil {
		return YearResponse{}, err
	}
	end, err := dateField("end_date", in.EndDate)
	if err != nil {
		return YearResponse{}, err
	}
	if err := checkRange(start, end); err != nil {
		return YearResponse{}, err
	}
	var out YearResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadBranch(ctx, q, p, branchID); err != nil {
			return err
		}
		n, err := q.CountOverlappingYears(ctx, sqlc.CountOverlappingYearsParams{
			TenantID: p.TenantID, BranchID: branchID, StartDate: pgDate(start), EndDate: pgDate(end),
		})
		if err != nil {
			return err
		}
		if n > 0 {
			return errYearOverlap
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertAcademicYear(ctx, sqlc.InsertAcademicYearParams{
			ID: id, TenantID: p.TenantID, BranchID: branchID, Name: strings.TrimSpace(in.Name),
			StartDate: pgDate(start), EndDate: pgDate(end), Status: "planned", CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errYearName
			}
			return err
		}
		if out, err = loadYear(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.create", EntityType: "academic_year",
			EntityID: &id, BranchID: &branchID, After: out,
		}, m)
	})
	return out, err
}

// UpdateYear renames or re-dates a year that isn't closed. Existing terms must still fit.
func (s *Service) UpdateYear(ctx context.Context, p *auth.Principal, id uuid.UUID, in yearUpdateRequest, m audit.Meta) (YearResponse, error) {
	var out YearResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == "closed" {
			return errYearClosed
		}
		name, start, end := before.Name, before.StartDate.Time, before.EndDate.Time
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.StartDate != nil {
			if start, err = dateField("start_date", *in.StartDate); err != nil {
				return err
			}
		}
		if in.EndDate != nil {
			if end, err = dateField("end_date", *in.EndDate); err != nil {
				return err
			}
		}
		if err := checkRange(start, end); err != nil {
			return err
		}
		for _, t := range before.Terms {
			if t.StartDate.Before(start) || t.EndDate.After(end) {
				return apperr.Rule("terms_outside_year", "Some terms fall outside the new dates. Update the terms first.")
			}
		}
		n, err := q.CountOverlappingYears(ctx, sqlc.CountOverlappingYearsParams{
			TenantID: p.TenantID, BranchID: before.BranchID, StartDate: pgDate(start), EndDate: pgDate(end), ExcludeID: &id,
		})
		if err != nil {
			return err
		}
		if n > 0 {
			return errYearOverlap
		}
		if err := q.UpdateAcademicYear(ctx, sqlc.UpdateAcademicYearParams{
			Name: name, StartDate: pgDate(start), EndDate: pgDate(end), UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errYearName
			}
			return err
		}
		if out, err = loadYear(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.update", EntityType: "academic_year",
			EntityID: &id, BranchID: &before.BranchID, Before: before, After: out,
		}, m)
	})
	return out, err
}

// ActivateYear makes a planned year the branch's active year. If another year is active the caller must
// pass closeCurrent (year-end rollover), which closes it in the same transaction.
func (s *Service) ActivateYear(ctx context.Context, p *auth.Principal, id uuid.UUID, closeCurrent bool, m audit.Meta) (YearResponse, error) {
	var out YearResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		y, err := loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		switch y.Status {
		case "active":
			out = y
			return nil
		case "closed":
			return errYearClosed
		}
		cur, err := q.GetActiveAcademicYear(ctx, sqlc.GetActiveAcademicYearParams{TenantID: p.TenantID, BranchID: y.BranchID})
		switch {
		case err == nil:
			if !closeCurrent {
				return apperr.Conflict("active_year_exists",
					"“"+cur.Name+"” is the active year. Close it as part of activating this one (close_current).")
			}
			if err := q.SetAcademicYearStatus(ctx, sqlc.SetAcademicYearStatusParams{
				Status: "closed", UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: cur.ID,
			}); err != nil {
				return err
			}
			if err := audit.Write(ctx, tx, audit.Entry{
				TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.close", EntityType: "academic_year",
				EntityID: &cur.ID, BranchID: &y.BranchID, Before: map[string]any{"status": "active"}, After: map[string]any{"status": "closed"},
			}, m); err != nil {
				return err
			}
		case !database.IsNoRows(err):
			return err
		}
		if err := q.SetAcademicYearStatus(ctx, sqlc.SetAcademicYearStatusParams{
			Status: "active", UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		y.Status = "active"
		out = y
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.activate", EntityType: "academic_year",
			EntityID: &id, BranchID: &y.BranchID, Before: map[string]any{"status": "planned"}, After: map[string]any{"status": "active"},
		}, m)
	})
	return out, err
}

// CloseYear closes a year. Closed years are read-only for attendance, marks and invoices; it is final.
func (s *Service) CloseYear(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (YearResponse, error) {
	var out YearResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		y, err := loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			out = y
			return nil
		}
		if err := q.SetAcademicYearStatus(ctx, sqlc.SetAcademicYearStatusParams{
			Status: "closed", UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			return err
		}
		before := y.Status
		y.Status = "closed"
		out = y
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.close", EntityType: "academic_year",
			EntityID: &id, BranchID: &y.BranchID, Before: map[string]any{"status": before}, After: map[string]any{"status": "closed"},
		}, m)
	})
	return out, err
}

// SetTerms replaces a year's terms. Terms are ordered by start date, must lie inside the year and not overlap.
func (s *Service) SetTerms(ctx context.Context, p *auth.Principal, id uuid.UUID, in []termRequest, m audit.Meta) (YearResponse, error) {
	type term struct {
		name       string
		start, end time.Time
	}
	terms := make([]term, 0, len(in))
	for i, t := range in {
		start, err := dateField(fmt.Sprintf("terms[%d].start_date", i), t.StartDate)
		if err != nil {
			return YearResponse{}, err
		}
		end, err := dateField(fmt.Sprintf("terms[%d].end_date", i), t.EndDate)
		if err != nil {
			return YearResponse{}, err
		}
		if !end.After(start) {
			return YearResponse{}, apperr.Validation([]apperr.FieldError{{Field: fmt.Sprintf("terms[%d].end_date", i), Code: "after",
				Message: "End date must be after the start date."}})
		}
		terms = append(terms, term{strings.TrimSpace(t.Name), start, end})
	}
	slices.SortFunc(terms, func(a, b term) int { return a.start.Compare(b.start) })
	for i := 1; i < len(terms); i++ {
		if !terms[i].start.After(terms[i-1].end) {
			return YearResponse{}, apperr.Rule("terms_overlap", "Terms must not overlap.")
		}
	}
	var out YearResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status == "closed" {
			return errYearClosed
		}
		for _, t := range terms {
			if t.start.Before(before.StartDate.Time) || t.end.After(before.EndDate.Time) {
				return apperr.Rule("term_outside_year", "Every term must fall within the academic year.")
			}
		}
		if err := q.DeleteTerms(ctx, sqlc.DeleteTermsParams{TenantID: p.TenantID, AcademicYearID: id}); err != nil {
			return err
		}
		for i, t := range terms {
			if err := q.InsertTerm(ctx, sqlc.InsertTermParams{
				ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, AcademicYearID: id, Name: t.name,
				Sequence: int16(i + 1), StartDate: pgDate(t.start), EndDate: pgDate(t.end), //nolint:gosec // ≤12 terms
			}); err != nil {
				return err
			}
		}
		if out, err = loadYear(ctx, q, p, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			TenantID: p.TenantID, ActorID: &p.UserID, Action: "school.academic_year.terms", EntityType: "academic_year",
			EntityID: &id, BranchID: &before.BranchID, Before: before.Terms, After: out.Terms,
		}, m)
	})
	return out, err
}

func toYear(r sqlc.GetAcademicYearRow) YearResponse {
	return YearResponse{
		ID: r.ID, BranchID: r.BranchID, Name: r.Name, StartDate: fromPG(r.StartDate), EndDate: fromPG(r.EndDate),
		Status: r.Status, Terms: []TermResponse{}, CreatedAt: r.CreatedAt,
	}
}
