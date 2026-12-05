package payroll

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Permissions owned by payroll.
const (
	permSetup        = "payroll.setup.manage"
	permSalaryView   = "payroll.salary.view"
	permSalaryManage = "payroll.salary.manage"
)

// Module wires payroll.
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

// Routes mounts /payroll.
func (m *Module) Routes(r chi.Router) {
	anyPay := auth.Require(httpx.Error, permSetup, permSalaryView, permSalaryManage)
	setup := auth.Require(httpx.Error, permSetup)
	view := auth.Require(httpx.Error, permSalaryView, permSalaryManage)
	manage := auth.Require(httpx.Error, permSalaryManage)
	r.Route("/payroll", func(r chi.Router) {
		r.With(anyPay).Get("/components", m.h.components)
		r.With(setup).Post("/components", m.h.saveComponent)
		r.With(setup).Put("/components/{id}", m.h.saveComponent)
		r.With(anyPay).Get("/structures", m.h.structures)
		r.With(setup).Post("/structures", m.h.saveStructure)
		r.With(setup).Put("/structures/{id}", m.h.saveStructure)
		r.With(view).Get("/salaries", m.h.register)
		r.With(manage).Post("/salaries/preview", m.h.preview)
		r.With(view).Get("/employees/{id}/salary", m.h.salary)
		r.With(manage).Post("/employees/{id}/salary", m.h.revise)
		r.With(manage).Delete("/employees/{id}/salary/{revisionId}", m.h.deleteRevision)
	})
}
