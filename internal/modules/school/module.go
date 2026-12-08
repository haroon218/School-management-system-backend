package school

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

// Module wires the school-setup module. Service is exported so internal/app can adapt it for other
// modules (sign-up bootstrap, number sequences).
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

// Routes mounts the authenticated endpoints.
func (m *Module) Routes(r chi.Router) {
	req := func(perms ...rbac.Permission) func(http.Handler) http.Handler {
		return auth.Require(httpx.Error, perms...)
	}

	// Any member may read the profile (app header, branding); editing needs school.profile.update.
	r.Get("/school", m.h.getProfile)
	r.With(req("school.profile.update")).Patch("/school", m.h.updateProfile)
	// Plan, billing and usage: for those who run the school's account (5.7).
	r.With(req("school.subscription.view")).Get("/school/subscription", m.h.subscription)

	r.Route("/branches", func(r chi.Router) {
		r.With(req("school.branch.view")).Get("/", m.h.listBranches)
		r.With(req("school.branch.manage")).Post("/", m.h.createBranch)
		r.With(req("school.branch.view")).Get("/{id}", m.h.getBranch)
		r.With(req("school.branch.manage")).Patch("/{id}", m.h.updateBranch)
	})
	r.Route("/academic-years", func(r chi.Router) {
		r.With(req("school.academic_year.view")).Get("/", m.h.listYears)
		r.With(req("school.academic_year.manage")).Post("/", m.h.createYear)
		r.With(req("school.academic_year.view")).Get("/{id}", m.h.getYear)
		r.With(req("school.academic_year.manage")).Patch("/{id}", m.h.updateYear)
		r.With(req("school.academic_year.manage")).Post("/{id}/activate", m.h.activateYear)
		r.With(req("school.academic_year.manage")).Post("/{id}/close", m.h.closeYear)
		r.With(req("school.academic_year.manage")).Put("/{id}/terms", m.h.setTerms)
	})
	r.Route("/settings", func(r chi.Router) {
		r.With(req("school.settings.manage")).Get("/", m.h.listSettings)
		r.With(req("school.settings.manage")).Put("/{key}", m.h.putSetting)
		r.With(req("school.settings.manage")).Delete("/{key}", m.h.resetSetting)
	})
	r.With(req("school.calendar.manage")).Put("/branches/{id}/weekly-offs", m.h.setWeeklyOffs)

	// Calendar and lookup lists are readable by every member (staff, parents and students see the
	// school calendar; HR and academics pick departments, designations and rooms). Changes need permissions.
	r.Route("/calendar", func(r chi.Router) {
		r.Get("/events", m.h.listEvents)
		r.With(req("school.calendar.manage")).Post("/events", m.h.createEvent)
		r.With(req("school.calendar.manage")).Put("/events/{id}", m.h.updateEvent)
		r.With(req("school.calendar.manage")).Delete("/events/{id}", m.h.deleteEvent)
		r.Get("/weekly-offs", m.h.listWeeklyOffs)
		r.Get("/working-days", m.h.workingDays)
	})
	infra := req("school.infrastructure.manage")
	r.Route("/buildings", func(r chi.Router) {
		r.Get("/", m.h.listBuildings)
		r.With(infra).Post("/", m.h.createBuilding)
		r.With(infra).Patch("/{id}", m.h.updateBuilding)
		r.With(infra).Delete("/{id}", m.h.deleteBuilding)
	})
	r.Route("/rooms", func(r chi.Router) {
		r.Get("/", m.h.listRooms)
		r.With(infra).Post("/", m.h.createRoom)
		r.With(infra).Patch("/{id}", m.h.updateRoom)
		r.With(infra).Delete("/{id}", m.h.deleteRoom)
	})
	r.Route("/departments", func(r chi.Router) {
		r.Get("/", m.h.listDepartments)
		r.With(infra).Post("/", m.h.createDepartment)
		r.With(infra).Patch("/{id}", m.h.updateDepartment)
		r.With(infra).Delete("/{id}", m.h.deleteDepartment)
	})
	r.Route("/designations", func(r chi.Router) {
		r.Get("/", m.h.listDesignations)
		r.With(infra).Post("/", m.h.createDesignation)
		r.With(infra).Patch("/{id}", m.h.updateDesignation)
		r.With(infra).Delete("/{id}", m.h.deleteDesignation)
	})
	r.Route("/custom-fields", func(r chi.Router) {
		// Forms and profiles need the definitions; only settings managers change them.
		r.With(req("school.settings.manage", "students.student.view", "hr.employee.view")).Get("/", m.h.listCustomFields)
		r.With(req("school.settings.manage")).Post("/", m.h.createCustomField)
		r.With(req("school.settings.manage")).Put("/order", m.h.orderCustomFields)
		r.With(req("school.settings.manage")).Patch("/{id}", m.h.updateCustomField)
		r.With(req("school.settings.manage")).Delete("/{id}", m.h.deleteCustomField)
	})
	r.Route("/number-sequences", func(r chi.Router) {
		r.With(req("school.settings.manage")).Get("/", m.h.listSequences)
		r.With(req("school.settings.manage")).Patch("/{id}", m.h.updateSequence)
	})
}
