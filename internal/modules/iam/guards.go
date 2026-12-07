package iam

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Assignment is one role granted to a member, tenant-wide (BranchID nil) or for one branch.
type Assignment struct {
	RoleID   uuid.UUID
	BranchID *uuid.UUID
}

var (
	errEscalation  = apperr.ForbiddenCode("privilege_escalation", "You can only grant or remove access that you have yourself.")
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only manage access in your own branches.")
	errLastOwner   = apperr.Rule("last_owner", "A school must keep at least one active owner.")
)

// The core anti-escalation rule: an actor may only touch access that is a subset of their own.
// It applies to granting roles, removing roles, editing role permissions and suspending users,
// so a Principal can't create an Owner, demote one, or lock one out. held comes from heldPermissions.
func ensureSubset(held rbac.Set, perms []rbac.Permission) error {
	for _, p := range perms {
		if !held.Has(p) {
			return errEscalation
		}
	}
	return nil
}

// heldPermissions is what the actor's roles grant, before the session drops the modules outside the school's
// plan (D084). Escalation is judged against this, so a plan without, say, Payroll doesn't stop an owner from
// inviting an accountant whose role still lists payroll permissions (D089).
func heldPermissions(ctx context.Context, q *sqlc.Queries, actor *auth.Principal) (rbac.Set, error) {
	if actor.MembershipID == uuid.Nil {
		return actor.Perms, nil
	}
	codes, err := q.ListMembershipPermissions(ctx, sqlc.ListMembershipPermissionsParams{TenantID: actor.TenantID, MembershipID: actor.MembershipID})
	if err != nil {
		return nil, err
	}
	perms := actor.Perms.Codes()
	for _, c := range codes {
		perms = append(perms, rbac.Permission(c))
	}
	return rbac.NewSet(perms...), nil
}

// ensureBranches: a branch-scoped actor can only grant branch-scoped roles inside their branches.
func ensureBranches(actor *auth.Principal, as []Assignment) error {
	if len(actor.BranchIDs) == 0 {
		return nil
	}
	for _, a := range as {
		if a.BranchID == nil || !actor.CanAccessBranch(*a.BranchID) {
			return errBranchScope
		}
	}
	return nil
}

// rolePermissions loads the permission codes of the given roles.
func rolePermissions(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, roleIDs []uuid.UUID) (map[uuid.UUID][]rbac.Permission, error) {
	out := make(map[uuid.UUID][]rbac.Permission, len(roleIDs))
	if len(roleIDs) == 0 {
		return out, nil
	}
	rows, err := q.ListRolePermissions(ctx, sqlc.ListRolePermissionsParams{TenantID: tenantID, RoleIds: roleIDs})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.RoleID] = append(out[r.RoleID], rbac.Permission(r.PermissionCode))
	}
	return out, nil
}

// validateAssignments checks roles and branches exist, dedupes, and enforces escalation + branch scope.
// Returns the role codes by ID.
func validateAssignments(ctx context.Context, q *sqlc.Queries, actor *auth.Principal, as []Assignment) ([]Assignment, map[uuid.UUID]string, error) {
	type key struct {
		role   uuid.UUID
		branch uuid.UUID
	}
	seen := map[key]bool{}
	var clean []Assignment
	roleSet := map[uuid.UUID]bool{}
	branchSet := map[uuid.UUID]bool{}
	for _, a := range as {
		k := key{role: a.RoleID}
		if a.BranchID != nil {
			k.branch = *a.BranchID
			branchSet[*a.BranchID] = true
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		roleSet[a.RoleID] = true
		clean = append(clean, a)
	}
	roleIDs := keys(roleSet)
	roles, err := q.GetRolesByIDs(ctx, sqlc.GetRolesByIDsParams{TenantID: actor.TenantID, Ids: roleIDs})
	if err != nil {
		return nil, nil, err
	}
	if len(roles) != len(roleIDs) {
		return nil, nil, apperr.Rule("unknown_role", "One or more roles don't exist.")
	}
	codes := make(map[uuid.UUID]string, len(roles))
	for _, r := range roles {
		codes[r.ID] = r.Code
	}
	if len(branchSet) > 0 {
		n, err := q.CountBranches(ctx, sqlc.CountBranchesParams{TenantID: actor.TenantID, Ids: keys(branchSet)})
		if err != nil {
			return nil, nil, err
		}
		if int(n) != len(branchSet) {
			return nil, nil, apperr.Rule("unknown_branch", "One or more branches don't exist.")
		}
	}
	for _, a := range clean {
		if a.BranchID != nil && codes[a.RoleID] == rbac.RoleOwner {
			return nil, nil, apperr.Rule("owner_role_tenant_wide", "The Owner role can't be limited to a branch.")
		}
	}
	perms, err := rolePermissions(ctx, q, actor.TenantID, roleIDs)
	if err != nil {
		return nil, nil, err
	}
	held, err := heldPermissions(ctx, q, actor)
	if err != nil {
		return nil, nil, err
	}
	for _, id := range roleIDs {
		if err := ensureSubset(held, perms[id]); err != nil {
			return nil, nil, err
		}
	}
	if err := ensureBranches(actor, clean); err != nil {
		return nil, nil, err
	}
	return clean, codes, nil
}

// ensureCanManage: the actor may manage a member only if the member's current access is a subset of
// theirs (and, for branch-scoped actors, all of it is inside their branches).
func ensureCanManage(ctx context.Context, q *sqlc.Queries, actor *auth.Principal, current []sqlc.ListMemberRolesRow) error {
	as := make([]Assignment, len(current))
	ids := map[uuid.UUID]bool{}
	for i, r := range current {
		as[i] = Assignment{RoleID: r.RoleID, BranchID: r.BranchID}
		ids[r.RoleID] = true
	}
	if err := ensureBranches(actor, as); err != nil {
		return err
	}
	perms, err := rolePermissions(ctx, q, actor.TenantID, keys(ids))
	if err != nil {
		return err
	}
	held, err := heldPermissions(ctx, q, actor)
	if err != nil {
		return err
	}
	for _, p := range perms {
		if err := ensureSubset(held, p); err != nil {
			return err
		}
	}
	return nil
}

// validPermissions checks codes are assignable tenant permissions and dedupes them.
func validPermissions(codes []string) ([]rbac.Permission, error) {
	seen := map[string]bool{}
	out := make([]rbac.Permission, 0, len(codes))
	for _, c := range codes {
		if seen[c] {
			continue
		}
		seen[c] = true
		d, ok := rbac.Lookup(rbac.Permission(c))
		if !ok || d.Deprecated || d.Module == "platform" {
			return nil, apperr.Validation([]apperr.FieldError{{Field: "permissions", Code: "unknown_permission", Message: "unknown permission " + c}})
		}
		out = append(out, d.Code)
	}
	return out, nil
}

func keys[K comparable, V any](m map[K]V) []K {
	out := make([]K, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// escapeLike escapes LIKE wildcards in user search input.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
