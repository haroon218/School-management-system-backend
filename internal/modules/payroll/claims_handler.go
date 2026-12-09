package payroll

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

var claimStates = map[string]bool{"submitted": true, "approved": true, "in_payroll": true, "paid": true, "rejected": true, "cancelled": true}

func (h *handler) claims(w http.ResponseWriter, r *http.Request) {
	f := ClaimFilter{State: r.URL.Query().Get("state")}
	if f.State != "" && !claimStates[f.State] {
		httpx.Error(w, r, apperr.BadRequest("invalid_state", "Unknown claim state."))
		return
	}
	if v := r.URL.Query().Get("employee_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_employee_id", "employee_id must be a UUID."))
			return
		}
		f.EmployeeID = &id
	}
	out, err := h.svc.Claims(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myClaims(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.MyClaims(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) getClaim(mine bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", errClaim)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		out, err := h.svc.Claim(r.Context(), auth.MustPrincipal(r.Context()), *id, mine)
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) submitClaim(w http.ResponseWriter, r *http.Request) {
	var in claimRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SubmitClaim(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) withdrawClaim(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errClaim)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.WithdrawClaim(r.Context(), auth.MustPrincipal(r.Context()), *id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) receiptUpload(w http.ResponseWriter, r *http.Request) {
	var in receiptUpload
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ReceiptUpload(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) receipt(mine bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", errClaim)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		fid, err := urlID(r, "fileId", errReceipt)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		out, err := h.svc.ReceiptLink(r.Context(), auth.MustPrincipal(r.Context()), *id, *fid, mine)
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) decideClaim(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errClaim)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in claimDecision
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.DecideClaim(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) payClaim(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errClaim)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in claimPayment
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PayClaim(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
