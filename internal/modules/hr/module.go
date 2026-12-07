package hr

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the HR module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. numbers and calendar come from School Setup, attendance marks approved leave (all
// adapted in internal/app).
func New(d deps.Deps, numbers Numbers, calendar Calendar, attendance StaffLeave, logins StaffInviter) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, calendar: calendar, attendance: attendance, logins: logins}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /employees (+ contracts, documents, exit), /leave and /my/leave.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "hr.employee.view")
	manage := auth.Require(httpx.Error, "hr.employee.manage")
	r.Route("/employees", func(r chi.Router) {
		r.With(view).Get("/", m.h.list)
		r.With(manage).Post("/", m.h.create)
		r.With(view).Get("/{id}", m.h.get)
		r.With(manage).Patch("/{id}", m.h.update)
		r.With(manage).Post("/{id}/status", m.h.setStatus)
		// Giving a login also needs the right to invite users (IAM checks the role can be granted).
		r.With(manage, auth.Require(httpx.Error, "iam.user.create")).Post("/{id}/login", m.h.inviteLogin)
		r.With(view).Get("/{id}/contracts", m.h.contracts)
		r.With(manage).Post("/{id}/contracts", m.h.saveContract)
		r.With(manage).Put("/{id}/contracts/{contractId}", m.h.saveContract)
		r.With(manage).Delete("/{id}/contracts/{contractId}", m.h.deleteContract)
		r.With(view).Get("/{id}/documents", m.h.documents)
		r.With(manage).Post("/{id}/documents", m.h.addDocument)
		r.With(manage).Post("/{id}/documents/{docId}/verify", m.h.verifyDocument)
		r.With(manage).Delete("/{id}/documents/{docId}", m.h.removeDocument)
		r.With(view).Get("/{id}/exit", m.h.getExit)
		r.With(manage).Post("/{id}/exit", m.h.recordExit)
		r.With(manage).Post("/{id}/exit/settlement", m.h.settleExit)
		r.With(manage).Delete("/{id}/exit", m.h.undoExit)
	})
	anyLeave := auth.Require(httpx.Error, permApply, permApprove, permManage)
	staffLeave := auth.Require(httpx.Error, permApprove, permManage)
	leaveManage := auth.Require(httpx.Error, permManage)
	r.Route("/leave", func(r chi.Router) {
		r.With(anyLeave).Get("/types", m.h.leaveTypes)
		r.With(leaveManage).Post("/types", m.h.saveLeaveType)
		r.With(leaveManage).Put("/types/{id}", m.h.saveLeaveType)
		r.With(staffLeave).Get("/balances", m.h.balances)
		r.With(leaveManage).Put("/balances", m.h.setBalance)
		r.With(staffLeave).Get("/requests", m.h.leaveRequests)
		r.With(leaveManage).Post("/requests", m.h.applyFor)
		r.With(anyLeave).Get("/requests/{id}", m.h.leaveRequest)
		r.With(auth.Require(httpx.Error, permApprove)).Post("/requests/{id}/approve", m.h.decideLeave(true))
		r.With(auth.Require(httpx.Error, permApprove)).Post("/requests/{id}/reject", m.h.decideLeave(false))
		r.With(anyLeave).Post("/requests/{id}/cancel", m.h.cancelLeave)
	})
	r.With(auth.Require(httpx.Error, permApply)).Get("/my/leave", m.h.myLeave)
	r.With(auth.Require(httpx.Error, permApply)).Post("/my/leave", m.h.applyForMe)
}
