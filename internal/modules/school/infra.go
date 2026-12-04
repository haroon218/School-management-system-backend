package school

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

// ── Buildings ───────────────────────────────────────────────────────────

// ListBuildings returns buildings of visible branches (optionally one branch).
func (s *Service) ListBuildings(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]BuildingResponse, error) {
	out := []BuildingResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListBuildings(ctx, sqlc.ListBuildingsParams{TenantID: p.TenantID, BranchID: branchID, BranchIds: scopeIDs(p)})
		for _, r := range rows {
			out = append(out, BuildingResponse(r))
		}
		return err
	})
	return out, err
}

func loadBuilding(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (BuildingResponse, error) {
	r, err := q.GetBuilding(ctx, sqlc.GetBuildingParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return BuildingResponse{}, notFound(err, "Building")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return BuildingResponse{}, apperr.NotFound("Building")
	}
	return BuildingResponse(r), nil
}

var errBuildingName = apperr.Conflict("building_name_taken", "This branch already has a building with this name.")

// CreateBuilding adds a building to a branch.
func (s *Service) CreateBuilding(ctx context.Context, p *auth.Principal, in buildingRequest, m audit.Meta) (BuildingResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	var out BuildingResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadBranch(ctx, q, p, branchID); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertBuilding(ctx, sqlc.InsertBuildingParams{
			ID: id, TenantID: p.TenantID, BranchID: branchID, Name: strings.TrimSpace(in.Name), Floors: in.Floors, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errBuildingName
			}
			return err
		}
		var err error
		if out, err = loadBuilding(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.building.create", "building", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateBuilding renames a building or changes its floors.
func (s *Service) UpdateBuilding(ctx context.Context, p *auth.Principal, id uuid.UUID, in buildingUpdateRequest, m audit.Meta) (BuildingResponse, error) {
	var out BuildingResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadBuilding(ctx, q, p, id)
		if err != nil {
			return err
		}
		next := before
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.Floors != nil {
			next.Floors = in.Floors
		}
		if err := q.UpdateBuilding(ctx, sqlc.UpdateBuildingParams{
			Name: next.Name, Floors: next.Floors, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errBuildingName
			}
			return err
		}
		out = next
		return s.audit(ctx, tx, p, "school.building.update", "building", id, &before.BranchID, before, next, m)
	})
	return out, err
}

// DeleteBuilding removes an empty building.
func (s *Service) DeleteBuilding(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		b, err := loadBuilding(ctx, q, p, id)
		if err != nil {
			return err
		}
		if b.RoomCount > 0 {
			return apperr.Conflict("building_has_rooms", "Move or delete the rooms in this building first.")
		}
		if err := q.SoftDeleteBuilding(ctx, sqlc.SoftDeleteBuildingParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.building.delete", "building", id, &b.BranchID, b, nil, m)
	})
}

// ── Rooms ───────────────────────────────────────────────────────────────

// RoomFilter narrows ListRooms.
type RoomFilter struct {
	BranchID, BuildingID *uuid.UUID
	Type                 *string
}

// ListRooms returns rooms of visible branches.
func (s *Service) ListRooms(ctx context.Context, p *auth.Principal, f RoomFilter) ([]RoomResponse, error) {
	out := []RoomResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListRooms(ctx, sqlc.ListRoomsParams{
			TenantID: p.TenantID, BranchID: f.BranchID, BranchIds: scopeIDs(p), BuildingID: f.BuildingID, Type: f.Type,
		})
		for _, r := range rows {
			out = append(out, RoomResponse(r))
		}
		return err
	})
	return out, err
}

func loadRoom(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (RoomResponse, error) {
	r, err := q.GetRoom(ctx, sqlc.GetRoomParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return RoomResponse{}, notFound(err, "Room")
	}
	if !p.CanAccessBranch(r.BranchID) {
		return RoomResponse{}, apperr.NotFound("Room")
	}
	return RoomResponse(r), nil
}

var errRoomCode = apperr.Conflict("room_code_taken", "This branch already has a room with this code.")

// buildingInBranch checks the building exists and belongs to the room's branch.
func buildingInBranch(ctx context.Context, q *sqlc.Queries, p *auth.Principal, buildingID *uuid.UUID, branchID uuid.UUID) error {
	if buildingID == nil {
		return nil
	}
	b, err := loadBuilding(ctx, q, p, *buildingID)
	if err != nil {
		return err
	}
	if b.BranchID != branchID {
		return apperr.Rule("building_branch_mismatch", "The building belongs to another branch.")
	}
	return nil
}

// CreateRoom adds a room.
func (s *Service) CreateRoom(ctx context.Context, p *auth.Principal, in roomRequest, m audit.Meta) (RoomResponse, error) {
	branchID, _ := uuid.Parse(in.BranchID)
	var buildingID *uuid.UUID
	if in.BuildingID != nil {
		id, _ := uuid.Parse(*in.BuildingID)
		buildingID = &id
	}
	typ := in.Type
	if typ == "" {
		typ = "classroom"
	}
	var out RoomResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := loadBranch(ctx, q, p, branchID); err != nil {
			return err
		}
		if err := buildingInBranch(ctx, q, p, buildingID, branchID); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertRoom(ctx, sqlc.InsertRoomParams{
			ID: id, TenantID: p.TenantID, BranchID: branchID, BuildingID: buildingID, Name: strings.TrimSpace(in.Name),
			Code: normCode(in.Code), Type: typ, Capacity: in.Capacity, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errRoomCode
			}
			return err
		}
		var err error
		if out, err = loadRoom(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.room.create", "room", id, &branchID, nil, out, m)
	})
	return out, err
}

// UpdateRoom patches a room.
func (s *Service) UpdateRoom(ctx context.Context, p *auth.Principal, id uuid.UUID, in roomUpdateRequest, m audit.Meta) (RoomResponse, error) {
	var out RoomResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadRoom(ctx, q, p, id)
		if err != nil {
			return err
		}
		next := before
		if in.BuildingID != nil {
			if *in.BuildingID == "" {
				next.BuildingID = nil
			} else {
				bid, err := uuid.Parse(*in.BuildingID)
				if err != nil {
					return apperr.Validation([]apperr.FieldError{{Field: "building_id", Code: "uuid", Message: "Must be a UUID."}})
				}
				next.BuildingID = &bid
			}
			if err := buildingInBranch(ctx, q, p, next.BuildingID, before.BranchID); err != nil {
				return err
			}
		}
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			next.Code = normCode(*in.Code)
		}
		if in.Type != nil {
			next.Type = *in.Type
		}
		if in.Capacity != nil {
			next.Capacity = in.Capacity
		}
		if err := q.UpdateRoom(ctx, sqlc.UpdateRoomParams{
			BuildingID: next.BuildingID, Name: next.Name, Code: next.Code, Type: next.Type, Capacity: next.Capacity,
			UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errRoomCode
			}
			return err
		}
		if out, err = loadRoom(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.room.update", "room", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteRoom soft-deletes a room. (Sections referencing it keep the id; the timetable module checks it later.)
func (s *Service) DeleteRoom(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := loadRoom(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.SoftDeleteRoom(ctx, sqlc.SoftDeleteRoomParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.room.delete", "room", id, &r.BranchID, r, nil, m)
	})
}

// ── Departments & designations (tenant-wide lookups) ────────────────────

var (
	errDeptCode  = apperr.Conflict("department_code_taken", "Another department already uses this code.")
	errDesigCode = apperr.Conflict("designation_code_taken", "Another designation already uses this code.")
	errTenantAdm = apperr.ForbiddenCode("branch_scope", "Only school-wide admins can change departments and designations.")
)

// ListDepartments returns all departments.
func (s *Service) ListDepartments(ctx context.Context, p *auth.Principal) ([]DepartmentResponse, error) {
	out := []DepartmentResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListDepartments(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, DepartmentResponse(r))
		}
		return err
	})
	return out, err
}

// CreateDepartment adds a department.
func (s *Service) CreateDepartment(ctx context.Context, p *auth.Principal, in lookupRequest, m audit.Meta) (DepartmentResponse, error) {
	if len(p.BranchIDs) > 0 {
		return DepartmentResponse{}, errTenantAdm
	}
	out := DepartmentResponse{ID: uuid.Must(uuid.NewV7()), Name: strings.TrimSpace(in.Name), Code: normCode(in.Code)}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := sqlc.New(tx).InsertDepartment(ctx, sqlc.InsertDepartmentParams{
			ID: out.ID, TenantID: p.TenantID, Name: out.Name, Code: out.Code, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errDeptCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "school.department.create", "department", out.ID, nil, nil, out, m)
	})
	return out, err
}

// UpdateDepartment renames a department.
func (s *Service) UpdateDepartment(ctx context.Context, p *auth.Principal, id uuid.UUID, in lookupUpdateRequest, m audit.Meta) (DepartmentResponse, error) {
	if len(p.BranchIDs) > 0 {
		return DepartmentResponse{}, errTenantAdm
	}
	var out DepartmentResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetDepartment(ctx, sqlc.GetDepartmentParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Department")
		}
		before := DepartmentResponse(r)
		out = before
		if in.Name != nil {
			out.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			out.Code = normCode(*in.Code)
		}
		if err := q.UpdateDepartment(ctx, sqlc.UpdateDepartmentParams{
			Name: out.Name, Code: out.Code, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errDeptCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "school.department.update", "department", id, nil, before, out, m)
	})
	return out, err
}

// DeleteDepartment soft-deletes a department.
func (s *Service) DeleteDepartment(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantAdm
	}
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetDepartment(ctx, sqlc.GetDepartmentParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Department")
		}
		if err := q.SoftDeleteDepartment(ctx, sqlc.SoftDeleteDepartmentParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.department.delete", "department", id, nil, DepartmentResponse(r), nil, m)
	})
}

// ListDesignations returns all designations.
func (s *Service) ListDesignations(ctx context.Context, p *auth.Principal) ([]DesignationResponse, error) {
	out := []DesignationResponse{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).ListDesignations(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, DesignationResponse(r))
		}
		return err
	})
	return out, err
}

// CreateDesignation adds a designation.
func (s *Service) CreateDesignation(ctx context.Context, p *auth.Principal, in lookupRequest, m audit.Meta) (DesignationResponse, error) {
	if len(p.BranchIDs) > 0 {
		return DesignationResponse{}, errTenantAdm
	}
	out := DesignationResponse{ID: uuid.Must(uuid.NewV7()), Name: strings.TrimSpace(in.Name), Code: normCode(in.Code),
		IsTeaching: in.IsTeaching != nil && *in.IsTeaching}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		if err := sqlc.New(tx).InsertDesignation(ctx, sqlc.InsertDesignationParams{
			ID: out.ID, TenantID: p.TenantID, Name: out.Name, Code: out.Code, IsTeaching: out.IsTeaching, CreatedBy: &p.UserID,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errDesigCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "school.designation.create", "designation", out.ID, nil, nil, out, m)
	})
	return out, err
}

// UpdateDesignation patches a designation.
func (s *Service) UpdateDesignation(ctx context.Context, p *auth.Principal, id uuid.UUID, in lookupUpdateRequest, m audit.Meta) (DesignationResponse, error) {
	if len(p.BranchIDs) > 0 {
		return DesignationResponse{}, errTenantAdm
	}
	var out DesignationResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetDesignation(ctx, sqlc.GetDesignationParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Designation")
		}
		before := DesignationResponse(r)
		out = before
		if in.Name != nil {
			out.Name = strings.TrimSpace(*in.Name)
		}
		if in.Code != nil {
			out.Code = normCode(*in.Code)
		}
		if in.IsTeaching != nil {
			out.IsTeaching = *in.IsTeaching
		}
		if err := q.UpdateDesignation(ctx, sqlc.UpdateDesignationParams{
			Name: out.Name, Code: out.Code, IsTeaching: out.IsTeaching, UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id,
		}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return errDesigCode
			}
			return err
		}
		return s.audit(ctx, tx, p, "school.designation.update", "designation", id, nil, before, out, m)
	})
	return out, err
}

// DeleteDesignation soft-deletes a designation.
func (s *Service) DeleteDesignation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	if len(p.BranchIDs) > 0 {
		return errTenantAdm
	}
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		r, err := q.GetDesignation(ctx, sqlc.GetDesignationParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return notFound(err, "Designation")
		}
		if err := q.SoftDeleteDesignation(ctx, sqlc.SoftDeleteDesignationParams{UpdatedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "school.designation.delete", "designation", id, nil, DesignationResponse(r), nil, m)
	})
}

// audit writes an entry for the acting principal.
func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}
