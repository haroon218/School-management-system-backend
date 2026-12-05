package accounts

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Permissions owned by accounts.
const (
	permView    = "accounts.ledger.view"
	permSetup   = "accounts.setup.manage"
	permCreate  = "accounts.journal.create"
	permApprove = "accounts.journal.approve"
)

// Module wires the general ledger.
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

// Routes mounts /accounts.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, permView, permSetup, permCreate, permApprove)
	setup := auth.Require(httpx.Error, permSetup)
	create := auth.Require(httpx.Error, permCreate)
	approve := auth.Require(httpx.Error, permApprove)
	draft := auth.Require(httpx.Error, permCreate, permApprove)
	r.Route("/accounts", func(r chi.Router) {
		r.With(view).Get("/chart", m.h.chart)
		r.With(setup).Post("/chart", m.h.saveAccount)
		r.With(setup).Put("/chart/{id}", m.h.saveAccount)
		r.With(setup).Delete("/chart/{id}", m.h.deleteAccount)
		r.With(view).Get("/fiscal-years", m.h.fiscalYears)
		r.With(setup).Post("/fiscal-years", m.h.createFiscalYear)
		r.With(setup).Post("/fiscal-years/{id}/lock", m.h.lockYear)
		r.With(setup).Post("/fiscal-years/{id}/close", m.h.closeYear)
		r.With(view).Get("/journals", m.h.journals)
		r.With(draft).Post("/journals", m.h.createVoucher)
		r.With(view).Get("/journals/{id}", m.h.journal)
		r.With(draft).Put("/journals/{id}", m.h.updateVoucher)
		r.With(draft).Delete("/journals/{id}", m.h.deleteVoucher)
		r.With(create).Post("/journals/{id}/submit", m.h.transition("submit"))
		r.With(approve).Post("/journals/{id}/approve", m.h.transition("approve"))
		r.With(approve).Post("/journals/{id}/reject", m.h.transition("reject"))
		r.With(approve).Post("/journals/{id}/reverse", m.h.reverse)
		r.With(view).Get("/ledger", m.h.ledger)
		r.With(view).Get("/trial-balance", m.h.trialBalance)
	})
}
