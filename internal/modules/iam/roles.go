package iam

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var errOwnerLocked = apperr.Rule("owner_role_locked", "The Owner role always has full access and can't be edited.")

// PermissionCatalog returns assignable permissions grouped by module (catalog order).
func PermissionCatalog() []PermissionGroup {
	var out []PermissionGroup
	idx := map[string]int{}
	for _, d := range rbac.Catalog {
		if d.Deprecated || d.Module == "platform" {
			continue
		}
		i, ok := idx[d.Module]
		if !ok {
			i = len(out)
			idx[d.Module] = i
			out = append(out, PermissionGroup{Module: d.Module})
		}
		out[i].Permissions = append(out[i].Permissions, PermissionInfo{Code: string(d.Code), Description: d.Description})
	}
	return out
}

// ListRoles lists the school's roles with permissions and member counts.
func (s *Service) ListRoles(ctx context.Context, p *auth.Principal) ([]RoleResponse, error) {
	var out []RoleResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		rows, err := q.ListRoles(ctx, p.TenantID)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(rows))
		for i, r := range rows {
			ids[i] = r.ID
		}
		perms, err := rolePermissions(ctx, q, p.TenantID, ids)
		if err != nil {
			return err
		}
		out = make([]RoleResponse, len(rows))
		for i, r := range rows {
			out[i] = roleResponse(r.ID, r.Name, r.Code, r.Description, r.IsSystem, int(r.MemberCount), perms[r.ID])
		}
		return nil
	})
	return out, err
}

// GetRole returns one role.
func (s *Service) GetRole(ctx context.Context, p *auth.Principal, id uuid.UUID) (RoleResponse, error) {
	var out RoleResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = loadRole(ctx, sqlc.New(tx), p.TenantID, id)
		return err
	})
	return out, err
}

func loadRole(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID) (RoleResponse, error) {
	r, err := q.GetRole(ctx, sqlc.GetRoleParams{TenantID: tenantID, ID: id})
	if err != nil {
		return RoleResponse{}, notFound(err, "Role")
	}
	n, err := q.CountRoleAssignments(ctx, sqlc.CountRoleAssignmentsParams{TenantID: tenantID, RoleID: id})
	if err != nil {
		return RoleResponse{}, err
	}
	perms, err := rolePermissions(ctx, q, tenantID, []uuid.UUID{id})
	if err != nil {
		return RoleResponse{}, err
	}
	return roleResponse(r.ID, r.Name, r.Code, r.Description, r.IsSystem, int(n), perms[id]), nil
}

func roleResponse(id uuid.UUID, name, code string, desc *string, system bool, members int, perms []rbac.Permission) RoleResponse {
	codes := make([]string, len(perms))
	for i, p := range perms {
		codes[i] = string(p)
	}
	slices.Sort(codes)
	return RoleResponse{ID: id, Name: name, Code: code, Description: desc, IsSystem: system,
		Locked: code == rbac.RoleOwner, MemberCount: members, Permissions: codes}
}

// RoleInput creates or edits a role.
type RoleInput struct {
	Name        *string
	Description *string
	Permissions *[]string
}

// CreateRole adds a custom role. The actor can only include permissions they hold.
func (s *Service) CreateRole(ctx context.Context, p *auth.Principal, name string, desc *string, codes []string, m audit.Meta) (RoleResponse, error) {
	perms, err := validPermissions(codes)
	if err != nil {
		return RoleResponse{}, err
	}
	name = strings.TrimSpace(name)
	code := roleCode(name)
	if code == "" {
		return RoleResponse{}, apperr.Validation([]apperr.FieldError{{Field: "name", Code: "invalid", Message: "must contain letters or numbers"}})
	}
	var out RoleResponse
	err = database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		held, err := heldPermissions(ctx, q, p)
		if err != nil {
			return err
		}
		if err := ensureSubset(held, perms); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.InsertRole(ctx, sqlc.InsertRoleParams{ID: id, TenantID: p.TenantID, Name: name, Code: code, Description: desc}); err != nil {
			if _, ok := database.IsUniqueViolation(err); ok {
				return apperr.Conflict("role_exists", "A role with this name already exists.")
			}
			return err
		}
		if err := setRolePermissions(ctx, q, p.TenantID, id, perms); err != nil {
			return err
		}
		if out, err = loadRole(ctx, q, p.TenantID, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.role.create",
			EntityType: "role", EntityID: &id, After: out}, m)
	})
	return out, err
}

// UpdateRole edits name/description/permissions. Changes reach signed-in users at their next token refresh.
func (s *Service) UpdateRole(ctx context.Context, p *auth.Principal, id uuid.UUID, in RoleInput, m audit.Meta) (RoleResponse, error) {
	var newPerms []rbac.Permission
	if in.Permissions != nil {
		var err error
		if newPerms, err = validPermissions(*in.Permissions); err != nil {
			return RoleResponse{}, err
		}
	}
	var out RoleResponse
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadRole(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		if before.Locked && (in.Permissions != nil || in.Name != nil) {
			return errOwnerLocked
		}
		// You may only edit a role whose current AND new access you fully hold.
		old := make([]rbac.Permission, len(before.Permissions))
		for i, c := range before.Permissions {
			old[i] = rbac.Permission(c)
		}
		held, err := heldPermissions(ctx, q, p)
		if err != nil {
			return err
		}
		if err := ensureSubset(held, old); err != nil {
			return err
		}
		if err := ensureSubset(held, newPerms); err != nil {
			return err
		}
		name, desc := before.Name, before.Description
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Description != nil {
			desc = in.Description
		}
		if err := q.UpdateRole(ctx, sqlc.UpdateRoleParams{Name: name, Description: desc, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if in.Permissions != nil {
			if err := setRolePermissions(ctx, q, p.TenantID, id, newPerms); err != nil {
				return err
			}
		}
		if out, err = loadRole(ctx, q, p.TenantID, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.role.update",
			EntityType: "role", EntityID: &id, Before: before, After: out}, m)
	})
	return out, err
}

// DeleteRole removes a custom role that nobody holds.
func (s *Service) DeleteRole(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		before, err := loadRole(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		if before.IsSystem {
			return apperr.Rule("system_role", "Built-in roles can't be deleted.")
		}
		if before.MemberCount > 0 {
			return apperr.Conflict("role_in_use", "Remove this role from all users before deleting it.")
		}
		if _, err := q.DeleteRole(ctx, sqlc.DeleteRoleParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "iam.role.delete",
			EntityType: "role", EntityID: &id, Before: before}, m)
	})
}

func setRolePermissions(ctx context.Context, q *sqlc.Queries, tenantID, roleID uuid.UUID, perms []rbac.Permission) error {
	if err := q.DeleteRolePermissions(ctx, sqlc.DeleteRolePermissionsParams{TenantID: tenantID, RoleID: roleID}); err != nil {
		return err
	}
	if len(perms) == 0 {
		return nil
	}
	codes := make([]string, len(perms))
	for i, p := range perms {
		codes[i] = string(p)
	}
	return q.InsertRolePermissions(ctx, sqlc.InsertRolePermissionsParams{TenantID: tenantID, RoleID: roleID, Codes: codes})
}

var nonCode = regexp.MustCompile(`[^a-z0-9]+`)

// roleCode derives a stable code from a custom role name ("Exam Officer" → "custom_exam_officer").
// The prefix keeps custom codes from ever colliding with future system templates.
func roleCode(name string) string {
	c := strings.Trim(nonCode.ReplaceAllString(strings.ToLower(name), "_"), "_")
	if c == "" {
		return ""
	}
	return "custom_" + c
}
