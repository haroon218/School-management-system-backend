package library

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the library (M16).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; numbers comes from School Setup and fees from Fees (adapted in internal/app).
func New(d deps.Deps, numbers Numbers, fees Fees) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, fees: fees}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /library.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
	desk := auth.Require(httpx.Error, permCirculation)
	r.Route("/library", func(r chi.Router) {
		r.With(view).Get("/books", m.h.books)
		r.With(manage).Post("/books", m.h.createBook)
		r.With(view).Get("/categories", m.h.categories)
		r.With(view).Get("/books/{id}", m.h.book)
		r.With(manage).Put("/books/{id}", m.h.updateBook)
		r.With(manage).Delete("/books/{id}", m.h.deleteBook)
		r.With(manage).Post("/books/{id}/copies", m.h.addCopies)
		r.With(manage).Put("/copies/{id}", m.h.updateCopy)
		r.With(view).Get("/copies/lookup", m.h.lookup)
		r.With(desk).Get("/issues", m.h.issues)
		r.With(desk).Post("/issues", m.h.issue)
		r.With(desk).Post("/returns", m.h.returnBook)
		r.With(desk).Post("/issues/{id}/renew", m.h.renew)
		r.With(desk).Post("/issues/{id}/fine", m.h.settleFine)
		r.With(desk).Get("/borrowers", m.h.borrowers)
		r.With(desk).Get("/borrowers/{type}/{id}", m.h.card)
		r.With(desk).Get("/reservations", m.h.reservations)
		r.With(desk).Post("/reservations", m.h.reserve)
		r.With(desk).Delete("/reservations/{id}", m.h.cancelReservation)
		r.With(desk).Get("/summary", m.h.summary)
		r.With(desk).Get("/reports/popular", m.h.popular)
	})
	r.Get("/my/library", m.h.myLibrary)
}
