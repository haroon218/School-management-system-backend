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
	permExpense = "accounts.expense.manage"
	permExpOK   = "accounts.expense.approve"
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
	expView := auth.Require(httpx.Error, permView, permExpense, permExpOK)
	expense := auth.Require(httpx.Error, permExpense)
	expDraft := auth.Require(httpx.Error, permExpense, permExpOK)
	expOK := auth.Require(httpx.Error, permExpOK)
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
		r.With(expView).Get("/money-accounts", m.h.moneyAccounts)
		r.With(setup).Post("/money-accounts", m.h.saveMoneyAccount)
		r.With(setup).Put("/money-accounts/{id}", m.h.saveMoneyAccount)
		r.With(expView).Get("/vendors", m.h.vendors)
		r.With(expense).Post("/vendors", m.h.saveVendor)
		r.With(expense).Put("/vendors/{id}", m.h.saveVendor)
		r.With(expView).Get("/bills", m.h.bills)
		r.With(expDraft).Post("/bills", m.h.createBill)
		r.With(expView).Get("/bills/{id}", m.h.bill)
		r.With(expDraft).Put("/bills/{id}", m.h.updateBill)
		r.With(expDraft).Delete("/bills/{id}", m.h.deleteBill)
		r.With(expDraft).Post("/bills/{id}/submit", m.h.billTransition("submit"))
		r.With(expOK).Post("/bills/{id}/approve", m.h.billTransition("approve"))
		r.With(expOK).Post("/bills/{id}/reject", m.h.billTransition("reject"))
		r.With(expOK).Post("/bills/{id}/void", m.h.billTransition("void"))
		r.With(expense).Post("/bills/{id}/payments", m.h.payBill)
		r.With(expOK).Post("/bills/{id}/payments/{paymentID}/void", m.h.voidBillPayment)
		r.With(expView).Get("/income", m.h.incomes)
		r.With(expense).Post("/income", m.h.createIncome)
		r.With(expOK).Post("/income/{id}/void", m.h.voidIncome)
		r.With(view).Get("/reports/profit-loss", m.h.profitLoss)
		r.With(view).Get("/reports/balance-sheet", m.h.balanceSheet)
		r.With(view).Get("/reports/cash-flow", m.h.cashFlow)
		r.With(view).Get("/reports/day-book", m.h.dayBook)
		r.With(view).Get("/budgets", m.h.budgets)
		r.With(setup).Post("/budgets", m.h.saveBudget)
		r.With(view).Get("/budgets/{id}", m.h.budget)
		r.With(setup).Put("/budgets/{id}", m.h.saveBudget)
		r.With(setup).Delete("/budgets/{id}", m.h.deleteBudget)
		r.With(view).Get("/budgets/{id}/variance", m.h.budgetVariance)
		r.With(view).Get("/reconciliations", m.h.reconciliations)
		r.With(setup).Post("/reconciliations", m.h.startReconciliation)
		r.With(view).Get("/reconciliations/{id}", m.h.reconciliation)
		r.With(setup).Put("/reconciliations/{id}", m.h.updateReconciliation)
		r.With(setup).Delete("/reconciliations/{id}", m.h.deleteReconciliation)
		r.With(setup).Post("/reconciliations/{id}/items", m.h.tickReconciliation)
		r.With(setup).Post("/reconciliations/{id}/complete", m.h.completeReconciliation)
	})
}
