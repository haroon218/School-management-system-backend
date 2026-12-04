package academics

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M03.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
}

var (
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only manage your own branches.")
	errTenantWide  = apperr.ForbiddenCode("branch_scope", "Only school-wide admins can change this.")
	errYearClosed  = apperr.Rule("year_closed", "This academic year is closed and can't be changed.")
	errClassCode   = apperr.Conflict("class_code_taken", "This branch already has a class with this code.")
	errSectionName = apperr.Conflict("section_name_taken", "This class already has a section with this name in the year.")
	errSubjectCode = apperr.Conflict("subject_code_taken", "Another subject already uses this code.")
)

func notFound(err error, entity string) error {
	if database.IsNoRows(err) {
		return apperr.NotFound(entity)
	}
	return err
}

func scopeIDs(p *auth.Principal) []uuid.UUID {
	if len(p.BranchIDs) == 0 {
		return nil
	}
	return p.BranchIDs
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn database.TxFunc) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, fn)
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

// openYear loads a year the caller can access and that is not closed (for writes).
func openYear(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.AcademicsYearRow, error) {
	y, err := q.AcademicsYear(ctx, sqlc.AcademicsYearParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return y, notFound(err, "Academic year")
	}
	if !p.CanAccessBranch(y.BranchID) {
		return y, apperr.NotFound("Academic year")
	}
	if y.Status == "closed" {
		return y, errYearClosed
	}
	return y, nil
}

// ── Class levels (tenant-wide) ──────────────────────────────────────────

// ListLevels returns class levels.
func (s *Service) ListLevels(ctx context.Context, p *auth.Principal) ([]LevelResponse, error) {
	out := []LevelResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListClassLevels(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, LevelResponse(r))
		}
		return err
	})
	return out, err
}

var errLevelName = apperr.Conflict("level_name_taken", "A level with this name already exists.")

// CreateLevel adds a class level.
func (s *Service) CreateLevel(ctx context.Context, p *auth.Principal, in levelRequest, m audit.Meta) (LevelResponse, error) {
	if len(p.BranchIDs) > 0 {
		return LevelResponse{}, errTenantWide
	}
	out := LevelResponse{ID: uuid.Must(uuid.NewV7()), Name: strings.TrimSpace(in.Name), Sort: in.Sort}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		if err := sqlc.New(tx).InsertClassLevel(ctx, sqlc.InsertClassLevelParams{ID: out.ID, TenantID: p.TenantID, Name: out.Name, Sort: out.Sort}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errLevelName
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.level.create", "class_level", out.ID, nil, nil, out, m)
	})
	return out, err
}

// UpdateLevel renames/re-sorts a level.
func (s *Service) UpdateLevel(ctx context.Context, p *auth.Principal, id uuid.UUID, in levelRequest, m audit.Meta) (LevelResponse, error) {
	if len(p.BranchIDs) > 0 {
		return LevelResponse{}, errTenantWide
	}
	out := LevelResponse{ID: id, Name: strings.TrimSpace(in.Name), Sort: in.Sort}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		n, err := sqlc.New(tx).UpdateClassLevel(ctx, sqlc.UpdateClassLevelParams{Name: out.Name, Sort: out.Sort, TenantID: p.TenantID, ID: id})
		if err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errLevelName
			}
			return err
		}
		if n == 0 {
			return apperr.NotFound("Class level")
		}
		return s.audit(ctx, tx, p, "academics.level.update", "class_level", id, nil, nil, out, m)
	})
	return out, err
}

// DeleteLevel removes a level (classes keep existing, without a level).
func (s *Service) DeleteLevel(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantWide
	}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		n, err := sqlc.New(tx).DeleteClassLevel(ctx, sqlc.DeleteClassLevelParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.NotFound("Class level")
		}
		return s.audit(ctx, tx, p, "academics.level.delete", "class_level", id, nil, nil, nil, m)
	})
}

// ── Classes ─────────────────────────────────────────────────────────────

// ListClasses returns classes of visible branches, in promotion order.
func (s *Service) ListClasses(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]ClassResponse, error) {
	out := []ClassResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListClasses(ctx, sqlc.ListClassesParams{TenantID: p.TenantID, BranchID: branchID, BranchIds: scopeIDs(p)})
		for _, r := range rows {
			out = append(out, ClassResponse(r))
		}
		return err
	})
	return out, err
}

func loadClass(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (ClassResponse, error) {
	r, err := q.GetClass(ctx, sqlc.GetClassParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return ClassResponse{}, notFound(err, "Class")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return ClassResponse{}, apperr.NotFound("Class")
	}
	return ClassResponse(r), nil
}

// GetClass returns one class.
func (s *Service) GetClass(ctx context.Context, p *auth.Principal, id uuid.UUID) (ClassResponse, error) {
	var out ClassResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadClass(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

func parseOptUUID(field string, s *string) (*uuid.UUID, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil, apperr.Validation([]apperr.FieldError{{Field: field, Code: "uuid", Message: "Must be a UUID."}})
	}
	return &id, nil
}

// fkError maps a foreign-key violation on class_level_id / room_id to a 422.
func fkError(err error, field string) error {
	if database.IsForeignKeyViolation(err) {
		return apperr.Validation([]apperr.FieldError{{Field: field, Code: "exists", Message: "Not found."}})
	}
	return err
}

// CreateClass adds a class to a branch.
func (s *Service) CreateClass(ctx context.Context, p *auth.Principal, in classRequest, m audit.Meta) (ClassResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return ClassResponse{}, errBranchScope
	}
	levelID, err := parseOptUUID("class_level_id", in.ClassLevelID)
	if err != nil {
		return ClassResponse{}, err
	}
	var out ClassResponse
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if ok, err := q.AcademicsBranchExists(ctx, sqlc.AcademicsBranchExistsParams{TenantID: p.TenantID, ID: branchID}); err != nil {
			return err
		} else if !ok {
			return apperr.NotFound("Branch")
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertClass(ctx, sqlc.InsertClassParams{
			ID: id, TenantID: p.TenantID, BranchID: branchID, ClassLevelID: levelID, Name: strings.TrimSpace(in.Name),
			Code: normCode(in.Code), Sort: in.Sort, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errClassCode
			}
			return fkError(err, "class_level_id")
		}
		var err error
		if out, err = loadClass(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.class.create", "class", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateClass patches a class.
func (s *Service) UpdateClass(ctx context.Context, p *auth.Principal, id uuid.UUID, in classUpdateRequest, m audit.Meta) (ClassResponse, error) {
	var out ClassResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadClass(ctx, q, p, id)
		if err != nil {
			return err
		}
		next := before
		if in.ClassLevelID != nil {
			if next.ClassLevelID, err = parseOptUUID("class_level_id", in.ClassLevelID); err != nil {
				return err
			}
		}
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			next.Code = normCode(*in.Code)
		}
		if in.Sort != nil {
			next.Sort = *in.Sort
		}
		if err := q.UpdateClass(ctx, sqlc.UpdateClassParams{
			ClassLevelID: next.ClassLevelID, Name: next.Name, Code: next.Code, Sort: next.Sort, UpdatedBy: &p.UserID,
			TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errClassCode
			}
			return fkError(err, "class_level_id")
		}
		if out, err = loadClass(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.class.update", "class", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteClass removes a class that has no sections in any year.
func (s *Service) DeleteClass(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		c, err := loadClass(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.CountClassSections(ctx, sqlc.CountClassSectionsParams{TenantID: p.TenantID, ClassID: id})
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("class_in_use", "This class has sections. Delete them first.")
		}
		if err := q.SoftDeleteClass(ctx, sqlc.SoftDeleteClassParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.class.delete", "class", id, &c.BranchID, c, nil, m)
	})
}
