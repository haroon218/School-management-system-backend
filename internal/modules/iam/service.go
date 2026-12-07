package iam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/features"
	"github.com/haroon218/school-management-system-backend/internal/core/logger"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements the IAM use cases.
type Service struct {
	db         *pgxpool.Pool
	repo       repository
	tokens     *auth.TokenManager
	clock      clock.Clock
	mail       mailer.Mailer
	log        *slog.Logger
	refreshTTL time.Duration
	appBaseURL string
}

// Errors returned to clients. Messages never reveal whether an account exists.
var (
	errInvalidCredentials = apperr.Unauthenticated("invalid_credentials", "Incorrect login or password.")
	errAccountLocked      = apperr.Unauthenticated("account_locked", "Too many failed attempts. Try again in 15 minutes.")
	errAccountDisabled    = apperr.ForbiddenCode("account_disabled", "This account is disabled.")
	errNoMembership       = apperr.ForbiddenCode("no_membership", "You don't have access to this school.")
	errTenantInactive     = apperr.ForbiddenCode("tenant_inactive", "This school's account is not active.")
	errMissingRefresh     = apperr.Unauthenticated("missing_refresh_token", "No refresh token was provided.")
	errInvalidRefresh     = apperr.Unauthenticated("invalid_refresh_token", "Your session has ended. Please sign in again.")
	errInvalidResetToken  = apperr.Rule("invalid_reset_token", "This reset link is invalid or has expired.")
)

// dummyHash equalises login timing for unknown users (prevents account enumeration by timing).
var dummyHash = sync.OnceValue(func() string {
	h, _ := auth.HashPassword("timing-equaliser-password")
	return h
})

// SyncPermissions upserts the permission catalog. Run at startup before serving requests.
func (s *Service) SyncPermissions(ctx context.Context) error {
	return s.repo.syncPermissions(ctx, s.db)
}

// ── Login ────────────────────────────────────────────────────────────────

// LoginInput is the login use-case input.
type LoginInput struct {
	Login      string // email or phone
	Password   string
	TenantSlug string // optional; defaults to the user's first school
}

// Login verifies credentials and opens a session in the chosen tenant.
func (s *Service) Login(ctx context.Context, in LoginInput, m audit.Meta) (auth.Session, error) {
	now := s.clock.Now()
	u, err := s.repo.userByLogin(ctx, s.db, normaliseLogin(in.Login))
	if err != nil {
		if apperr.As(err).Kind == apperr.KindNotFound {
			_, _ = auth.VerifyPassword(in.Password, dummyHash())
			return auth.Session{}, errInvalidCredentials
		}
		return auth.Session{}, err
	}
	if u.LockedUntil != nil && u.LockedUntil.After(now) {
		return auth.Session{}, errAccountLocked
	}
	ok := false
	if u.PasswordHash != nil {
		if ok, err = auth.VerifyPassword(in.Password, *u.PasswordHash); err != nil {
			return auth.Session{}, err
		}
	}
	if !ok {
		if err := s.repo.recordLoginFailure(ctx, s.db, u.ID, now); err != nil {
			return auth.Session{}, err
		}
		s.log.WarnContext(ctx, "login failed", "user_id", u.ID)
		return auth.Session{}, errInvalidCredentials
	}
	if u.Status != UserActive {
		return auth.Session{}, errAccountDisabled
	}

	tenantID, err := s.pickTenant(ctx, u.ID, in.TenantSlug)
	if err != nil {
		return auth.Session{}, err
	}
	if err := sqlc.New(s.db).RecordLoginSuccess(ctx, u.ID); err != nil {
		return auth.Session{}, err
	}
	return s.openSession(ctx, u.ID, tenantID, m)
}

// pickTenant chooses the tenant for a new session: by slug, else the first membership.
// Returns nil for a platform admin without memberships (platform console session).
func (s *Service) pickTenant(ctx context.Context, userID uuid.UUID, slug string) (*uuid.UUID, error) {
	var ms []Membership
	err := database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		if err := database.SetUser(ctx, tx, userID); err != nil {
			return err
		}
		var err error
		ms, err = s.repo.memberships(ctx, tx, userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	slug = strings.ToLower(strings.TrimSpace(slug))
	for _, mb := range ms {
		if slug == "" || mb.Slug == slug {
			return &mb.TenantID, nil
		}
	}
	if slug == "" {
		if admin, err := sqlc.New(s.db).IsPlatformAdmin(ctx, userID); err != nil {
			return nil, err
		} else if admin {
			return nil, nil
		}
	}
	return nil, errNoMembership
}

// ── Sessions ─────────────────────────────────────────────────────────────

// IssueSession opens a new session (new refresh-token family) for a user in a tenant.
// Used by sign-up for auto-login.
func (s *Service) IssueSession(ctx context.Context, userID, tenantID uuid.UUID, m audit.Meta) (auth.Session, error) {
	return s.openSession(ctx, userID, &tenantID, m)
}

// Principal builds a school session's principal without minting tokens (impersonation, D086).
func (s *Service) Principal(ctx context.Context, userID, tenantID uuid.UUID) (*auth.Principal, error) {
	return s.principal(ctx, userID, &tenantID)
}

func (s *Service) openSession(ctx context.Context, userID uuid.UUID, tenantID *uuid.UUID, m audit.Meta) (auth.Session, error) {
	p, err := s.principal(ctx, userID, tenantID)
	if err != nil {
		return auth.Session{}, err
	}
	refreshID := uuid.Must(uuid.NewV7())
	var sess auth.Session
	err = database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		sess, err = s.mint(ctx, tx, p, refreshID, refreshID, nil, m)
		return err
	})
	return sess, err
}

// mint signs an access token and stores a new refresh token in the given family.
func (s *Service) mint(ctx context.Context, tx pgx.Tx, p *auth.Principal, id, family uuid.UUID, parent *uuid.UUID, m audit.Meta) (auth.Session, error) {
	now := s.clock.Now()
	access, accessExp, err := s.tokens.Issue(p, now)
	if err != nil {
		return auth.Session{}, err
	}
	raw, hash := newOpaqueToken()
	var tenantID *uuid.UUID
	if p.TenantID != uuid.Nil {
		tenantID = &p.TenantID
	}
	exp := now.Add(s.refreshTTL)
	if err := s.repo.insertRefreshToken(ctx, tx, sqlc.InsertRefreshTokenParams{
		ID: id, UserID: p.UserID, TenantID: tenantID, TokenHash: hash, FamilyID: family, ParentID: parent,
		UserAgent: m.UserAgent, Ip: m.IP, ExpiresAt: exp,
	}); err != nil {
		return auth.Session{}, err
	}
	return auth.Session{AccessToken: access, AccessExpiresAt: accessExp, RefreshToken: raw, RefreshExpiresAt: exp}, nil
}

// principal loads the caller's current roles. Called on login AND every refresh, so role changes
// take effect within one access-token lifetime.
func (s *Service) principal(ctx context.Context, userID uuid.UUID, tenantID *uuid.UUID) (*auth.Principal, error) {
	if tenantID == nil {
		admin, err := sqlc.New(s.db).IsPlatformAdmin(ctx, userID)
		if err != nil {
			return nil, err
		}
		if !admin {
			return nil, errNoMembership
		}
		var perms []rbac.Permission
		for _, d := range rbac.Catalog {
			if d.Module == "platform" && !d.Deprecated {
				perms = append(perms, d.Code)
			}
		}
		return &auth.Principal{UserID: userID, UserType: "platform_admin", Perms: rbac.NewSet(perms...)}, nil
	}

	p := &auth.Principal{UserID: userID, TenantID: *tenantID}
	err := database.WithTenantTx(ctx, s.db, *tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		t, err := q.GetTenantSummary(ctx, *tenantID)
		if database.IsNoRows(err) {
			return errNoMembership
		} else if err != nil {
			return err
		}
		switch t.Status {
		case "trial", "active", "past_due":
		case "suspended":
			p.ReadOnly = true // read-only, never locked out (M00, D082)
		default:
			return errTenantInactive
		}
		mb, err := q.GetActiveMembership(ctx, sqlc.GetActiveMembershipParams{TenantID: *tenantID, UserID: userID})
		if database.IsNoRows(err) {
			return errNoMembership
		} else if err != nil {
			return err
		}
		p.MembershipID, p.UserType = mb.ID, mb.UserType

		codes, err := q.ListMembershipPermissions(ctx, sqlc.ListMembershipPermissionsParams{TenantID: *tenantID, MembershipID: mb.ID})
		if err != nil {
			return err
		}
		perms := make([]rbac.Permission, len(codes))
		for i, c := range codes {
			perms[i] = rbac.Permission(c)
		}
		// Only the modules the school's plan (and its overrides) enable (D084).
		mods, err := features.Load(ctx, q, *tenantID)
		if err != nil {
			return err
		}
		p.Perms = rbac.NewSet(mods.Filter(perms)...)

		scopes, err := q.ListMembershipBranchScopes(ctx, sqlc.ListMembershipBranchScopesParams{TenantID: *tenantID, MembershipID: mb.ID})
		if err != nil {
			return err
		}
		p.BranchIDs = branchScope(scopes)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// branchScope: any tenant-wide role (NULL branch) → all branches (empty list); else the distinct branches.
func branchScope(scopes []*uuid.UUID) []uuid.UUID {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, b := range scopes {
		if b == nil {
			return nil
		}
		if !seen[*b] {
			seen[*b] = true
			out = append(out, *b)
		}
	}
	return out
}

// Refresh rotates a refresh token. Presenting an already-rotated token revokes the whole family
// (token theft detection).
func (s *Service) Refresh(ctx context.Context, raw string, m audit.Meta) (auth.Session, error) {
	if raw == "" {
		return auth.Session{}, errMissingRefresh
	}
	rt, err := s.repo.refreshToken(ctx, s.db, hashToken(raw))
	if database.IsNoRows(err) {
		return auth.Session{}, errInvalidRefresh
	} else if err != nil {
		return auth.Session{}, err
	}
	if rt.RevokedAt != nil {
		s.revokeFamily(ctx, rt.FamilyID, "refresh token reuse detected")
		return auth.Session{}, errInvalidRefresh
	}
	if !s.clock.Now().Before(rt.ExpiresAt) {
		return auth.Session{}, errInvalidRefresh
	}
	u, err := s.repo.userByID(ctx, s.db, rt.UserID)
	if err != nil || u.Status != UserActive {
		s.revokeFamily(ctx, rt.FamilyID, "user missing or inactive")
		return auth.Session{}, errInvalidRefresh
	}
	p, err := s.principal(ctx, rt.UserID, rt.TenantID)
	if err != nil {
		if k := apperr.As(err).Kind; k == apperr.KindForbidden {
			s.revokeFamily(ctx, rt.FamilyID, "membership no longer valid")
			return auth.Session{}, errInvalidRefresh
		}
		return auth.Session{}, err
	}

	newID := uuid.Must(uuid.NewV7())
	var sess auth.Session
	err = database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		n, err := sqlc.New(tx).RevokeRefreshToken(ctx, sqlc.RevokeRefreshTokenParams{ReplacedBy: &newID, ID: rt.ID})
		if err != nil {
			return err
		}
		if n == 0 { // lost a race with another refresh of the same token → treat as reuse
			return errReused
		}
		sess, err = s.mint(ctx, tx, p, newID, rt.FamilyID, &rt.ID, m)
		return err
	})
	if errors.Is(err, errReused) {
		s.revokeFamily(ctx, rt.FamilyID, "concurrent refresh token reuse")
		return auth.Session{}, errInvalidRefresh
	}
	return sess, err
}

var errReused = errors.New("refresh token already rotated")

func (s *Service) revokeFamily(ctx context.Context, family uuid.UUID, reason string) {
	s.log.WarnContext(ctx, "revoking refresh token family", "family_id", family, "reason", reason)
	if err := sqlc.New(s.db).RevokeRefreshFamily(ctx, family); err != nil {
		s.log.ErrorContext(ctx, "revoke refresh family", "err", err)
	}
}

// Logout revokes the session's refresh-token family. Unknown tokens are ignored.
func (s *Service) Logout(ctx context.Context, raw string) error {
	if raw == "" {
		return nil
	}
	rt, err := s.repo.refreshToken(ctx, s.db, hashToken(raw))
	if database.IsNoRows(err) {
		return nil
	} else if err != nil {
		return err
	}
	return sqlc.New(s.db).RevokeRefreshFamily(ctx, rt.FamilyID)
}

// SwitchTenant opens a session in another school the user belongs to and ends the current one.
func (s *Service) SwitchTenant(ctx context.Context, p *auth.Principal, tenantID uuid.UUID, currentRefresh string, m audit.Meta) (auth.Session, error) {
	sess, err := s.openSession(ctx, p.UserID, &tenantID, m)
	if err != nil {
		return auth.Session{}, err
	}
	if currentRefresh != "" {
		if rt, err := s.repo.refreshToken(ctx, s.db, hashToken(currentRefresh)); err == nil && rt.UserID == p.UserID {
			s.revokeFamily(ctx, rt.FamilyID, "switched tenant")
		}
	}
	return sess, nil
}

// ── Password reset ───────────────────────────────────────────────────────

// ForgotPassword emails a one-time reset link. It never reveals whether the email exists.
func (s *Service) ForgotPassword(ctx context.Context, email string) error {
	u, err := s.repo.userByLogin(ctx, s.db, normaliseLogin(email))
	if err != nil {
		if apperr.As(err).Kind == apperr.KindNotFound {
			s.log.InfoContext(ctx, "password reset for unknown email", "email", logger.MaskEmail(email))
			return nil
		}
		return err
	}
	if u.Status == UserDisabled || u.Email == nil {
		return nil
	}
	raw, hash := newOpaqueToken()
	if err := sqlc.New(s.db).InsertAuthToken(ctx, sqlc.InsertAuthTokenParams{
		ID: uuid.Must(uuid.NewV7()), UserID: u.ID, Purpose: purposePasswordReset, TokenHash: hash,
		ExpiresAt: s.clock.Now().Add(resetTokenTTL),
	}); err != nil {
		return err
	}
	link := fmt.Sprintf("%s/reset-password?token=%s", strings.TrimRight(s.appBaseURL, "/"), raw)
	// A failed send is logged, not returned: the response must look the same whether or not the email exists.
	if err := s.mail.Send(ctx, mailer.Message{
		To:      *u.Email,
		Subject: "Reset your password",
		Text: fmt.Sprintf("Hi %s,\n\nUse this link to set a new password (valid for 1 hour):\n%s\n\n"+
			"If you didn't ask for this, you can ignore this email.", u.FullName, link),
	}); err != nil {
		s.log.ErrorContext(ctx, "send password reset email", "err", err)
	}
	return nil
}

// ResetPassword sets a new password from a reset token and signs the user out everywhere.
func (s *Service) ResetPassword(ctx context.Context, token, password string) error {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	return database.WithTx(ctx, s.db, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		userID, err := q.ConsumeAuthToken(ctx, sqlc.ConsumeAuthTokenParams{TokenHash: hashToken(token), Purpose: purposePasswordReset})
		if database.IsNoRows(err) {
			return errInvalidResetToken
		} else if err != nil {
			return err
		}
		if err := q.UpdateUserPassword(ctx, sqlc.UpdateUserPasswordParams{PasswordHash: &hash, ID: userID}); err != nil {
			return err
		}
		return q.RevokeUserRefreshTokens(ctx, userID)
	})
}

// ── /me ──────────────────────────────────────────────────────────────────

// Me returns the caller's profile, schools, permissions and (for tenant sessions) branches and years.
func (s *Service) Me(ctx context.Context, p *auth.Principal) (MeResponse, error) {
	res := MeResponse{UserType: p.UserType, Permissions: []string{}, Branches: []BranchSummary{}, AcademicYears: []AcademicYearSummary{}}
	for _, c := range p.Perms.Codes() {
		res.Permissions = append(res.Permissions, string(c))
	}
	if im := p.Impersonator; im != nil {
		res.Impersonation = &ImpersonationInfo{By: im.Name, EndsAt: im.Until}
	}
	body := func(ctx context.Context, tx pgx.Tx) error {
		if err := database.SetUser(ctx, tx, p.UserID); err != nil {
			return err
		}
		u, err := s.repo.userByID(ctx, tx, p.UserID)
		if err != nil {
			return err
		}
		res.ID, res.FullName, res.Email, res.Phone = u.ID, u.FullName, u.Email, u.Phone
		ms, err := s.repo.memberships(ctx, tx, p.UserID)
		if err != nil {
			return err
		}
		res.Tenants = make([]TenantRef, len(ms))
		for i, mb := range ms {
			res.Tenants[i] = TenantRef{ID: mb.TenantID, Slug: mb.Slug, Name: mb.Name}
		}
		if p.TenantID == uuid.Nil {
			return nil
		}
		return s.loadTenantContext(ctx, tx, p, &res)
	}
	var err error
	if p.TenantID == uuid.Nil {
		err = database.WithTx(ctx, s.db, body)
	} else {
		err = database.WithTenantTx(ctx, s.db, p.TenantID, body)
	}
	return res, err
}

func (s *Service) loadTenantContext(ctx context.Context, tx pgx.Tx, p *auth.Principal, res *MeResponse) error {
	q := sqlc.New(tx)
	t, err := q.GetTenantSummary(ctx, p.TenantID)
	if err != nil {
		return notFound(err, "School")
	}
	var hue *int
	if t.BrandHue != nil {
		h := int(*t.BrandHue)
		hue = &h
	}
	res.Tenant = &TenantSummary{
		ID: t.ID, Slug: t.Slug, Name: t.Name, Currency: strings.TrimSpace(t.Currency),
		Locale: t.Locale, Timezone: t.Timezone, BrandHue: hue, Status: t.Status, TrialEndsAt: t.TrialEndsAt,
	}
	mods, err := features.Load(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	res.Tenant.Modules = mods.Codes()
	branches, err := q.ListBranchesSummary(ctx, p.TenantID)
	if err != nil {
		return err
	}
	for _, b := range branches {
		if p.CanAccessBranch(b.ID) {
			res.Branches = append(res.Branches, BranchSummary(b))
		}
	}
	years, err := q.ListAcademicYearsSummary(ctx, p.TenantID)
	if err != nil {
		return err
	}
	for _, y := range years {
		if p.CanAccessBranch(y.BranchID) {
			res.AcademicYears = append(res.AcademicYears, AcademicYearSummary{
				ID: y.ID, BranchID: y.BranchID, Name: y.Name, Status: y.Status,
				StartDate: y.StartDate.Time.Format(time.DateOnly), EndDate: y.EndDate.Time.Format(time.DateOnly),
			})
		}
	}
	return nil
}

// ── Tenant bootstrap (called by sign-up inside its transaction) ──────────

// EmailTaken reports whether a (non-deleted) user already uses this email.
func (s *Service) EmailTaken(ctx context.Context, email string) (bool, error) {
	e := normaliseLogin(email)
	return sqlc.New(s.db).EmailExists(ctx, &e)
}

// BootstrapOwner creates the system roles, the owner user, membership and Owner role assignment.
// tx must already have app.tenant_id = in.TenantID. Returns the new user's ID.
func (s *Service) BootstrapOwner(ctx context.Context, tx pgx.Tx, in OwnerInput) (uuid.UUID, error) {
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		return uuid.Nil, err
	}
	q := sqlc.New(tx)

	var ownerRole uuid.UUID
	for _, t := range rbac.RoleTemplates() {
		id := uuid.Must(uuid.NewV7())
		desc := t.Description
		if err := q.InsertRole(ctx, sqlc.InsertRoleParams{
			ID: id, TenantID: in.TenantID, Name: t.Name, Code: t.Code, Description: &desc, IsSystem: true,
		}); err != nil {
			return uuid.Nil, fmt.Errorf("insert role %s: %w", t.Code, err)
		}
		if len(t.Permissions) > 0 {
			codes := make([]string, len(t.Permissions))
			for i, p := range t.Permissions {
				codes[i] = string(p)
			}
			if err := q.InsertRolePermissions(ctx, sqlc.InsertRolePermissionsParams{TenantID: in.TenantID, RoleID: id, Codes: codes}); err != nil {
				return uuid.Nil, fmt.Errorf("insert role permissions %s: %w", t.Code, err)
			}
		}
		if t.Code == rbac.RoleOwner {
			ownerRole = id
		}
	}

	userID := uuid.Must(uuid.NewV7())
	email := normaliseLogin(in.Email)
	if err := s.repo.insertUser(ctx, tx, sqlc.InsertUserParams{
		ID: userID, Email: &email, Phone: in.Phone, PasswordHash: &hash, FullName: strings.TrimSpace(in.FullName),
	}); err != nil {
		return uuid.Nil, err
	}
	membershipID := uuid.Must(uuid.NewV7())
	now := s.clock.Now()
	if err := q.InsertMembership(ctx, sqlc.InsertMembershipParams{
		ID: membershipID, TenantID: in.TenantID, UserID: userID, Status: "active", UserType: "owner", JoinedAt: &now,
	}); err != nil {
		return uuid.Nil, err
	}
	if err := q.InsertUserRole(ctx, sqlc.InsertUserRoleParams{
		ID: uuid.Must(uuid.NewV7()), TenantID: in.TenantID, MembershipID: membershipID, RoleID: ownerRole,
	}); err != nil {
		return uuid.Nil, err
	}
	return userID, nil
}

// normaliseLogin trims and lower-cases emails; phones are only trimmed.
func normaliseLogin(s string) string {
	s = strings.TrimSpace(s)
	if strings.Contains(s, "@") {
		return strings.ToLower(s)
	}
	return s
}
