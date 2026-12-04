package fees

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the Fees & Billing module.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module.
func New(d deps.Deps) *Module {
	svc := &Service{db: d.DB, clock: d.Clock}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /fee-heads, /fee-structures, /installment-plans, /discount-types and /student-discounts.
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
	r.With(manage).Patch("/installment-plans/{id}", m.h.updatePlan)
	r.With(manage).Delete("/installment-plans/{id}", m.h.deletePlan)
}
