package accounts

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Handlers for 3.9: statements, budgets and bank reconciliation.

func (h *handler) profitLoss(w http.ResponseWriter, r *http.Request) {
	f, err := period(r)
	var out ProfitLoss
	if err == nil {
		out, err = h.svc.ProfitLoss(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) balanceSheet(w http.ResponseWriter, r *http.Request) {
	asOf, err := queryDate(r, "as_of")
	var branch *uuid.UUID
	if err == nil {
		branch, err = queryUUID(r, "branch_id")
	}
	var out BalanceSheet
	if err == nil {
		out, err = h.svc.BalanceSheet(r.Context(), auth.MustPrincipal(r.Context()), asOf, branch)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) cashFlow(w http.ResponseWriter, r *http.Request) {
	f, err := period(r)
	var out CashFlow
	if err == nil {
		out, err = h.svc.CashFlow(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) dayBook(w http.ResponseWriter, r *http.Request) {
	f, err := period(r)
	var out DayBook
	if err == nil {
		out, err = h.svc.DayBook(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) budgets(w http.ResponseWriter, r *http.Request) {
	fy, err := queryUUID(r, "fiscal_year_id")
	var out []Budget
	if err == nil {
		out, err = h.svc.Budgets(r.Context(), auth.MustPrincipal(r.Context()), fy)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) budget(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBudget)
	var out BudgetDetail
	if err == nil {
		out, err = h.svc.Budget(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveBudget(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	code := http.StatusCreated
	if r.Method == http.MethodPut {
		v, err := urlID(r, errBudget)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		id, code = &v, http.StatusOK
	}
	var in budgetRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveBudget(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, code, out, err)
}

func (h *handler) deleteBudget(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBudget)
	if err == nil {
		err = h.svc.DeleteBudget(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) budgetVariance(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBudget)
	var out Variance
	if err == nil {
		to, err2 := queryDate(r, "to")
		err = err2
		if err == nil {
			out, err = h.svc.BudgetVariance(r.Context(), auth.MustPrincipal(r.Context()), id, to)
		}
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reconciliations(w http.ResponseWriter, r *http.Request) {
	acct, err := queryUUID(r, "account_id")
	var out []Reconciliation
	if err == nil {
		out, err = h.svc.Reconciliations(r.Context(), auth.MustPrincipal(r.Context()), acct)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errReconciliation)
	var out ReconciliationDetail
	if err == nil {
		out, err = h.svc.Reconciliation(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) startReconciliation(w http.ResponseWriter, r *http.Request) {
	var in reconRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.StartReconciliation(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateReconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errReconciliation)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in reconRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateReconciliation(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) tickReconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errReconciliation)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in reconItemsRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.TickReconciliation(r.Context(), auth.MustPrincipal(r.Context()), id, in)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) completeReconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errReconciliation)
	var out ReconciliationDetail
	if err == nil {
		out, err = h.svc.CompleteReconciliation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteReconciliation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errReconciliation)
	if err == nil {
		err = h.svc.DeleteReconciliation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
