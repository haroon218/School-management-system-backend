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

// New builds the module; numbers comes from School Setup (adapted in internal/app).
func New(d deps.Deps, numbers Numbers) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /library.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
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
	})
}
