package library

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

func urlUUID(r *http.Request, key string, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, key))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

func (h *handler) books(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	f := Filter{Q: r.URL.Query().Get("q"), Category: r.URL.Query().Get("category")}
	if err == nil {
		if v := r.URL.Query().Get("branch_id"); v != "" {
			id, perr := uuid.Parse(v)
			if perr != nil {
				err = apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID.")
			}
			f.BranchID = &id
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Books(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) categories(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Categories(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) book(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errBook)
	var out Book
	if err == nil {
		out, err = h.svc.Book(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createBook(w http.ResponseWriter, r *http.Request) {
	var in bookRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateBook(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateBook(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errBook)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in bookRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateBook(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteBook(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errBook)
	if err == nil {
		err = h.svc.DeleteBook(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) addCopies(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errBook)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in copiesRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddCopies(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateCopy(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errCopy)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in copyRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateCopy(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) lookup(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Lookup(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("code"))
	reply(w, r, http.StatusOK, out, err)
}
