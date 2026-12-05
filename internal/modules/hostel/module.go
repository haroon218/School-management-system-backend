package hostel

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the hostel (M18).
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

// Routes mounts /hostels.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permAllocate)
	manage := auth.Require(httpx.Error, permManage)
	allocate := auth.Require(httpx.Error, permAllocate)
	r.Route("/hostels", func(r chi.Router) {
		r.With(view).Get("/", m.h.hostels)
		r.With(manage).Post("/", m.h.createHostel)
		r.With(view).Get("/allocations", m.h.allocations)
		r.With(allocate).Post("/allocations", m.h.allocate)
		r.With(allocate).Post("/allocations/{id}/end", m.h.end)
		r.With(allocate).Post("/allocations/{id}/move", m.h.move)
		r.With(allocate).Delete("/allocations/{id}", m.h.unallocate)
		r.With(manage).Put("/rooms/{id}", m.h.updateRoom)
		r.With(manage).Delete("/rooms/{id}", m.h.deleteRoom)
		r.With(view).Get("/rooms/{id}/beds", m.h.beds)
		r.With(view).Get("/{id}", m.h.hostel)
		r.With(manage).Put("/{id}", m.h.updateHostel)
		r.With(manage).Delete("/{id}", m.h.deleteHostel)
		r.With(manage).Post("/{id}/rooms", m.h.addRoom)
	})
	r.Get("/my/hostel", m.h.myHostel)
}
