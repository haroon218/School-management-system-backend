package payroll

import (
	"github.com/go-chi/chi/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Permissions owned by payroll.
const (
	permSetup        = "payroll.setup.manage"
	permSalaryView   = "payroll.salary.view"
	permSalaryManage = "payroll.salary.manage"
	permRunView      = "payroll.run.view"
	permRunManage    = "payroll.run.manage"
	permRunApprove   = "payroll.run.approve"
	permPayslipOwn   = "payroll.payslip.own"
	permLoanManage   = "payroll.loan.manage"
)

// Module wires payroll.
type Module struct {
	Service *Service
	h       *handler
}

// New builds the module. calendar comes from School Setup and notify from Communication (adapted in internal/app).
func New(d deps.Deps, calendar Calendar, notify Notifier, ledger GeneralLedger) *Module {
	svc := &Service{db: d.DB, clock: d.Clock, pdf: d.PDF, calendar: calendar, notify: notify, ledger: ledger}
	return &Module{Service: svc, h: &handler{svc: svc}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /payroll and the /my payslip, loan, tax-certificate and expense-claim routes.
func (m *Module) Routes(r chi.Router) {
	anyPay := auth.Require(httpx.Error, permSetup, permSalaryView, permSalaryManage)
	setup := auth.Require(httpx.Error, permSetup)
	view := auth.Require(httpx.Error, permSalaryView, permSalaryManage)
	manage := auth.Require(httpx.Error, permSalaryManage)
	r.Route("/payroll", func(r chi.Router) {
		r.With(anyPay).Get("/components", m.h.components)
		r.With(setup).Post("/components", m.h.saveComponent)
		r.With(setup).Put("/components/{id}", m.h.saveComponent)
		r.With(anyPay).Get("/structures", m.h.structures)
		r.With(setup).Post("/structures", m.h.saveStructure)
		r.With(setup).Put("/structures/{id}", m.h.saveStructure)
		r.With(view).Get("/salaries", m.h.register)
		r.With(manage).Post("/salaries/preview", m.h.preview)
		r.With(view).Get("/employees/{id}/salary", m.h.salary)
		r.With(manage).Post("/employees/{id}/salary", m.h.revise)
		r.With(manage).Delete("/employees/{id}/salary/{revisionId}", m.h.deleteRevision)
		r.With(view).Get("/employees/{id}/account", m.h.account)
		r.With(manage).Put("/employees/{id}/account", m.h.setAccount)

		runView := auth.Require(httpx.Error, permRunView, permRunManage, permRunApprove)
		runManage := auth.Require(httpx.Error, permRunManage)
		runApprove := auth.Require(httpx.Error, permRunApprove)
		r.With(runView).Get("/runs", m.h.runs)
		r.With(runManage).Post("/runs", m.h.createRun)
		r.With(runView).Get("/runs/{id}", m.h.getRun)
		r.With(runManage).Delete("/runs/{id}", m.h.deleteRun)
		r.With(runManage).Post("/runs/{id}/compute", m.h.recompute)
		r.With(runApprove).Post("/runs/{id}/approve", m.h.transition("approve"))
		r.With(runApprove).Post("/runs/{id}/reopen", m.h.transition("reopen"))
		r.With(runManage).Post("/runs/{id}/pay", m.h.pay)
		r.With(runApprove).Post("/runs/{id}/lock", m.h.transition("lock"))
		r.With(runManage).Get("/runs/{id}/bank-file.csv", m.h.bankFile)
		r.With(runView).Get("/runs/{id}/payslips.pdf", m.h.runPayslipsPDF)
		r.With(runView).Get("/runs/{id}/payslips/{payslipId}", m.h.runPayslip)
		r.With(runView).Get("/runs/{id}/payslips/{payslipId}/pdf", m.h.runPayslipPDF)
		r.With(runView).Get("/runs/{id}/adjustments", m.h.adjustments)
		r.With(runManage).Post("/runs/{id}/adjustments", m.h.addAdjustments)
		r.With(runManage).Get("/runs/{id}/adjustments/template.csv", m.h.adjustmentTemplate)
		r.With(runManage).Post("/runs/{id}/adjustments/import", m.h.importAdjustments)
		r.With(runManage).Put("/runs/{id}/adjustments/{adjustmentId}", m.h.updateAdjustment)
		r.With(runManage).Delete("/runs/{id}/adjustments/{adjustmentId}", m.h.deleteAdjustment)
		r.With(runManage).Put("/runs/{id}/recoveries/{loanId}", m.h.setRecovery)
		r.With(runManage).Post("/runs/{id}/payslips/{payslipId}/hold", m.h.holdPayslip(true))
		r.With(runManage).Post("/runs/{id}/payslips/{payslipId}/release", m.h.holdPayslip(false))
		r.With(runManage).Put("/runs/{id}/payslips/{payslipId}/pay-mode", m.h.setPayMode)
		r.With(runManage).Post("/runs/{id}/payslips/{payslipId}/payments", m.h.paySlip)
		r.With(runManage).Post("/runs/{id}/email", m.h.emailPayslips)

		loanView := auth.Require(httpx.Error, permLoanManage, permSalaryView, permSalaryManage)
		loanManage := auth.Require(httpx.Error, permLoanManage)
		r.With(loanView).Get("/loans", m.h.loans)
		r.With(loanManage).Post("/loans", m.h.createLoan)
		r.With(loanView).Get("/loans/{id}", m.h.getLoan)
		r.With(loanManage).Post("/loans/{id}/cancel", m.h.cancelLoan)
		r.With(anyPay).Get("/tax-slabs", m.h.taxSlabs)
		r.With(setup).Put("/tax-slabs", m.h.setTaxSlabs)
		r.With(anyPay).Get("/schemes", m.h.schemes)
		r.With(setup).Post("/schemes", m.h.saveScheme)
		r.With(setup).Put("/schemes/{id}", m.h.saveScheme)
		r.With(setup).Delete("/schemes/{id}", m.h.deleteScheme)
		r.With(anyPay).Get("/schemes/{id}/members", m.h.schemeMembers)
		r.With(setup).Put("/schemes/{id}/members", m.h.setSchemeMembers)
		reports := auth.Require(httpx.Error, permSalaryView, permSalaryManage, permRunView, permRunManage, permRunApprove)
		r.With(reports).Get("/schemes/{id}/contributions", m.h.contributions(false))
		r.With(reports).Get("/schemes/{id}/contributions.csv", m.h.contributions(true))
		r.With(anyPay).Get("/attendance-rules", m.h.attendanceRules)
		r.With(setup).Put("/attendance-rules", m.h.setAttendanceRules)
		r.With(anyPay).Get("/payslip-options", m.h.payslipOptions)
		r.With(setup).Put("/payslip-options", m.h.setPayslipOptions)
		incView := auth.Require(httpx.Error, permSalaryView, permSalaryManage)
		incManage := auth.Require(httpx.Error, permSalaryManage)
		r.With(incView).Get("/increments", m.h.increments)
		r.With(incManage).Post("/increments/preview", m.h.previewIncrement)
		r.With(incManage).Post("/increments", m.h.applyIncrement)
		claimView := auth.Require(httpx.Error, permClaimManage, permClaimApprove)
		r.With(claimView).Get("/claims", m.h.claims)
		r.With(claimView).Get("/claims/{id}", m.h.getClaim(false))
		r.With(claimView).Get("/claims/{id}/receipts/{fileId}", m.h.receipt(false))
		r.With(auth.Require(httpx.Error, permClaimApprove)).Post("/claims/{id}/decide", m.h.decideClaim)
		r.With(auth.Require(httpx.Error, permClaimManage)).Post("/claims/{id}/pay", m.h.payClaim)
		r.With(view).Get("/employees/{id}/tax-certificate", m.h.taxCertificate(false, false))
		r.With(view).Get("/employees/{id}/tax-certificate/pdf", m.h.taxCertificate(false, true))
	})
	own := auth.Require(httpx.Error, permPayslipOwn)
	r.With(own).Get("/my/payslips", m.h.myPayslips)
	r.With(own).Get("/my/payslips/{id}", m.h.myPayslip)
	r.With(own).Get("/my/payslips/{id}/pdf", m.h.myPayslipPDF)
	r.With(own).Get("/my/loans", m.h.myLoans)
	r.With(own).Get("/my/tax-certificate", m.h.taxCertificate(true, false))
	r.With(own).Get("/my/tax-certificate/pdf", m.h.taxCertificate(true, true))
	claimOwn := auth.Require(httpx.Error, permClaimOwn)
	r.With(claimOwn).Get("/my/claims", m.h.myClaims)
	r.With(claimOwn).Post("/my/claims", m.h.submitClaim)
	r.With(claimOwn).Post("/my/claims/receipts", m.h.receiptUpload)
	r.With(claimOwn).Get("/my/claims/{id}", m.h.getClaim(true))
	r.With(claimOwn).Post("/my/claims/{id}/withdraw", m.h.withdrawClaim)
	r.With(claimOwn).Get("/my/claims/{id}/receipts/{fileId}", m.h.receipt(true))
}
