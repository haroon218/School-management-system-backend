package admissions

import (
	"net/http"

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

func urlID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

func optQuery(r *http.Request, key string) *string {
	if v := r.URL.Query().Get(key); v != "" {
		return &v
	}
	return nil
}

func optQueryID(r *http.Request, key string) (*uuid.UUID, error) {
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

func queryIDs(r *http.Request, keys ...string) ([]*uuid.UUID, error) {
	out := make([]*uuid.UUID, len(keys))
	for i, k := range keys {
		id, err := optQueryID(r, k)
		if err != nil {
			return nil, err
		}
		out[i] = id
	}
	return out, nil
}

func branchParam(r *http.Request) (uuid.UUID, error) {
	id, err := optQueryID(r, "branch_id")
	if err != nil {
		return uuid.Nil, err
	}
	if id == nil {
		return uuid.Nil, apperr.BadRequest("branch_required", "branch_id is required.")
	}
	return *id, nil
}

// withID decodes the body into a T and runs fn on the URL's id.
func withID[T, O any](what string, fn func(*http.Request, *auth.Principal, uuid.UUID, T, audit.Meta) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, what)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var in T
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := fn(r, auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

// ── Enquiries ──

func (h *handler) listEnquiries(w http.ResponseWriter, r *http.Request) {
	ids, err := queryIDs(r, "branch_id", "class_id", "assigned_to")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := EnquiryFilter{BranchID: ids[0], ClassID: ids[1], AssignedTo: ids[2], Status: optQuery(r, "status"),
		Source: optQuery(r, "source"), Q: optQuery(r, "q"), Due: r.URL.Query().Get("due") == "true"}
	items, meta, err := h.svc.ListEnquiries(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) createEnquiry(w http.ResponseWriter, r *http.Request) {
	var in enquiryRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateEnquiry(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) getEnquiry(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Enquiry")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetEnquiry(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteEnquiry(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Enquiry")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteEnquiry(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) addFollowup(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Enquiry")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in followupRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddFollowup(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

// ── Applications ──

func (h *handler) listApplications(w http.ResponseWriter, r *http.Request) {
	ids, err := queryIDs(r, "branch_id", "academic_year_id", "class_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := ApplicationFilter{BranchID: ids[0], AcademicYearID: ids[1], ClassID: ids[2], Status: optQuery(r, "status"),
		Source: optQuery(r, "source"), Q: optQuery(r, "q")}
	items, meta, err := h.svc.ListApplications(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) createApplication(w http.ResponseWriter, r *http.Request) {
	var in applicationRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateApplication(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) getApplication(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Application")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetApplication(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) sections(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Application")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Sections(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

// ── Branch views ──

func (h *handler) seats(w http.ResponseWriter, r *http.Request) {
	branch, err := branchParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := optQueryID(r, "academic_year_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Seats(r.Context(), auth.MustPrincipal(r.Context()), branch, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) summary(w http.ResponseWriter, r *http.Request) {
	branch, err := branchParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := optQueryID(r, "academic_year_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Summary(r.Context(), auth.MustPrincipal(r.Context()), branch, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) lookups(w http.ResponseWriter, r *http.Request) {
	branch, err := branchParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Lookups(r.Context(), auth.MustPrincipal(r.Context()), branch)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) getForm(w http.ResponseWriter, r *http.Request) {
	branch, err := branchParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetForm(r.Context(), auth.MustPrincipal(r.Context()), branch)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveForm(w http.ResponseWriter, r *http.Request) {
	branch, err := branchParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in formRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveForm(r.Context(), auth.MustPrincipal(r.Context()), branch, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

// ── Public ──

func (h *handler) publicForm(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.PublicForm(r.Context(), chi.URLParam(r, "school"), chi.URLParam(r, "branch"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) publicApply(w http.ResponseWriter, r *http.Request) {
	var in applicationRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PublicApply(r.Context(), chi.URLParam(r, "school"), chi.URLParam(r, "branch"), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) listDocuments(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Application")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ListDocuments(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) addDocument(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Application")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in documentRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddDocument(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) removeDocument(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Application")
	var doc uuid.UUID
	if err == nil {
		if doc, err = uuid.Parse(chi.URLParam(r, "docId")); err != nil {
			err = errDocument
		}
	}
	if err == nil {
		err = h.svc.RemoveDocument(r.Context(), auth.MustPrincipal(r.Context()), id, doc, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) publicUpload(w http.ResponseWriter, r *http.Request) {
	var in publicUploadRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.PublicUploadDocument(r.Context(), chi.URLParam(r, "school"), chi.URLParam(r, "branch"), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}
