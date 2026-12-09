package payroll

import (
	"io"
	"mime"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func sendFile(w http.ResponseWriter, r *http.Request, b []byte, name, ctype string, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (h *handler) runs(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	year := h.svc.clock.Now().Year()
	if v := q.Get("year"); v != "" {
		y, err := strconv.Atoi(v)
		if err != nil || y < 2000 || y > 2100 {
			httpx.Error(w, r, apperr.BadRequest("invalid_year", "year must be a four-digit year."))
			return
		}
		year = y
	}
	var branchID *uuid.UUID
	if v := q.Get("branch_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID."))
			return
		}
		branchID = &id
	}
	out, err := h.svc.Runs(r.Context(), auth.MustPrincipal(r.Context()), year, branchID)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createRun(w http.ResponseWriter, r *http.Request) {
	var in runRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateRun(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) getRun(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var out Run
	if err == nil {
		out, err = h.svc.Run(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) recompute(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var out Run
	if err == nil {
		out, err = h.svc.Recompute(r.Context(), auth.MustPrincipal(r.Context()), *id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) transition(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", errRun)
		var out Run
		if err == nil {
			out, err = h.svc.Transition(r.Context(), auth.MustPrincipal(r.Context()), *id, action, audit.MetaFrom(r))
		}
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) pay(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in payRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.MarkPaid(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteRun(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err == nil {
		err = h.svc.DeleteRun(r.Context(), auth.MustPrincipal(r.Context()), *id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) runPayslip(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var pid *uuid.UUID
	if err == nil {
		pid, err = urlID(r, "payslipId", errPayslip)
	}
	var out Payslip
	if err == nil {
		out, err = h.svc.RunPayslip(r.Context(), auth.MustPrincipal(r.Context()), *id, *pid)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) runPayslipPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var pid *uuid.UUID
	if err == nil {
		pid, err = urlID(r, "payslipId", errPayslip)
	}
	var b []byte
	var name string
	if err == nil {
		b, name, err = h.svc.PayslipPDF(r.Context(), auth.MustPrincipal(r.Context()), id, *pid, false)
	}
	sendFile(w, r, b, name, "application/pdf", err)
}

func (h *handler) runPayslipsPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var b []byte
	var name string
	if err == nil {
		b, name, err = h.svc.RunPayslipsPDF(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	sendFile(w, r, b, name, "application/pdf", err)
}

func (h *handler) bankFile(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var b []byte
	var name string
	if err == nil {
		b, name, err = h.svc.BankFile(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	sendFile(w, r, b, name, "text/csv; charset=utf-8", err)
}

func (h *handler) myPayslips(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.MyPayslips(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myPayslip(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errPayslip)
	var out Payslip
	if err == nil {
		out, err = h.svc.MyPayslip(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myPayslipPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errPayslip)
	var b []byte
	var name string
	if err == nil {
		b, name, err = h.svc.PayslipPDF(r.Context(), auth.MustPrincipal(r.Context()), nil, *id, true)
	}
	sendFile(w, r, b, name, "application/pdf", err)
}

func (h *handler) account(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errEmployee)
	var out PayAccount
	if err == nil {
		out, err = h.svc.Account(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setAccount(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errEmployee)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in accountRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetAccount(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

// --- one-time pay (P1, D105) ---

func (h *handler) adjustments(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	var out Adjustments
	if err == nil {
		out, err = h.svc.Adjustments(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

// addAdjustments saves {"items": [...]} (one or many, e.g. after an import), all or none.
func (h *handler) addAdjustments(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in bulkAdjustments
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddAdjustments(r.Context(), auth.MustPrincipal(r.Context()), *id, in.Items, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateAdjustment(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	aid, err := urlID(r, "adjustmentId", errAdjustment)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in AdjustmentInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateAdjustment(r.Context(), auth.MustPrincipal(r.Context()), *id, *aid, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteAdjustment(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	aid, err := urlID(r, "adjustmentId", errAdjustment)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.DeleteAdjustment(r.Context(), auth.MustPrincipal(r.Context()), *id, *aid, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

// importAdjustments reads a CSV or .xlsx body (≤ 2 MB) and returns the items; nothing is saved.
func (h *handler) importAdjustments(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxImportBytes+1))
	if err != nil {
		httpx.Error(w, r, errImportFile)
		return
	}
	out, err := h.svc.ImportAdjustments(r.Context(), auth.MustPrincipal(r.Context()), *id, data)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) adjustmentTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.AdjustmentTemplate(r.Context(), auth.MustPrincipal(r.Context()), *id)
	sendFile(w, r, b, name, "text/csv; charset=utf-8", err)
}

func (h *handler) setRecovery(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	lid, err := urlID(r, "loanId", errLoan)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in recoveryInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetRecovery(r.Context(), auth.MustPrincipal(r.Context()), *id, *lid, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
