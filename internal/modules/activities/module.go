package activities

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires clubs and activities (M15).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; fees bills activity fees (Fees, adapted in internal/app).
func New(d deps.Deps, fees Fees) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, fees: fees}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /activities and the family /my/activities.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permMembers)
	manage := auth.Require(httpx.Error, permManage)
	// The service checks that a members.manage holder is in charge of the activity.
	members := auth.Require(httpx.Error, permManage, permMembers)
	student := auth.Require(httpx.Error, permView, permManage, permMembers, "students.student.view")
	r.Route("/activities", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(student).Get("/students/{studentID}", m.h.studentActivities)
		r.With(members).Put("/members/{id}", m.h.setRole)
		r.With(members).Post("/members/{id}/leave", m.h.leave)
		r.With(members).Delete("/members/{id}", m.h.removeMember)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Put("/{id}", m.h.update)
		r.With(manage).Delete("/{id}", m.h.delete)
		r.With(manage).Post("/{id}/archive", m.h.setArchived(true))
		r.With(manage).Post("/{id}/restore", m.h.setArchived(false))
		r.With(view).Get("/{id}/members", m.h.members)
		r.With(members).Post("/{id}/members", m.h.join)
	})
	r.Get("/my/activities", m.h.myActivities)
}
