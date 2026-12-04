package iam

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

func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound("Resource")
	}
	return id, nil
}

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func queryTime(r *http.Request, key string) (*time.Time, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		if t, err = time.Parse(time.DateOnly, s); err != nil {
			return nil, apperr.BadRequest("invalid_"+key, key+" must be RFC 3339 or YYYY-MM-DD.")
		}
	}
	return &t, nil
}

// ── Users ────────────────────────────────────────────────────────────────

func (h *handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	roleID, err := queryUUID(r, "role_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	q := r.URL.Query()
	status, userType := q.Get("status"), q.Get("user_type")
	if status != "" && status != "invited" && status != "active" && status != "suspended" {
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "status must be invited, active or suspended."))
		return
	}
	if userType != "" && userType != "owner" && userType != "staff" && userType != "guardian" && userType != "student" {
		httpx.Error(w, r, apperr.BadRequest("invalid_user_type", "user_type must be owner, staff, guardian or student."))
		return
	}
	items, meta, err := h.svc.ListMembers(r.Context(), auth.MustPrincipal(r.Context()),
		MemberFilter{Q: q.Get("q"), Status: status, UserType: userType, RoleID: roleID}, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

func (h *handler) getUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	m, err := h.svc.GetMember(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, m)
}

func (h *handler) inviteUser(w http.ResponseWriter, r *http.Request) {
	var req inviteRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	m, err := h.svc.Invite(r.Context(), auth.MustPrincipal(r.Context()), InviteInput{
		FullName: req.FullName, Email: req.Email, Phone: req.Phone, UserType: req.UserType, Roles: toAssignments(req.Roles),
	}, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, m)
}

func (h *handler) resendInvite(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = h.svc.ResendInvite(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *handler) cancelInvite(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = h.svc.CancelInvite(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) setUserRoles(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req setRolesRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	m, err := h.svc.SetMemberRoles(r.Context(), auth.MustPrincipal(r.Context()), id, toAssignments(req.Roles), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, m)
}

func (h *handler) setUserStatus(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req setStatusRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	m, err := h.svc.SetMemberStatus(r.Context(), auth.MustPrincipal(r.Context()), id, req.Status, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, m)
}

// ── Roles ────────────────────────────────────────────────────────────────

func (h *handler) listPermissions(w http.ResponseWriter, _ *http.Request) {
	httpx.JSON(w, http.StatusOK, PermissionCatalog())
}

func (h *handler) listRoles(w http.ResponseWriter, r *http.Request) {
	roles, err := h.svc.ListRoles(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, roles)
}

func (h *handler) getRole(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	role, err := h.svc.GetRole(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, role)
}

func (h *handler) createRole(w http.ResponseWriter, r *http.Request) {
	var req roleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	role, err := h.svc.CreateRole(r.Context(), auth.MustPrincipal(r.Context()), req.Name, req.Description, req.Permissions, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, role)
}

func (h *handler) updateRole(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req roleUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	role, err := h.svc.UpdateRole(r.Context(), auth.MustPrincipal(r.Context()), id,
		RoleInput(req), audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, role)
}

func (h *handler) deleteRole(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err == nil {
		err = h.svc.DeleteRole(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

// ── Audit log ────────────────────────────────────────────────────────────

func (h *handler) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := AuditFilter{EntityType: r.URL.Query().Get("entity_type"), Action: r.URL.Query().Get("action")}
	for _, step := range []func() error{
		func() (err error) { f.EntityID, err = queryUUID(r, "entity_id"); return },
		func() (err error) { f.ActorID, err = queryUUID(r, "actor_id"); return },
		func() (err error) { f.From, err = queryTime(r, "from"); return },
		func() (err error) { f.To, err = queryTime(r, "to"); return },
	} {
		if err := step(); err != nil {
			httpx.Error(w, r, err)
			return
		}
	}
	items, meta, err := h.svc.ListAuditLogs(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, items, meta)
}

// ── Invites (public) ─────────────────────────────────────────────────────

func (h *handler) previewInvite(w http.ResponseWriter, r *http.Request) {
	p, err := h.svc.PreviewInvite(r.Context(), r.URL.Query().Get("token"))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, p)
}

func (h *handler) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var req acceptInviteRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	sess, err := h.svc.AcceptInvite(r.Context(), req.Token, req.Password, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, auth.PrepareSession(w, r, sess, h.clock.Now(), h.secureCookie))
}
