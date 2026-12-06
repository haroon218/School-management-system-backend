package fees

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
)

// Module wires the Fees & Billing module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps, numbers Numbers, notify Notifier, ledger GeneralLedger) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, numbers: numbers, jobs: d.Jobs, notify: notify, ledger: ledger}
	jobs.Register(d.Jobs, &batchWorker{svc: svc})
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /fee-heads, /fee-structures, /installment-plans, /discount-types, /student-discounts,
// /invoice-batches, /invoices, /payments, /fee-defaulters, /fee-reminders and /fee-ledger.
func (m *Module) Routes(r chi.Router) {
	view := auth.Require(httpx.Error, "fees.setup.view")
	manage := auth.Require(httpx.Error, "fees.setup.manage")
	r.Route("/fee-heads", func(r chi.Router) {
		r.With(view).Get("/", m.h.listHeads)
		r.With(manage).Post("/", m.h.createHead)
		r.With(manage).Post("/defaults", m.h.seedHeads)
		r.With(manage).Patch("/{id}", m.h.updateHead)
		r.With(manage).Delete("/{id}", m.h.deleteHead)
	})
	r.Route("/fee-structures", func(r chi.Router) {
		r.With(view).Get("/", m.h.listStructures)
		r.With(manage).Post("/", m.h.createStructure)
		r.With(view).Get("/{id}", m.h.getStructure)
		r.With(manage).Patch("/{id}", m.h.updateStructure)
		r.With(manage).Delete("/{id}", m.h.deleteStructure)
		r.With(manage).Put("/{id}/lines", m.h.replaceLines)
		r.With(manage).Post("/{id}/installment-plans", m.h.createPlan)
	})
	r.Route("/discount-types", func(r chi.Router) {
		r.With(view).Get("/", m.h.listDiscountTypes)
		r.With(manage).Post("/", m.h.createDiscountType)
		r.With(manage).Patch("/{id}", m.h.updateDiscountType)
		r.With(manage).Delete("/{id}", m.h.deleteDiscountType)
	})
	grant := auth.Require(httpx.Error, "fees.discount.create")
	approve := auth.Require(httpx.Error, "fees.discount.approve")
	seeDiscounts := auth.Require(httpx.Error, "fees.discount.create", "fees.discount.approve", "fees.invoice.view")
	r.Route("/student-discounts", func(r chi.Router) {
		r.With(seeDiscounts).Get("/", m.h.listStudentDiscounts)
		r.With(grant).Post("/", m.h.createStudentDiscount)
		r.With(approve).Post("/{id}/approve", m.h.decide("approve"))
		r.With(approve).Post("/{id}/reject", m.h.decide("reject"))
		r.With(approve).Post("/{id}/revoke", m.h.decide("revoke"))
	})
	invView := auth.Require(httpx.Error, "fees.invoice.view")
	invCreate := auth.Require(httpx.Error, "fees.invoice.create")
	r.Route("/invoice-batches", func(r chi.Router) {
		r.With(invView).Get("/", m.h.listBatches)
		r.With(invCreate).Post("/", m.h.createBatch)
		r.With(invView).Post("/preview", m.h.previewBatch)
		r.With(invView).Get("/{id}", m.h.getBatch)
	})
	r.Route("/invoices", func(r chi.Router) {
		r.With(invView).Get("/", m.h.listInvoices)
		r.With(invView).Get("/export.csv", m.h.listInvoicesCSV)
		r.With(invView).Post("/preview", m.h.previewInvoice)
		r.With(invView).Get("/{id}", m.h.getInvoice)
		r.With(invCreate).Post("/late-fees", m.h.applyLateFees)
		r.With(auth.Require(httpx.Error, "fees.invoice.void")).Post("/{id}/void", m.h.voidInvoice)
		r.With(auth.Require(httpx.Error, "fees.invoice.void")).Post("/{id}/waive-fine", m.h.waiveFine)
	})
	payView := auth.Require(httpx.Error, "fees.invoice.view", "fees.payment.create")
	r.Route("/payments", func(r chi.Router) {
		r.With(payView).Get("/", m.h.listPayments)
		r.With(payView).Get("/export.csv", m.h.listPaymentsCSV)
		r.With(auth.Require(httpx.Error, "fees.payment.create")).Post("/", m.h.createPayment)
		r.With(payView).Get("/{id}", m.h.getPayment)
		r.With(auth.Require(httpx.Error, "fees.payment.reverse")).Post("/{id}/reverse", m.h.reversePayment)
	})
	r.With(payView).Get("/fee-defaulters", m.h.listDefaulters)
	r.With(payView).Get("/fee-defaulters/export.csv", m.h.listDefaultersCSV)
	r.With(auth.Require(httpx.Error, "fees.reminder.send")).Post("/fee-reminders", m.h.sendReminders)
	r.With(payView).Get("/fee-ledger/students/{id}", m.h.studentLedger)
	r.With(payView).Get("/fee-ledger/families/{id}", m.h.familyLedger)
	r.With(manage).Patch("/installment-plans/{id}", m.h.updatePlan)
	r.With(manage).Delete("/installment-plans/{id}", m.h.deletePlan)
	// Families: their own children's fee accounts (guardianship is checked per child).
	r.Get("/my/fees", m.h.myFees)
	r.Get("/my/fees/invoices/{id}", m.h.myInvoice)
	r.Get("/my/fees/payments/{id}", m.h.myPayment)
}
