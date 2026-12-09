package approvals

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires approval workflows (H1).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. notify sends approval notifications (may be nil).
func New(d deps.Deps, notify Notifier) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, notify: notify, finishers: map[string]approval.Finisher{}}
	if d.Jobs != nil {
		jobs.Register(d.Jobs, &escalateWorker{svc: svc})
		jobs.Every(d.Jobs, escalateEvery, escalateArgs{})
	}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// Gate is the module's approval gate for other modules.
func (m *Module) Gate() approval.Gate { return m.Service }

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /approvals.
func (m *Module) Routes(r chi.Router) {
	manage := auth.Require(httpx.Error, permManage)
	inbox := auth.Require(httpx.Error, permInbox, permManage)
	r.Route("/approvals", func(r chi.Router) {
		r.With(manage).Get("/workflows", m.h.workflows)
		r.With(manage).Post("/workflows", m.h.saveWorkflow)
		r.With(manage).Put("/workflows/{id}", m.h.saveWorkflow)
		r.With(manage).Delete("/workflows/{id}", m.h.deleteWorkflow)
		r.With(inbox).Get("/setup", m.h.setup)
		r.With(inbox).Get("/inbox", m.h.inbox)
		r.With(inbox).Get("/requests", m.h.requests)
		r.With(inbox).Get("/requests/{id}", m.h.request)
		r.With(inbox).Post("/requests/{id}/approve", m.h.act(true))
		r.With(inbox).Post("/requests/{id}/reject", m.h.act(false))
		r.With(inbox).Get("/subject", m.h.subject)
		r.With(inbox).Get("/delegations", m.h.delegations)
		r.With(inbox).Post("/delegations", m.h.addDelegation)
		r.With(inbox).Delete("/delegations/{id}", m.h.deleteDelegation)
	})
}
