package iam

import (
	"net/http"

	"github.com/google/uuid"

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

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	sess, err := h.svc.Login(r.Context(), LoginInput(req), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, auth.PrepareSession(w, r, sess, h.clock.Now(), h.secureCookie))
}

func (h *handler) refresh(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.refreshToken(w, r)
	if !ok {
		return
	}
	sess, err := h.svc.Refresh(r.Context(), raw, audit.MetaFrom(r))
	if err != nil {
		auth.ClearRefreshCookie(w, h.secureCookie)
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, auth.PrepareSession(w, r, sess, h.clock.Now(), h.secureCookie))
}

func (h *handler) logout(w http.ResponseWriter, r *http.Request) {
	raw, ok := h.refreshToken(w, r)
	if !ok {
		return
	}
	if err := h.svc.Logout(r.Context(), raw); err != nil {
		httpx.Error(w, r, err)
		return
	}
	auth.ClearRefreshCookie(w, h.secureCookie)
	httpx.NoContent(w)
}

func (h *handler) switchTenant(w http.ResponseWriter, r *http.Request) {
	var req switchTenantRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	current := auth.RefreshTokenFromCookie(r)
	if current == "" {
		current = req.RefreshToken
	}
	sess, err := h.svc.SwitchTenant(r.Context(), auth.MustPrincipal(r.Context()), uuid.MustParse(req.TenantID), current, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, auth.PrepareSession(w, r, sess, h.clock.Now(), h.secureCookie))
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	res, err := h.svc.Me(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, res)
}

func (h *handler) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var req forgotPasswordRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	if err := h.svc.ForgotPassword(r.Context(), req.Email); err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted) // same response whether or not the email exists
}

func (h *handler) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req resetPasswordRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	if err := h.svc.ResetPassword(r.Context(), req.Token, req.Password); err != nil {
		httpx.Error(w, r, err)
		return
	}
	auth.ClearRefreshCookie(w, h.secureCookie)
	httpx.NoContent(w)
}

// refreshToken reads the cookie (web) or the JSON body (mobile, `X-Client-Type: mobile`).
func (h *handler) refreshToken(w http.ResponseWriter, r *http.Request) (string, bool) {
	if raw := auth.RefreshTokenFromCookie(r); raw != "" || !auth.IsMobile(r) {
		return raw, true
	}
	var req refreshRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return "", false
	}
	return req.RefreshToken, true
}
