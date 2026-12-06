package platform

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func tenantID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound("tenant")
	}
	return id, nil
}

func reply[T any](w http.ResponseWriter, r *http.Request, v T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (h *handler) analytics(w http.ResponseWriter, r *http.Request) {
	a, err := h.svc.Analytics(r.Context())
	reply(w, r, a, err)
}

func (h *handler) plans(w http.ResponseWriter, r *http.Request) {
	p, err := h.svc.Plans(r.Context())
	reply(w, r, p, err)
}

func (h *handler) listTenants(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ts, err := h.svc.ListTenants(r.Context(), TenantFilter{Q: q.Get("q"), Status: q.Get("status"), Plan: q.Get("plan")})
	reply(w, r, ts, err)
}

func (h *handler) tenant(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.Tenant(r.Context(), id)
	reply(w, r, t, err)
}

func (h *handler) changeStatus(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req StatusRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.ChangeStatus(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	reply(w, r, t, err)
}

func (h *handler) changePlan(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req PlanRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.ChangePlan(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	reply(w, r, t, err)
}

func (h *handler) setModule(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req ModuleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.SetModule(r.Context(), auth.MustPrincipal(r.Context()), id, chi.URLParam(r, "code"), req, audit.MetaFrom(r))
	reply(w, r, t, err)
}

func annID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound("announcement")
	}
	return id, nil
}

func (h *handler) announcements(w http.ResponseWriter, r *http.Request) {
	a, err := h.svc.Announcements(r.Context())
	reply(w, r, a, err)
}

func (h *handler) createAnnouncement(w http.ResponseWriter, r *http.Request) {
	var req AnnouncementRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	a, err := h.svc.CreateAnnouncement(r.Context(), auth.MustPrincipal(r.Context()), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, a)
}

func (h *handler) updateAnnouncement(w http.ResponseWriter, r *http.Request) {
	id, err := annID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req AnnouncementRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	a, err := h.svc.UpdateAnnouncement(r.Context(), id, req)
	reply(w, r, a, err)
}

func (h *handler) archiveAnnouncement(w http.ResponseWriter, r *http.Request) {
	id, err := annID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	a, err := h.svc.ArchiveAnnouncement(r.Context(), id)
	reply(w, r, a, err)
}

func (h *handler) notices(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.Notices(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, n, err)
}

func (h *handler) dismissNotice(w http.ResponseWriter, r *http.Request) {
	id, err := annID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DismissNotice(r.Context(), auth.MustPrincipal(r.Context()), id); err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) members(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	ms, err := h.svc.Members(r.Context(), id)
	reply(w, r, ms, err)
}

func (h *handler) impersonate(w http.ResponseWriter, r *http.Request) {
	id, err := tenantID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req ImpersonateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	c, err := h.svc.StartImpersonation(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, c)
}

func (h *handler) redeem(w http.ResponseWriter, r *http.Request) {
	var req RedeemRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.Redeem(r.Context(), req.Code)
	reply(w, r, t, err)
}

func (h *handler) endImpersonation(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.EndImpersonation(r.Context(), auth.MustPrincipal(r.Context())); err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
