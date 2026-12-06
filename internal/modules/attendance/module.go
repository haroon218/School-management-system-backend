package attendance

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the Attendance module (M08).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. calendar is School Setup's closed-day list and notify tells guardians about
// absences (may be nil); both are adapted in internal/app.
func New(d deps.Deps, calendar Calendar, notify Notifier) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, calendar: calendar, notify: notify}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /attendance and /staff-attendance.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "attendance.student.view", permManage, permOwn)
	mark := auth.Require(httpx.Error, permManage, permOwn)
	r.Route("/attendance", func(r chi.Router) {
		r.With(view).Get("/daily", m.h.daily)
		r.With(view).Get("/sections/{id}", m.h.sectionDay)
		r.With(mark).Put("/sections/{id}", m.h.mark)
		r.With(view).Get("/sections/{id}/register", m.h.register)
		r.With(view).Get("/sections/{id}/register.csv", m.h.register)
		r.With(view).Get("/students/{id}", m.h.student)
	})
	r.Route("/staff-attendance", func(r chi.Router) {
		r.With(auth.Require(httpx.Error, "attendance.staff.view", "attendance.staff.manage")).Get("/", m.h.staffDay)
		r.With(auth.Require(httpx.Error, "attendance.staff.manage")).Put("/", m.h.markStaff)
	})
	// Families: their own children's attendance (guardianship is checked per child).
	r.Get("/my/attendance", m.h.myAttendance)
}
