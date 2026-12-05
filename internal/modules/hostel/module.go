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
// notify tells guardians how out-passes go (may be nil).
func New(d deps.Deps, notify Notifier) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, notify: notify}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /hostels.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permAllocate, permVisitors, permOutpass)
	manage := auth.Require(httpx.Error, permManage)
	allocate := auth.Require(httpx.Error, permAllocate)
	visitorsView := auth.Require(httpx.Error, permView, permVisitors)
	visitors := auth.Require(httpx.Error, permVisitors)
	passesView := auth.Require(httpx.Error, permView, permOutpass)
	passes := auth.Require(httpx.Error, permOutpass)
	r.Route("/hostels", func(r chi.Router) {
		r.With(view).Get("/", m.h.hostels)
		r.With(manage).Post("/", m.h.createHostel)
		r.With(view).Get("/allocations", m.h.allocations)
		r.With(allocate).Post("/allocations", m.h.allocate)
		r.With(allocate).Post("/allocations/{id}/end", m.h.end)
		r.With(allocate).Post("/allocations/{id}/move", m.h.move)
		r.With(allocate).Delete("/allocations/{id}", m.h.unallocate)
		r.With(visitorsView).Get("/visitors", m.h.visitors)
		r.With(visitors).Post("/visitors", m.h.logVisitor)
		r.With(visitors).Post("/visitors/{id}/out", m.h.visitorOut)
		r.With(passesView).Get("/outpasses", m.h.outpasses)
		r.With(passes).Post("/outpasses", m.h.issueOutpass)
		r.With(passes).Post("/outpasses/{id}/decide", m.h.decideOutpass)
		r.With(passes).Post("/outpasses/{id}/out", m.h.outpassLeft)
		r.With(passes).Post("/outpasses/{id}/in", m.h.outpassReturned)
		r.With(passes).Post("/outpasses/{id}/cancel", m.h.cancelOutpass)
		r.With(manage).Put("/rooms/{id}", m.h.updateRoom)
		r.With(manage).Delete("/rooms/{id}", m.h.deleteRoom)
		r.With(view).Get("/rooms/{id}/beds", m.h.beds)
		r.With(view).Get("/{id}", m.h.hostel)
		r.With(manage).Put("/{id}", m.h.updateHostel)
		r.With(manage).Delete("/{id}", m.h.deleteHostel)
		r.With(manage).Post("/{id}/rooms", m.h.addRoom)
		r.With(view).Get("/{id}/menu", m.h.menu)
		r.With(manage).Put("/{id}/menu", m.h.setMenu)
	})
	r.Get("/my/hostel", m.h.myHostel)
	r.Get("/my/hostel/menu", m.h.myMenu)
	r.Get("/my/hostel/outpasses", m.h.myOutpasses)
	r.Post("/my/hostel/outpasses", m.h.requestOutpass)
	r.Post("/my/hostel/outpasses/{id}/cancel", m.h.cancelMyOutpass)
}
