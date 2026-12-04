package academics

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the academics module.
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

// Routes mounts the authenticated endpoints (academics.structure.view / .manage, academics.assignment.manage).
func (m *Module) Routes(r chi.Router) {
	m.h.routes(r,
		auth.Require(httpx.Error, "academics.structure.view"),
		auth.Require(httpx.Error, "academics.structure.manage"),
		auth.Require(httpx.Error, "academics.assignment.manage"))
}
