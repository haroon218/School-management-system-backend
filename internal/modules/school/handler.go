package school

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

func pathID(r *http.Request, entity string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(entity)
	}
	return id, nil
}

func queryBranch(r *http.Request) (*uuid.UUID, error) {
	s := r.URL.Query().Get("branch_id")
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID.")
	}
	return &id, nil
}

// respond writes v (or the error) as JSON with the given status.
func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, status, v)
}

// ── Profile ──────────────────────────────────────────────────────────────

func (h *handler) getProfile(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetProfile(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	var req profileUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateProfile(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Branches ─────────────────────────────────────────────────────────────

func (h *handler) listBranches(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBranches(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) getBranch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Branch")
	var out BranchResponse
	if err == nil {
		out, err = h.svc.GetBranch(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createBranch(w http.ResponseWriter, r *http.Request) {
	var req branchRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateBranch(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateBranch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Branch")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req branchUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateBranch(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Academic years ───────────────────────────────────────────────────────

func (h *handler) listYears(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []YearResponse
	if err == nil {
		out, err = h.svc.ListYears(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) getYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	var out YearResponse
	if err == nil {
		out, err = h.svc.GetYear(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createYear(w http.ResponseWriter, r *http.Request) {
	var req yearRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateYear(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req yearUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateYear(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) activateYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req activateRequest
	if r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.ActivateYear(r.Context(), auth.MustPrincipal(r.Context()), id, req.CloseCurrent, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) closeYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	var out YearResponse
	if err == nil {
		out, err = h.svc.CloseYear(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) setTerms(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req termsRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetTerms(r.Context(), auth.MustPrincipal(r.Context()), id, req.Terms, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Settings & sequences ─────────────────────────────────────────────────

func (h *handler) listSettings(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []SettingResponse
	if err == nil {
		out, err = h.svc.ListSettings(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) putSetting(w http.ResponseWriter, r *http.Request) {
	var req settingRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	var branchID *uuid.UUID
	if req.BranchID != nil {
		id, _ := uuid.Parse(*req.BranchID)
		branchID = &id
	}
	p := auth.MustPrincipal(r.Context())
	key := chi.URLParam(r, "key")
	if err := h.svc.PutSetting(r.Context(), p, key, branchID, req.Value, audit.MetaFrom(r)); err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ListSettings(r.Context(), p, branchID)
	respond(w, r, http.StatusOK, pick(out, key), err)
}

func (h *handler) resetSetting(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	if err == nil {
		err = h.svc.ResetSetting(r.Context(), auth.MustPrincipal(r.Context()), chi.URLParam(r, "key"), branchID, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func pick(all []SettingResponse, key string) *SettingResponse {
	for i := range all {
		if all[i].Key == key {
			return &all[i]
		}
	}
	return nil
}

func (h *handler) listSequences(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListSequences(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) updateSequence(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Number sequence")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req sequenceUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateSequence(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}
