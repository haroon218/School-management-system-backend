package documents

import (
	"mime"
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

// body decodes a T and runs fn.
func body[T, O any](code int, fn func(*http.Request, *auth.Principal, T, audit.Meta) (O, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in T
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := fn(r, auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
		reply(w, r, code, out, err)
	}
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

func sendPDF(w http.ResponseWriter, r *http.Request, b []byte, name string, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (h *handler) variables(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]any{"items": Variables})
}

func (h *handler) listTemplates(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListTemplates(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("all") == "true")
	reply(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

func (h *handler) getTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Template")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetTemplate(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Template")
	if err == nil {
		err = h.svc.DeleteTemplate(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) starters(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.InstallStarters(r.Context(), auth.MustPrincipal(r.Context()), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

func (h *handler) listIssued(w http.ResponseWriter, r *http.Request) {
	branch, err := optQueryID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	student, err := optQueryID(r, "student_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := IssuedFilter{BranchID: branch, StudentID: student, Type: optQuery(r, "type"), State: optQuery(r, "state"), Q: optQuery(r, "q")}
	items, meta, err := h.svc.ListIssued(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) getIssued(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Certificate")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetIssued(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) pdf(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "Certificate")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.PDF(r.Context(), auth.MustPrincipal(r.Context()), id)
	sendPDF(w, r, b, name, err)
}

func (h *handler) bulkPDF(w http.ResponseWriter, r *http.Request) {
	var in bulkRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	b, name, err := h.svc.BulkPDF(r.Context(), auth.MustPrincipal(r.Context()), in)
	sendPDF(w, r, b, name, err)
}

func (h *handler) verify(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Verify(r.Context(), chi.URLParam(r, "school"), chi.URLParam(r, "code"))
	reply(w, r, http.StatusOK, out, err)
}
