package iam

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// Module wires the IAM module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps) *Module {
	svc := &Service{
		db: d.DB, tokens: d.Tokens, clock: d.Clock, mail: d.Mailer, log: d.Log,
		refreshTTL: d.Cfg.RefreshTokenTTL, appBaseURL: d.Cfg.AppBaseURL,
	}
	return &Module{Service: svc, h: &handler{svc: svc, clock: d.Clock, secureCookie: d.Cfg.CookieSecure}}
}

// PublicRoutes mounts the unauthenticated auth endpoints (rate-limited per IP).
// Paths are registered flat (no r.Route("/auth")) because /auth/switch-tenant lives in the authenticated group.
func (m *Module) PublicRoutes(r chi.Router) {
	r.With(httpx.RateLimit(60, time.Minute)).Post("/auth/login", m.h.login)
	r.With(httpx.RateLimit(300, time.Minute)).Post("/auth/refresh", m.h.refresh)
	r.With(httpx.RateLimit(120, time.Minute)).Post("/auth/logout", m.h.logout)
	r.With(httpx.RateLimit(5, time.Minute)).Post("/auth/forgot-password", m.h.forgotPassword)
	r.With(httpx.RateLimit(10, time.Minute)).Post("/auth/reset-password", m.h.resetPassword)
	r.With(httpx.RateLimit(30, time.Minute)).Get("/public/invite", m.h.previewInvite)
	r.With(httpx.RateLimit(10, time.Minute)).Post("/auth/accept-invite", m.h.acceptInvite)
}

// Routes mounts the authenticated endpoints. /me and /auth/switch-tenant are self-service (any signed-in
// user, acting only on their own identity); everything else requires an iam.* permission.
func (m *Module) Routes(r chi.Router) {
	r.Get("/me", m.h.me)
	r.Post("/auth/switch-tenant", m.h.switchTenant)

	req := func(perm rbac.Permission) func(http.Handler) http.Handler { return auth.Require(httpx.Error, perm) }
	r.Route("/users", func(r chi.Router) {
		r.With(req("iam.user.view")).Get("/", m.h.listUsers)
		r.With(req("iam.user.create")).Post("/invite", m.h.inviteUser)
		r.With(req("iam.user.view")).Get("/{id}", m.h.getUser)
		r.With(req("iam.user.create")).Post("/{id}/resend-invite", m.h.resendInvite)
		r.With(req("iam.user.create")).Delete("/{id}/invite", m.h.cancelInvite)
		r.With(req("iam.role.manage")).Put("/{id}/roles", m.h.setUserRoles)
		r.With(req("iam.user.update")).Patch("/{id}/status", m.h.setUserStatus)
	})
	r.With(req("iam.role.view")).Get("/permissions", m.h.listPermissions)
	r.Route("/roles", func(r chi.Router) {
		r.With(req("iam.role.view")).Get("/", m.h.listRoles)
		r.With(req("iam.role.manage")).Post("/", m.h.createRole)
		r.With(req("iam.role.view")).Get("/{id}", m.h.getRole)
		r.With(req("iam.role.manage")).Patch("/{id}", m.h.updateRole)
		r.With(req("iam.role.manage")).Delete("/{id}", m.h.deleteRole)
	})
	r.With(req("iam.audit.view")).Get("/audit-logs", m.h.listAuditLogs)
}
