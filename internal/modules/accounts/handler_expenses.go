package accounts

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Handlers for 3.8: bank and cash accounts, vendors, bills and other income.

func (h *handler) moneyAccounts(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	var out []MoneyAccount
	if err == nil {
		out, err = h.svc.MoneyAccounts(r.Context(), auth.MustPrincipal(r.Context()), branch)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveMoneyAccount(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	code := http.StatusCreated
	if r.Method == http.MethodPut {
		v, err := urlID(r, errAccount)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		id, code = &v, http.StatusOK
	}
	var in moneyRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveMoneyAccount(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, code, out, err)
}

func (h *handler) vendors(w http.ResponseWriter, r *http.Request) {
	var active *bool
	switch r.URL.Query().Get("active") {
	case "true":
		active = ptr(true)
	case "false":
		active = ptr(false)
	}
	out, err := h.svc.Vendors(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("q"), active)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveVendor(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	code := http.StatusCreated
	if r.Method == http.MethodPut {
		v, err := urlID(r, errVendor)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		id, code = &v, http.StatusOK
	}
	var in vendorRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveVendor(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, code, out, err)
}

var billStatuses = map[string]bool{"draft": true, "pending": true, "approved": true, "rejected": true, "void": true}

func (h *handler) bills(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	q := r.URL.Query()
	f := BillFilter{Status: q.Get("status"), Unpaid: q.Get("unpaid") == "true", Q: strings.TrimSpace(q.Get("q"))}
	if f.Status != "" && !billStatuses[f.Status] {
		err = apperr.BadRequest("invalid_status", "Unknown bill status.")
	}
	if err == nil {
		f.BranchID, err = queryUUID(r, "branch_id")
	}
	if err == nil {
		f.VendorID, err = queryUUID(r, "vendor_id")
	}
	if err == nil {
		f.From, err = queryDate(r, "from")
	}
	if err == nil {
		f.To, err = queryDate(r, "to")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Bills(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) bill(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBill)
	var out Bill
	if err == nil {
		out, err = h.svc.Bill(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createBill(w http.ResponseWriter, r *http.Request) {
	var in billRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateBill(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateBill(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBill)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in billRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateBill(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteBill(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBill)
	if err == nil {
		err = h.svc.DeleteBill(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) billTransition(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, errBill)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var reason string
		if action == "reject" {
			var in rejectRequest
			if !httpx.DecodeAndValidate(w, r, &in) {
				return
			}
			if reason = strings.TrimSpace(in.Reason); reason == "" {
				httpx.Error(w, r, fieldErr("reason", "required", "Say why it's rejected."))
				return
			}
		}
		out, err := h.svc.BillTransition(r.Context(), auth.MustPrincipal(r.Context()), id, action, reason, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) payBill(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBill)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in paymentRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PayBill(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) voidBillPayment(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errBill)
	var pid uuid.UUID
	if err == nil {
		pid, err = uuid.Parse(chi.URLParam(r, "paymentID"))
		if err != nil {
			err = errPayment
		}
	}
	var out Bill
	if err == nil {
		out, err = h.svc.VoidBillPayment(r.Context(), auth.MustPrincipal(r.Context()), id, pid, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) incomes(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := IncomeFilter{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	f.BranchID, err = queryUUID(r, "branch_id")
	if err == nil {
		f.AccountID, err = queryUUID(r, "account_id")
	}
	if err == nil {
		f.From, err = queryDate(r, "from")
	}
	if err == nil {
		f.To, err = queryDate(r, "to")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Incomes(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) createIncome(w http.ResponseWriter, r *http.Request) {
	var in incomeRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateIncome(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) voidIncome(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errIncome)
	var out Income
	if err == nil {
		out, err = h.svc.VoidIncome(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}
