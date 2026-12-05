package frontoffice

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the front office (M20).
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module; numbers comes from School Setup (adapted in internal/app).
func New(d deps.Deps, numbers Numbers) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /front-office.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permManage, permIssue)
	manage := auth.Require(httpx.Error, permManage)
	issue := auth.Require(httpx.Error, permIssue, permOverride)
	passes := auth.Require(httpx.Error, permView, permIssue, permOverride)
	r.Route("/front-office", func(r chi.Router) {
		r.With(view).Get("/summary", m.h.summary)
		r.With(view).Get("/visitors", m.h.visitors)
		r.With(manage).Post("/visitors", m.h.checkIn)
		r.With(manage).Put("/visitors/{id}", m.h.updateVisitor)
		r.With(manage).Post("/visitors/{id}/checkout", m.h.checkOut)
		r.With(manage).Delete("/visitors/{id}", m.h.deleteVisitor)
		r.With(passes).Get("/gate-passes", m.h.gatePasses)
		r.With(issue).Post("/gate-passes", m.h.issue)
		r.With(passes).Get("/gate-passes/{id}", m.h.gatePass)
		r.With(issue).Post("/gate-passes/{id}/return", m.h.returned)
		r.With(issue).Get("/pickups/{studentID}", m.h.pickups)
		r.With(view).Get("/post", m.h.postal)
		r.With(manage).Post("/post", m.h.logPost)
		r.With(manage).Put("/post/{id}", m.h.updatePost)
		r.With(manage).Post("/post/{id}/handover", m.h.handOver)
		r.With(manage).Delete("/post/{id}", m.h.deletePost)
		r.With(view).Get("/calls", m.h.calls)
		r.With(manage).Post("/calls", m.h.logCall)
		r.With(manage).Put("/calls/{id}", m.h.updateCall)
		r.With(manage).Post("/calls/{id}/follow-up", m.h.followUp)
		r.With(manage).Delete("/calls/{id}", m.h.deleteCall)
		// Complaints and grievances (4.6, D064).
		seeComplaints := auth.Require(httpx.Error, permComplaintView, permComplaintManage)
		logComplaint := auth.Require(httpx.Error, permComplaintLog, permComplaintManage)
		workComplaint := auth.Require(httpx.Error, permComplaintManage)
		r.With(seeComplaints).Get("/complaints/summary", m.h.complaintSummary)
		r.With(seeComplaints).Get("/complaints", m.h.complaints)
		r.With(logComplaint).Post("/complaints", m.h.logComplaint)
		r.With(seeComplaints).Get("/complaints/{id}", m.h.complaintByID)
		r.With(workComplaint).Put("/complaints/{id}", m.h.triageComplaint)
		r.With(workComplaint).Post("/complaints/{id}/status", m.h.complaintStatus)
		r.With(workComplaint).Post("/complaints/{id}/comments", m.h.complaintComment)
	})
	// Family portal: a guardian's own complaints.
	r.Get("/my/complaints", m.h.myComplaints)
	r.Post("/my/complaints", m.h.raiseComplaint)
	r.Get("/my/complaints/{id}", m.h.myComplaint)
	r.Post("/my/complaints/{id}/replies", m.h.replyToComplaint)
}
