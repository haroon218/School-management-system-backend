package welfare

import (
	"net/http"
	"time"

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

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudent)
	var out Health
	if err == nil {
		out, err = h.svc.Health(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveProfile(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudent)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in profileRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveProfile(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) alert(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudent)
	var out Alert
	if err == nil {
		out, err = h.svc.Alert(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) alerts(w http.ResponseWriter, r *http.Request) {
	class, err := queryUUID(r, "class_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	section, err := queryUUID(r, "section_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Alerts(r.Context(), auth.MustPrincipal(r.Context()), class, section, r.URL.Query().Get("q"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) addVaccination(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudent)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in vaccinationRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddVaccination(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) deleteVaccination(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errVaccination)
	if err == nil {
		err = h.svc.DeleteVaccination(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) visits(w http.ResponseWriter, r *http.Request) {
	f := VisitFilter{Outcome: r.URL.Query().Get("outcome"), Q: r.URL.Query().Get("q")}
	var err error
	if f.StudentID, err = queryUUID(r, "student_id"); err != nil {
		httpx.Error(w, r, err)
		return
	}
	if v := r.URL.Query().Get("date"); v != "" {
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_date", "date must be a date (YYYY-MM-DD)."))
			return
		}
		f.Date = &d
	}
	out, err := h.svc.Visits(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) recordVisit(w http.ResponseWriter, r *http.Request) {
	var in visitRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.RecordVisit(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateVisit(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errVisit)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in visitRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateVisit(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteVisit(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errVisit)
	if err == nil {
		err = h.svc.DeleteVisit(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) myHealth(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	var out Health
	if err == nil {
		out, err = h.svc.MyHealth(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}
