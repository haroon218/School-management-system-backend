package welfare

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires student welfare (M21).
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

// Routes mounts /welfare and the family /my/health.
func (m *Module) Routes(r chi.Router) {
	see := auth.Require(httpx.Error, permHealthView, permHealthManage)
	manage := auth.Require(httpx.Error, permHealthManage)
	// Anyone who can open a student sees the allergy banner: it is safety information.
	banner := auth.Require(httpx.Error, permStudentView, permHealthView, permHealthManage)
	log := auth.Require(httpx.Error, permHealthView, permHealthManage, permInfirmary)
	record := auth.Require(httpx.Error, permInfirmary)
	r.Route("/welfare", func(r chi.Router) {
		r.With(see).Get("/health/{studentID}", m.h.health)
		r.With(manage).Put("/health/{studentID}", m.h.saveProfile)
		r.With(manage).Post("/health/{studentID}/vaccinations", m.h.addVaccination)
		r.With(manage).Delete("/vaccinations/{id}", m.h.deleteVaccination)
		r.With(banner).Get("/students/{studentID}/alert", m.h.alert)
		r.With(banner).Get("/alerts", m.h.alerts)
		r.With(log).Get("/infirmary", m.h.visits)
		r.With(record).Post("/infirmary", m.h.recordVisit)
		r.With(record).Put("/infirmary/{id}", m.h.updateVisit)
		r.With(record).Delete("/infirmary/{id}", m.h.deleteVisit)
	})
	r.Get("/my/health", m.h.myHealth)
}
