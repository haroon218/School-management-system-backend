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
	req := func(perm rbac.Permission) func(http.Handler) http.Handler { return auth.Require(httpx.Error, perm) }

	// Any member may read the profile (app header, branding); editing needs school.profile.update.
	r.Get("/school", m.h.getProfile)
	r.With(req("school.profile.update")).Patch("/school", m.h.updateProfile)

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
	r.Route("/number-sequences", func(r chi.Router) {
		r.With(req("school.settings.manage")).Get("/", m.h.listSequences)
		r.With(req("school.settings.manage")).Patch("/{id}", m.h.updateSequence)
	})
}
