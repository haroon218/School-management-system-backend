// Package reports serves role dashboards (M23). It only reads: aggregates come from its own queries over the
// tables of other modules (D022), so it never imports them.
package reports

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the Reports & Analytics module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps) *Module {
	svc := &Service{db: d.DB, clock: d.Clock}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /dashboard/admin, /dashboard/accountant and the caller's own /dashboard/teacher.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "reports.dashboard.view")
	r.With(view).Get("/dashboard/admin", m.h.admin)
	r.With(view).Get("/dashboard/accountant", m.h.accountant)
	r.With(auth.Require(httpx.Error, "reports.dashboard.teacher")).Get("/dashboard/teacher", m.h.teacher)
}
