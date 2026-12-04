package students

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the Students & Guardians module.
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

// Routes mounts /students, /guardians and /enrollments.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "students.student.view")
	create := auth.Require(httpx.Error, "students.student.create")
	update := auth.Require(httpx.Error, "students.student.update")
	archive := auth.Require(httpx.Error, "students.student.delete")
	guardians := auth.Require(httpx.Error, "students.guardian.manage")
	findGuardians := auth.Require(httpx.Error, "students.guardian.manage", "students.student.view")
	r.Route("/students", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(create).Post("/", m.h.create)
		r.With(view).Get("/{id}", m.h.get)
		r.With(update).Patch("/{id}", m.h.update)
		r.With(archive).Delete("/{id}", m.h.archive)
		r.With(update).Post("/{id}/enrollments", m.h.enroll)
		r.With(guardians).Put("/{id}/guardians/{guardianId}", m.h.linkGuardian)
		r.With(guardians).Delete("/{id}/guardians/{guardianId}", m.h.unlinkGuardian)
	})
	r.With(update).Patch("/enrollments/{id}", m.h.placement)
	r.Route("/guardians", func(r chi.Router) {
		r.With(findGuardians).Get("/", m.h.searchGuardians)
		r.With(guardians).Post("/", m.h.createGuardian)
		r.With(findGuardians).Get("/{id}", m.h.getGuardian)
		r.With(guardians).Patch("/{id}", m.h.updateGuardian)
	})
}
