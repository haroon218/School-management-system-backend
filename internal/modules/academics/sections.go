package academics

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// SectionFilter narrows ListSections.
type SectionFilter struct {
	AcademicYearID, ClassID, BranchID *uuid.UUID
}

// ListSections returns sections of visible branches.
func (s *Service) ListSections(ctx context.Context, p *auth.Principal, f SectionFilter) ([]SectionResponse, error) {
	out := []SectionResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListSections(ctx, sqlc.ListSectionsParams{
			TenantID: p.TenantID, AcademicYearID: f.AcademicYearID, ClassID: f.ClassID, BranchID: f.BranchID, BranchIds: scopeIDs(p),
		})
		for _, r := range rows {
			out = append(out, SectionResponse(r))
		}
		return err
	})
	return out, err
}

func loadSection(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (SectionResponse, error) {
	r, err := q.GetSection(ctx, sqlc.GetSectionParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return SectionResponse{}, notFound(err, "Section")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return SectionResponse{}, apperr.NotFound("Section")
	}
	return SectionResponse(r), nil
}

// GetSection returns one section.
func (s *Service) GetSection(ctx context.Context, p *auth.Principal, id uuid.UUID) (SectionResponse, error) {
	var out SectionResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadSection(ctx, sqlc.New(tx), p, id)
		return err
	})
	return out, err
}

// roomInBranch checks a room exists in the given branch.
func roomInBranch(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, roomID *uuid.UUID, branchID uuid.UUID) error {
	if roomID == nil {
		return nil
	}
	b, err := q.AcademicsRoomBranch(ctx, sqlc.AcademicsRoomBranchParams{TenantID: tenantID, ID: *roomID})
	if err != nil {
		return notFound(err, "Room")
	}
	if b != branchID {
		return apperr.Rule("room_branch_mismatch", "The room belongs to another branch.")
	}
	return nil
}

// CreateSection adds a section to a class for an (open) academic year of the same branch.
func (s *Service) CreateSection(ctx context.Context, p *auth.Principal, in sectionRequest, m audit.Meta) (SectionResponse, error) {
	classID, _ := uuid.Parse(in.ClassID)
	yearID, _ := uuid.Parse(in.AcademicYearID)
	roomID, err := parseOptUUID("room_id", in.RoomID)
	if err != nil {
		return SectionResponse{}, err
	}
	var out SectionResponse
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		c, err := loadClass(ctx, q, p, classID)
		if err != nil {
			return err
		}
		y, err := openYear(ctx, q, p, yearID)
		if err != nil {
			return err
		}
		if y.BranchID != c.BranchID {
			return apperr.Rule("year_branch_mismatch", "The academic year belongs to another branch.")
		}
		if err := roomInBranch(ctx, q, p.TenantID, roomID, c.BranchID); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertSection(ctx, sqlc.InsertSectionParams{
			ID: id, TenantID: p.TenantID, ClassID: classID, AcademicYearID: yearID, Name: strings.ToUpper(strings.TrimSpace(in.Name)),
			Capacity: in.Capacity, RoomID: roomID, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errSectionName
			}
			return err
		}
		if out, err = loadSection(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.section.create", "section", id, &c.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateSection patches a section of an open year.
func (s *Service) UpdateSection(ctx context.Context, p *auth.Principal, id uuid.UUID, in sectionUpdateRequest, m audit.Meta) (SectionResponse, error) {
	var out SectionResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadSection(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p, before.AcademicYearID); err != nil {
			return err
		}
		next := before
		if in.Name != nil {
			next.Name = strings.ToUpper(strings.TrimSpace(*in.Name))
		}
		if in.Capacity != nil {
			next.Capacity = in.Capacity
		}
		if in.RoomID != nil {
			if next.RoomID, err = parseOptUUID("room_id", in.RoomID); err != nil {
				return err
			}
			if err := roomInBranch(ctx, q, p.TenantID, next.RoomID, before.BranchID); err != nil {
				return err
			}
		}
		if err := q.UpdateSection(ctx, sqlc.UpdateSectionParams{
			Name: next.Name, Capacity: next.Capacity, RoomID: next.RoomID, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errSectionName
			}
			return err
		}
		if out, err = loadSection(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "academics.section.update", "section", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteSection removes a section. Once students are enrolled the FK blocks it (409 section_in_use).
func (s *Service) DeleteSection(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		sec, err := loadSection(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := openYear(ctx, q, p, sec.AcademicYearID); err != nil {
			return err
		}
		if err := q.DeleteSection(ctx, sqlc.DeleteSectionParams{TenantID: p.TenantID, ID: id}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return apperr.Conflict("section_in_use", "This section has students or records and can't be deleted.")
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.section.delete", "section", id, &sec.BranchID, sec, nil, m)
	})
}

// ── Houses ──────────────────────────────────────────────────────────────

// ListHouses returns houses of visible branches.
func (s *Service) ListHouses(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]HouseResponse, error) {
	out := []HouseResponse{}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListHouses(ctx, sqlc.ListHousesParams{TenantID: p.TenantID, BranchID: branchID, BranchIds: scopeIDs(p)})
		for _, r := range rows {
			out = append(out, HouseResponse(r))
		}
		return err
	})
	return out, err
}

var errHouseName = apperr.Conflict("house_name_taken", "This branch already has a house with this name.")

// CreateHouse adds a house.
func (s *Service) CreateHouse(ctx context.Context, p *auth.Principal, in houseRequest, m audit.Meta) (HouseResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return HouseResponse{}, errBranchScope
	}
	out := HouseResponse{ID: uuid.Must(uuid.NewV7()), BranchID: branchID, Name: strings.TrimSpace(in.Name), Color: in.Color}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if ok, err := q.AcademicsBranchExists(ctx, sqlc.AcademicsBranchExistsParams{TenantID: p.TenantID, ID: branchID}); err != nil {
			return err
		} else if !ok {
			return apperr.NotFound("Branch")
		}
		if err := q.InsertHouse(ctx, sqlc.InsertHouseParams{ID: out.ID, TenantID: p.TenantID, BranchID: branchID, Name: out.Name, Color: out.Color}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errHouseName
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.house.create", "house", out.ID, &branchID, nil, out, m)
	})
	return out, err
}

func loadHouse(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (HouseResponse, error) {
	r, err := q.GetHouse(ctx, sqlc.GetHouseParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return HouseResponse{}, notFound(err, "House")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return HouseResponse{}, apperr.NotFound("House")
	}
	return HouseResponse(r), nil
}

// UpdateHouse renames/recolours a house.
func (s *Service) UpdateHouse(ctx context.Context, p *auth.Principal, id uuid.UUID, in houseUpdateRequest, m audit.Meta) (HouseResponse, error) {
	var out HouseResponse
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadHouse(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = before
		if in.Name != nil {
			out.Name = strings.TrimSpace(*in.Name)
		}
		if in.Color != nil {
			out.Color = *in.Color
		}
		if err := q.UpdateHouse(ctx, sqlc.UpdateHouseParams{Name: out.Name, Color: out.Color, TenantID: p.TenantID, ID: id}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errHouseName
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.house.update", "house", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteHouse removes a house.
func (s *Service) DeleteHouse(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		h, err := loadHouse(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.DeleteHouse(ctx, sqlc.DeleteHouseParams{TenantID: p.TenantID, ID: id}); err != nil {
			if database.IsForeignKeyViolation(err) {
				return apperr.Conflict("house_in_use", "Students are assigned to this house.")
			}
			return err
		}
		return s.audit(ctx, tx, p, "academics.house.delete", "house", id, &h.BranchID, h, nil, m)
	})
}
