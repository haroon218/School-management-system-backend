package platform

import (
	"net/http"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct {
	svc          *Service
	clock        clock.Clock
	secureCookie bool
}

func (h *handler) signup(w http.ResponseWriter, r *http.Request) {
	var req SignupRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	res, err := h.svc.Signup(r.Context(), req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, SignupResponse{
		TokenResponse: auth.PrepareSession(w, r, res.Session, h.clock.Now(), h.secureCookie),
		Tenant:        TenantRef{ID: res.TenantID.String(), Slug: res.Slug, Name: res.Name},
	})
}

func (h *handler) slugAvailable(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.CheckSlug(r.Context(), r.URL.Query().Get("slug"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}
