// Package files handles uploads and downloads (M24) through pre-signed storage URLs.
package files

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/deps"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// Module wires the Files module.
type Module struct {
	Service *Service
}

// New builds the module.
func New(d deps.Deps) *Module {
	return &Module{Service: &Service{db: d.DB, clock: d.Clock, store: d.Storage}}
}

// PublicRoutes: none.
func (m *Module) PublicRoutes(chi.Router) {}

// Routes mounts /files. Route guards are any-of; the service checks the owner type's own permission.
func (m *Module) Routes(r chi.Router) {
	upload := auth.Require(httpx.Error, permsOf(uploadPerm)...)
	view := auth.Require(httpx.Error, permsOf(viewPerm, uploadPerm)...)
	r.Route("/files", func(r chi.Router) {
		r.With(upload).Post("/uploads", m.createUpload)
		r.With(upload).Post("/{id}/complete", withID(m.Service.Complete))
		r.With(view).Get("/{id}", withID(m.Service.Get))
		r.With(upload).Delete("/{id}", m.del)
	})
}

func (m *Module) createUpload(w http.ResponseWriter, r *http.Request) {
	var in uploadRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := m.Service.CreateUpload(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

// withID parses {id} and responds 200 with fn(id).
func withID[T any](fn func(context.Context, *auth.Principal, uuid.UUID, audit.Meta) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			httpx.Error(w, r, apperr.NotFound("File"))
			return
		}
		out, err := fn(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, out)
	}
}

func (m *Module) del(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, r, apperr.NotFound("File"))
		return
	}
	if _, err := m.Service.Delete(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)); err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
