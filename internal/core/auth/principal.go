package auth

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// Principal is the authenticated caller, attached to the request context.
type Principal struct {
	UserID       uuid.UUID
	TenantID     uuid.UUID // uuid.Nil for platform-level sessions
	MembershipID uuid.UUID
	UserType     string      // staff|guardian|student|owner
	BranchIDs    []uuid.UUID // empty = all branches of the tenant
	Perms        rbac.Set
	// ReadOnly: the school is suspended, so the session may read but not write (D082).
	ReadOnly bool
	// Impersonator is set when Campus OS support is viewing the school as this user (D086).
	Impersonator *Impersonator
}

// Impersonator is the platform admin behind an impersonation session.
type Impersonator struct {
	SessionID uuid.UUID // platform_impersonations.id
	Name      string
	Until     time.Time
}

// Can reports whether the principal holds permission p.
func (p *Principal) Can(perm rbac.Permission) bool { return p.Perms.Has(perm) }

// CanAccessBranch reports whether the principal may act on branch id.
func (p *Principal) CanAccessBranch(id uuid.UUID) bool {
	return len(p.BranchIDs) == 0 || slices.Contains(p.BranchIDs, id)
}

type ctxKey struct{}

// WithPrincipal returns a context carrying p.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// PrincipalFrom returns the principal, or nil for anonymous requests.
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// MustPrincipal returns the principal and panics if missing (only use behind Authenticate).
func MustPrincipal(ctx context.Context) *Principal {
	p := PrincipalFrom(ctx)
	if p == nil {
		panic("auth: no principal in context; route is missing Authenticate middleware")
	}
	return p
}
