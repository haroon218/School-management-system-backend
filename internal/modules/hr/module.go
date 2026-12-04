package hr

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the HR module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. numbers is School Setup's sequence service, adapted in internal/app.
func New(d deps.Deps, numbers Numbers) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /employees.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "hr.employee.view")
	manage := auth.Require(httpx.Error, "hr.employee.manage")
	r.Route("/employees", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Patch("/{id}", m.h.update)
		r.With(manage).Post("/{id}/status", m.h.setStatus)
	})
}
