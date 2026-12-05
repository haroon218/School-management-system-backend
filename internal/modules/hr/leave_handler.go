package hr

import (
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func leaveID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, errLeaveRequest
	}
	return id, nil
}

func yearParam(r *http.Request) (int16, error) {
	s := r.URL.Query().Get("year")
	if s == "" {
		return 0, nil
	}
	y, err := strconv.Atoi(s)
	if err != nil || y < 2000 || y > 2100 {
		return 0, apperr.BadRequest("invalid_year", "year must be between 2000 and 2100.")
	}
	return int16(y), nil //nolint:gosec // checked
}

func dateParam(r *http.Request, key string) (*time.Time, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a date (YYYY-MM-DD).")
	}
	return &d, nil
}

func (h *handler) leaveTypes(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.LeaveTypes(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveLeaveType(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	if s := chi.URLParam(r, "id"); s != "" {
		v, err := uuid.Parse(s)
		if err != nil {
			httpx.Error(w, r, errLeaveType)
			return
		}
		id = &v
	}
	var in leaveTypeRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveLeaveType(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	code := http.StatusOK
	if id == nil {
		code = http.StatusCreated
	}
	reply(w, r, code, out, err)
}

func (h *handler) balances(w http.ResponseWriter, r *http.Request) {
	emp, err := queryUUID(r, "employee_id")
	if err == nil && emp == nil {
		err = apperr.BadRequest("employee_id_required", "employee_id is required.")
	}
	var year int16
	if err == nil {
		year, err = yearParam(r)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Balances(r.Context(), auth.MustPrincipal(r.Context()), *emp, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setBalance(w http.ResponseWriter, r *http.Request) {
	var in balanceRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetBalance(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

var leaveStatuses = []string{"pending", "approved", "rejected", "cancelled"}

func (h *handler) leaveRequests(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	f := LeaveFilter{Status: r.URL.Query().Get("status")}
	if err == nil && f.Status != "" && !slices.Contains(leaveStatuses, f.Status) {
		err = apperr.BadRequest("invalid_status", "status must be pending, approved, rejected or cancelled.")
	}
	if err == nil {
		f.EmployeeID, err = queryUUID(r, "employee_id")
	}
	if err == nil {
		f.BranchID, err = queryUUID(r, "branch_id")
	}
	if err == nil {
		f.From, err = dateParam(r, "from")
	}
	if err == nil {
		f.To, err = dateParam(r, "to")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	items, meta, err := h.svc.ListRequests(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) applyFor(w http.ResponseWriter, r *http.Request) {
	var in leaveRequestInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ApplyFor(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) applyForMe(w http.ResponseWriter, r *http.Request) {
	var in leaveRequestInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ApplyForMe(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) myLeave(w http.ResponseWriter, r *http.Request) {
	year, err := yearParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyLeave(r.Context(), auth.MustPrincipal(r.Context()), year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) leaveRequest(w http.ResponseWriter, r *http.Request) {
	id, err := leaveID(r)
	var out LeaveRequest
	if err == nil {
		out, err = h.svc.GetRequest(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) decideLeave(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := leaveID(r)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var in decisionInput // the note is optional, so is the body
		if r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.Decide(r.Context(), auth.MustPrincipal(r.Context()), id, approve, in, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) cancelLeave(w http.ResponseWriter, r *http.Request) {
	id, err := leaveID(r)
	var out LeaveRequest
	if err == nil {
		out, err = h.svc.Cancel(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}
