package learning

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

func urlUUID(r *http.Request, key string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func queryTime(r *http.Request, key string) (*time.Time, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a date and time (RFC 3339).")
	}
	return &t, nil
}

// student is the required ?student_id= of the family endpoints.
func student(r *http.Request) (uuid.UUID, error) {
	id, err := queryUUID(r, "student_id")
	if err != nil {
		return uuid.Nil, err
	}
	if id == nil {
		return uuid.Nil, apperr.BadRequest("student_required", "student_id is required.")
	}
	return *id, nil
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var f Filter
	if err == nil {
		f.BranchID, err = queryUUID(r, "branch_id")
	}
	if err == nil {
		f.SectionID, err = queryUUID(r, "section_id")
	}
	if err == nil {
		f.SubjectID, err = queryUUID(r, "subject_id")
	}
	if err == nil {
		f.From, err = queryTime(r, "due_from")
	}
	if err == nil {
		f.To, err = queryTime(r, "due_to")
	}
	if err == nil {
		switch st := r.URL.Query().Get("status"); st {
		case "", StatusDraft, StatusPublished:
			f.Status = st
		default:
			err = apperr.BadRequest("invalid_status", "status must be draft or published.")
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.List(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var in homeworkRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Create(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var out Homework
	if err == nil {
		out, err = h.svc.Get(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in homeworkRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Update(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) publish(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var out Homework
	if err == nil {
		out, err = h.svc.Publish(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) remove(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	if err == nil {
		err = h.svc.Delete(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) roster(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var out []RosterEntry
	if err == nil {
		out, err = h.svc.Roster(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) review(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = urlUUID(r, "studentID", errStudent)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in reviewRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Review(r.Context(), auth.MustPrincipal(r.Context()), id, studentID, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) file(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var fileID uuid.UUID
	if err == nil {
		fileID, err = urlUUID(r, "fileID", errFile)
	}
	var out Link
	if err == nil {
		out, err = h.svc.File(r.Context(), auth.MustPrincipal(r.Context()), id, fileID)
	}
	reply(w, r, http.StatusOK, out, err)
}

// ── Families ──

func (h *handler) children(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Children(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myList(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.MyList(r.Context(), auth.MustPrincipal(r.Context()), studentID, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) myGet(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	var out MyHomework
	if err == nil {
		out, err = h.svc.MyGet(r.Context(), auth.MustPrincipal(r.Context()), id, studentID)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myUpload(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in uploadRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.MyUpload(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) mySubmit(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in submitRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.MySubmit(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myFile(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errHomework)
	var studentID, fileID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	if err == nil {
		fileID, err = urlUUID(r, "fileID", errFile)
	}
	var out Link
	if err == nil {
		out, err = h.svc.MyFile(r.Context(), auth.MustPrincipal(r.Context()), id, studentID, fileID)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) targets(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Targets(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}
