package payroll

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

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func urlID(r *http.Request, key string, notFound error) (*uuid.UUID, error) {
	s := chi.URLParam(r, key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, notFound
	}
	return &id, nil
}

func (h *handler) components(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Components(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveComponent(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errComponent)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in componentRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveComponent(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	code := http.StatusOK
	if id == nil {
		code = http.StatusCreated
	}
	reply(w, r, code, out, err)
}

func (h *handler) structures(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Structures(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveStructure(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errStructure)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in structureRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveStructure(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	code := http.StatusOK
	if id == nil {
		code = http.StatusCreated
	}
	reply(w, r, code, out, err)
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := RegisterFilter{Q: q.Get("q")}
	if v := q.Get("branch_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID."))
			return
		}
		f.BranchID = &id
	}
	if v := q.Get("missing"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_missing", "missing must be true or false."))
			return
		}
		f.Missing = b
	}
	out, err := h.svc.Register(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) preview(w http.ResponseWriter, r *http.Request) {
	var in previewRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Preview(r.Context(), auth.MustPrincipal(r.Context()), in)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) salary(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errEmployee)
	var out EmployeeSalary
	if err == nil {
		out, err = h.svc.Salary(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) revise(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errEmployee)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in salaryRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Revise(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) deleteRevision(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errEmployee)
	var rid *uuid.UUID
	if err == nil {
		rid, err = urlID(r, "revisionId", errRevision)
	}
	var out EmployeeSalary
	if err == nil {
		out, err = h.svc.DeleteRevision(r.Context(), auth.MustPrincipal(r.Context()), *id, *rid, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}
