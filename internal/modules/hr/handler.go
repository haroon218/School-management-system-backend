package hr

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound("Employee")
	}
	return id, nil
}

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	q := r.URL.Query()
	f := EmployeeFilter{Q: q.Get("q"), Status: q.Get("status")}
	if f.Status != "" && f.Status != "active" && f.Status != "on_leave" && f.Status != "resigned" && f.Status != "terminated" {
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "status must be active, on_leave, resigned or terminated."))
		return
	}
	if v := q.Get("is_teaching"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_is_teaching", "is_teaching must be true or false."))
			return
		}
		f.IsTeaching = &b
	}
	for key, dst := range map[string]**uuid.UUID{"branch_id": &f.BranchID, "department_id": &f.DepartmentID, "designation_id": &f.DesigID} {
		if *dst, err = queryUUID(r, key); err != nil {
			httpx.Error(w, r, err)
			return
		}
	}
	items, meta, err := h.svc.ListEmployees(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	var out EmployeeResponse
	if err == nil {
		out, err = h.svc.GetEmployee(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var req employeeRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateEmployee(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req employeePatch
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateEmployee(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) inviteLogin(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req loginRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.InviteLogin(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) setStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req statusRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetStatus(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
