package payroll

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func (h *handler) loans(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var empID *uuid.UUID
	if v := q.Get("employee_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_employee_id", "employee_id must be a UUID."))
			return
		}
		empID = &id
	}
	status := q.Get("status")
	switch status {
	case "", "active", "completed", "cancelled":
	default:
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "status must be active, completed or cancelled."))
		return
	}
	out, err := h.svc.Loans(r.Context(), auth.MustPrincipal(r.Context()), empID, status)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createLoan(w http.ResponseWriter, r *http.Request) {
	var in loanRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateLoan(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) getLoan(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errLoan)
	var out Loan
	if err == nil {
		out, err = h.svc.Loan(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) cancelLoan(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errLoan)
	var out Loan
	if err == nil {
		out, err = h.svc.CancelLoan(r.Context(), auth.MustPrincipal(r.Context()), *id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myLoans(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.MyLoans(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

// fiscalYearParam reads ?fiscal_year= (0 = current).
func fiscalYearParam(r *http.Request) (int, error) {
	v := r.URL.Query().Get("fiscal_year")
	if v == "" {
		return 0, nil
	}
	y, err := strconv.Atoi(v)
	if err != nil || y < 2000 || y > 2100 {
		return 0, apperr.BadRequest("invalid_fiscal_year", "fiscal_year must be a four-digit year.")
	}
	return y, nil
}

func (h *handler) taxSlabs(w http.ResponseWriter, r *http.Request) {
	y, err := fiscalYearParam(r)
	var out TaxTable
	if err == nil {
		out, err = h.svc.TaxSlabs(r.Context(), auth.MustPrincipal(r.Context()), y)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setTaxSlabs(w http.ResponseWriter, r *http.Request) {
	var in taxTableRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetTaxSlabs(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) taxCertificate(own, asPDF bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var empID *uuid.UUID
		y, err := fiscalYearParam(r)
		if err == nil && !own {
			empID, err = urlID(r, "id", errEmployee)
		}
		if asPDF {
			var b []byte
			var name string
			if err == nil {
				b, name, err = h.svc.TaxCertificatePDF(r.Context(), auth.MustPrincipal(r.Context()), empID, y)
			}
			sendFile(w, r, b, name, "application/pdf", err)
			return
		}
		var out TaxCertificate
		if err == nil {
			out, err = h.svc.TaxCertificate(r.Context(), auth.MustPrincipal(r.Context()), empID, y)
		}
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) attendanceRules(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.AttendanceRules(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setAttendanceRules(w http.ResponseWriter, r *http.Request) {
	var in attendanceRulesRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetAttendanceRules(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
