package transport

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires transport (M17).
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

// Routes mounts /transport.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
	assign := auth.Require(httpx.Error, permAssign)
	board := auth.Require(httpx.Error, permBoard, permAssign)
	seeRiders := auth.Require(httpx.Error, permView, permManage, permAssign)
	seeRoutes := auth.Require(httpx.Error, permView, permManage, permAssign, permBoard)
	r.Route("/transport", func(r chi.Router) {
		r.With(view).Get("/crew", m.h.crew)
		r.With(manage).Post("/crew", m.h.addCrew)
		r.With(manage).Put("/crew/{id}", m.h.updateCrew)
		r.With(manage).Delete("/crew/{id}", m.h.removeCrew)
		r.With(view).Get("/vehicles", m.h.vehicles)
		r.With(manage).Post("/vehicles", m.h.createVehicle)
		r.With(view).Get("/vehicles/{id}", m.h.vehicle)
		r.With(manage).Put("/vehicles/{id}", m.h.updateVehicle)
		r.With(manage).Delete("/vehicles/{id}", m.h.deleteVehicle)
		r.With(view).Get("/alerts", m.h.alerts)
		r.With(seeRoutes).Get("/routes", m.h.routes)
		r.With(manage).Post("/routes", m.h.createRoute)
		r.With(manage).Post("/routes/copy", m.h.copyRoutes)
		r.With(seeRoutes).Get("/routes/{id}", m.h.route)
		r.With(manage).Put("/routes/{id}", m.h.updateRoute)
		r.With(manage).Delete("/routes/{id}", m.h.deleteRoute)
		r.With(manage).Post("/routes/{id}/stops", m.h.addStop)
		r.With(manage).Put("/routes/{id}/stop-order", m.h.orderStops)
		r.With(manage).Put("/stops/{id}", m.h.updateStop)
		r.With(manage).Delete("/stops/{id}", m.h.deleteStop)
		r.With(seeRiders).Get("/assignments", m.h.assignments)
		r.With(assign).Post("/assignments", m.h.assign)
		r.With(assign).Post("/assignments/{id}/end", m.h.endAssignment)
		r.With(assign).Post("/assignments/{id}/change", m.h.changeAssignment)
		r.With(assign).Delete("/assignments/{id}", m.h.unassign)
		r.With(board).Get("/routes/{id}/boarding", m.h.boarding)
		r.With(board).Put("/routes/{id}/boarding", m.h.markBoarding)
	})
	r.Get("/my/transport", m.h.myTransport)
}
