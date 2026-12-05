package activities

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

type handler struct{ svc *Service }

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func pathUUID(r *http.Request, name string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, name))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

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

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	f := Filter{Type: qs.Get("type"), Q: strings.TrimSpace(qs.Get("q")), IncludeArchived: qs.Get("include_archived") == "true",
		Mine: qs.Get("mine") == "true"}
	var err error
	f.YearID, err = queryUUID(r, "academic_year_id")
	var out []Activity
	if err == nil {
		out, err = h.svc.List(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errActivity)
	var out Activity
	if err == nil {
		out, err = h.svc.Get(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var in activityRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Create(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errActivity)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in activityRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Update(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setArchived(archived bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := pathUUID(r, "id", errActivity)
		var out Activity
		if err == nil {
			out, err = h.svc.SetArchived(r.Context(), auth.MustPrincipal(r.Context()), id, archived, audit.MetaFrom(r))
		}
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errActivity)
	if err == nil {
		err = h.svc.Delete(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) members(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errActivity)
	var out []Member
	if err == nil {
		out, err = h.svc.Members(r.Context(), auth.MustPrincipal(r.Context()), id, r.URL.Query().Get("include_former") == "true")
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) join(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errActivity)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in joinRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Join(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) setRole(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errMember)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in roleRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	noContent(w, r, h.svc.SetRole(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r)))
}

func (h *handler) leave(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errMember)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in leaveRequest
	if r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	noContent(w, r, h.svc.Leave(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r)))
}

func (h *handler) removeMember(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errMember)
	if err == nil {
		err = h.svc.RemoveMember(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) studentActivities(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudentNotFound)
	var out []Membership
	if err == nil {
		out, err = h.svc.StudentActivities(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myActivities(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	var out []Membership
	if err == nil {
		out, err = h.svc.MyActivities(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}
