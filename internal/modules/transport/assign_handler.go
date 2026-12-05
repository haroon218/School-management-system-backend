package transport

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func queryUUID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a UUID.")
	}
	return &id, nil
}

func queryDate(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a date (YYYY-MM-DD).")
	}
	return &t, nil
}

func (h *handler) assignments(w http.ResponseWriter, r *http.Request) {
	var f AssignmentFilter
	var err error
	if f.YearID, err = queryUUID(r, "academic_year_id"); err == nil {
		if f.RouteID, err = queryUUID(r, "route_id"); err == nil {
			if f.StudentID, err = queryUUID(r, "student_id"); err == nil {
				f.ActiveOn, err = queryDate(r, "active_on")
			}
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Assignments(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) assign(w http.ResponseWriter, r *http.Request) {
	var in assignRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Assign(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) endAssignment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errAssignment, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in endRequest, m audit.Meta) (Assignment, error) {
		return h.svc.End(r.Context(), p, id, in, m)
	})
}

func (h *handler) changeAssignment(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errAssignment, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in changeRequest, m audit.Meta) (Assignment, error) {
		return h.svc.Change(r.Context(), p, id, in, m)
	})
}

func (h *handler) unassign(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errAssignment)
	if err == nil {
		err = h.svc.Unassign(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) boarding(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errRoute)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	dir := r.URL.Query().Get("direction")
	if dir == "" {
		dir = "pickup"
	}
	if dir != "pickup" && dir != "drop" {
		httpx.Error(w, r, apperr.BadRequest("invalid_direction", "direction must be pickup or drop."))
		return
	}
	on, err := queryDate(r, "date")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Boarding(r.Context(), auth.MustPrincipal(r.Context()), id, on, dir)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) markBoarding(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errRoute, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in boardingRequest, m audit.Meta) (Boarding, error) {
		return h.svc.MarkBoarding(r.Context(), p, id, in, m)
	})
}

func (h *handler) myTransport(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("invalid_student_id", "student_id is required.")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyTransport(r.Context(), auth.MustPrincipal(r.Context()), *id)
	reply(w, r, http.StatusOK, out, err)
}
