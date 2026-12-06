package students

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires the Students & Guardians module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. numbers is School Setup's sequence service, adapted in internal/app.
func New(d deps.Deps, numbers Numbers, portal PortalInviter) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, jobs: d.Jobs, portal: portal}
	jobs.Register(d.Jobs, &importWorker{svc: svc})
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /students (+ /students/imports), /guardians and /enrollments.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "students.student.view")
	create := auth.Require(httpx.Error, "students.student.create")
	update := auth.Require(httpx.Error, "students.student.update")
	archive := auth.Require(httpx.Error, "students.student.delete")
	guardians := auth.Require(httpx.Error, "students.guardian.manage")
	findGuardians := auth.Require(httpx.Error, "students.guardian.manage", "students.student.view")
	imports := auth.Require(httpx.Error, "students.student.export")
	r.Route("/students", func(r chi.Router) {
		r.With(imports).Get("/imports", m.h.listImports)
		r.With(imports).Post("/imports", m.h.createImport)
		r.With(imports).Get("/imports/{id}", m.h.getImport)
		r.With(imports).Post("/imports/{id}/commit", m.h.commitImport)
		r.With(view).Get("/", m.h.list)
		r.With(imports).Get("/export.csv", m.h.export)
		r.With(create).Post("/", m.h.create)
		r.With(view).Get("/{id}", m.h.get)
		r.With(update).Patch("/{id}", m.h.update)
		r.With(archive).Delete("/{id}", m.h.archive)
		r.With(update).Post("/{id}/enrollments", m.h.enroll)
		r.With(view).Get("/{id}/documents", m.h.listDocuments)
		r.With(update).Post("/{id}/documents", m.h.addDocument)
		r.With(update).Post("/{id}/documents/{docId}/verify", m.h.verifyDocument)
		r.With(update).Delete("/{id}/documents/{docId}", m.h.removeDocument)
		r.With(guardians).Put("/{id}/guardians/{guardianId}", m.h.linkGuardian)
		r.With(guardians).Delete("/{id}/guardians/{guardianId}", m.h.unlinkGuardian)
	})
	r.With(update).Patch("/enrollments/{id}", m.h.placement)
	promote := auth.Require(httpx.Error, "students.promotion.manage")
	r.With(promote).Get("/promotions", m.h.promotionOverview)
	r.With(promote).Get("/promotions/roster", m.h.promotionRoster)
	r.With(promote).Post("/promotions", m.h.applyPromotion)
	r.Route("/guardians", func(r chi.Router) {
		r.With(findGuardians).Get("/", m.h.searchGuardians)
		r.With(guardians).Post("/", m.h.createGuardian)
		r.With(findGuardians).Get("/{id}", m.h.getGuardian)
		r.With(guardians).Patch("/{id}", m.h.updateGuardian)
		r.With(guardians).Post("/{id}/portal-invite", m.h.inviteGuardianPortal)
	})
}
