package timetable

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

const (
	permView   = "timetable.timetable.view"
	permManage = "timetable.timetable.manage"
	permSub    = "timetable.substitution.manage"
)

// Module wires the Timetable module (M09).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. calendar is School Setup's closed-day list, adapted in internal/app.
func New(d deps.Deps, calendar Calendar) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, calendar: calendar}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /timetable.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage)
	manage := auth.Require(httpx.Error, permManage)
	subView := auth.Require(httpx.Error, permView, permManage, permSub)
	sub := auth.Require(httpx.Error, permSub)
	r.Route("/timetable", func(r chi.Router) {
		r.With(view).Get("/lookups", m.h.lookups)
		r.With(view).Get("/bell-schedules", m.h.listSchedules)
		r.With(manage).Post("/bell-schedules", m.h.createSchedule)
		r.With(manage).Put("/bell-schedules/{id}", m.h.updateSchedule)
		r.With(manage).Delete("/bell-schedules/{id}", m.h.deleteSchedule)
		r.With(view).Get("/sections/{id}", m.h.section)
		r.With(manage).Put("/sections/{id}/draft", m.h.saveDraft)
		r.With(manage).Delete("/sections/{id}/draft", m.h.discardDraft)
		r.With(manage).Post("/sections/{id}/publish", m.h.publish)
		r.With(manage).Post("/sections/{id}/generate", m.h.generate)
		r.With(view).Get("/teacher-constraints", m.h.teacherConstraints)
		r.With(manage).Put("/teacher-constraints/{id}", m.h.setTeacherConstraint)
		r.With(view).Get("/teachers/{id}", m.h.teacher)
		r.With(view).Get("/rooms/{id}", m.h.room)
		r.With(subView).Get("/substitutions", m.h.substitutionDay)
		r.With(sub).Get("/substitutions/candidates", m.h.candidates)
		r.With(sub).Post("/substitutions", m.h.substitute)
		r.With(sub).Delete("/substitutions/{id}", m.h.removeSubstitution)
	})
	// Families: their own child's class timetable (guardianship is checked per child).
	r.Get("/my/timetable", m.h.myTimetable)
}
