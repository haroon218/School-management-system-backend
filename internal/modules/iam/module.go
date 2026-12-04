package iam

import (
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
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
	r.With(httpx.RateLimit(10, time.Minute)).Post("/auth/login", m.h.login)
	r.With(httpx.RateLimit(30, time.Minute)).Post("/auth/refresh", m.h.refresh)
	r.With(httpx.RateLimit(30, time.Minute)).Post("/auth/logout", m.h.logout)
	r.With(httpx.RateLimit(5, time.Minute)).Post("/auth/forgot-password", m.h.forgotPassword)
	r.With(httpx.RateLimit(10, time.Minute)).Post("/auth/reset-password", m.h.resetPassword)
}

// Routes mounts the authenticated endpoints. These are self-service (any signed-in user), so they
// need no permission; the service only ever acts on the caller's own identity.
func (m *Module) Routes(r chi.Router) {
	r.Get("/me", m.h.me)
	r.Post("/auth/switch-tenant", m.h.switchTenant)
}
