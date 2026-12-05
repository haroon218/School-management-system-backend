package inventory

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires inventory (M19).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; numbers gives stock entries their STK- numbers.
func New(d deps.Deps, numbers Numbers) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /inventory.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permStock)
	manage := auth.Require(httpx.Error, permManage)
	stock := auth.Require(httpx.Error, permStock)
	r.Route("/inventory", func(r chi.Router) {
		r.With(view).Get("/categories", m.h.categories)
		r.With(manage).Post("/categories", m.h.createCategory)
		r.With(manage).Put("/categories/{id}", m.h.updateCategory)
		r.With(manage).Delete("/categories/{id}", m.h.deleteCategory)
		r.With(view).Get("/units", m.h.units)
		r.With(manage).Post("/units", m.h.createUnit)
		r.With(manage).Post("/units/defaults", m.h.defaultUnits)
		r.With(manage).Put("/units/{id}", m.h.updateUnit)
		r.With(manage).Delete("/units/{id}", m.h.deleteUnit)
		r.With(view).Get("/items", m.h.items)
		r.With(manage).Post("/items", m.h.createItem)
		r.With(view).Get("/items/{id}", m.h.item)
		r.With(manage).Put("/items/{id}", m.h.updateItem)
		r.With(manage).Delete("/items/{id}", m.h.deleteItem)
		r.With(view).Get("/items/{id}/ledger", m.h.ledger)
		r.With(view).Get("/stores", m.h.stores)
		r.With(manage).Post("/stores", m.h.createStore)
		r.With(manage).Put("/stores/{id}", m.h.updateStore)
		r.With(manage).Delete("/stores/{id}", m.h.deleteStore)
		r.With(view).Get("/stock", m.h.stock)
		r.With(view).Get("/entries", m.h.entries)
		r.With(stock).Post("/entries", m.h.createEntry)
		r.With(view).Get("/entries/{id}", m.h.entry)
	})
}
