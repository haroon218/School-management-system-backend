package platform

import (
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the platform module.
type Module struct{ h *handler }

// New builds the module. identity (IAM) and setup (School) are adapted in internal/app.
func New(d deps.Deps, identity Identity, setup Setup) *Module {
	svc := &Service{db: d.DB, identity: identity, setup: setup, clock: d.Clock}
	return &Module{h: &handler{svc: svc, clock: d.Clock, secureCookie: d.Cfg.CookieSecure}}
}

// PublicRoutes mounts sign-up (rate-limited per IP).
func (m *Module) PublicRoutes(r chi.Router) {
	r.With(httpx.RateLimit(5, time.Minute)).Post("/public/signup", m.h.signup)
	r.With(httpx.RateLimit(60, time.Minute)).Get("/public/slug-available", m.h.slugAvailable)
}

// Routes: the platform console (Phase 5) mounts here, behind platform.* permissions.
func (m *Module) Routes(chi.Router) {}
