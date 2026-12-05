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
func New(d deps.Deps, notify Notifier) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, notify: notify}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /welfare and the family /my/health and /my/behaviour.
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

		// Discipline (D066): reporters see their own reports; managers act, resolve and tell families.
		register := auth.Require(httpx.Error, permDiscView, permDiscManage, permDiscReport)
		report := auth.Require(httpx.Error, permDiscReport, permDiscManage)
		act := auth.Require(httpx.Error, permDiscManage)
		points := auth.Require(httpx.Error, permDiscView, permDiscManage, permAward)
		award := auth.Require(httpx.Error, permAward, permDiscManage)
		r.With(register).Get("/incidents", m.h.incidents)
		r.With(report).Post("/incidents", m.h.reportIncident)
		r.With(register).Get("/incidents/{id}", m.h.incident)
		r.With(act).Put("/incidents/{id}", m.h.updateIncident)
		r.With(act).Delete("/incidents/{id}", m.h.deleteIncident)
		r.With(act).Post("/incidents/{id}/actions", m.h.addAction)
		r.With(act).Delete("/actions/{id}", m.h.deleteAction)
		r.With(act).Post("/incidents/{id}/resolve", m.h.resolve)
		r.With(act).Post("/incidents/{id}/reopen", m.h.reopen)
		r.With(act).Post("/incidents/{id}/notify", m.h.notifyGuardians)
		r.With(points).Get("/points", m.h.points)
		r.With(award).Post("/points", m.h.award)
		r.With(points).Get("/points/board", m.h.board)
		r.With(points).Delete("/points/{id}", m.h.removePoints)
		r.With(points).Get("/students/{studentID}/behaviour", m.h.studentBehaviour)
	})
	r.Get("/my/health", m.h.myHealth)
	r.Get("/my/behaviour", m.h.myBehaviour)
}
