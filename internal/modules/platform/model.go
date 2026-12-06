// Package platform implements M00 Platform: public school sign-up and slug checks, and the platform
// console (5.5): the tenant list with usage, lifecycle and plan changes, and SaaS analytics.
package platform

import (
	"context"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

// Identity is what sign-up needs from IAM. Declared here (consumer side) and wired in internal/app,
// so platform never imports the iam module.
type Identity interface {
	EmailTaken(ctx context.Context, email string) (bool, error)
	// BootstrapOwner creates roles, the owner user and membership inside tx (app.tenant_id already set).
	BootstrapOwner(ctx context.Context, tx pgx.Tx, o Owner) (userID uuid.UUID, err error)
	IssueSession(ctx context.Context, userID, tenantID uuid.UUID, m audit.Meta) (auth.Session, error)
	// Principal is a school session's caller (roles, branches, modules) with no tokens minted.
	Principal(ctx context.Context, userID, tenantID uuid.UUID) (*auth.Principal, error)
}

// Setup is what sign-up needs from School Setup (M02): the main branch, a default academic year and
// number sequences, created inside the sign-up transaction (app.tenant_id already set).
type Setup interface {
	Bootstrap(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, now time.Time) (branchID, academicYearID uuid.UUID, err error)
}

// Owner is the first user of a new school.
type Owner struct {
	TenantID uuid.UUID
	FullName string
	Email    string
	Phone    *string
	Password string
}

// Sign-up defaults.
const (
	defaultPlan   = "trial"
	trialDays     = 30
	defaultLocale = "en"
)

// slugPattern matches the tenants.ck_tenants__slug constraint (3–40 chars).
var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)

// reservedSlugs can't be used as school slugs (they collide with subdomains/routes we own).
var reservedSlugs = map[string]bool{
	"www": true, "api": true, "app": true, "admin": true, "platform": true, "console": true, "dashboard": true,
	"auth": true, "login": true, "signup": true, "register": true, "account": true, "billing": true,
	"help": true, "support": true, "docs": true, "status": true, "blog": true, "mail": true, "email": true,
	"static": true, "assets": true, "cdn": true, "files": true, "media": true, "dev": true, "staging": true,
	"test": true, "demo": true, "root": true, "system": true, "school": true, "schools": true, "campus": true,
}
