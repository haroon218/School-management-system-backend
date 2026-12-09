package approvals

import (
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func idParam(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}

func (h *handler) workflows(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Workflows(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) setup(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.SetupInfo(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) saveWorkflow(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	if chi.URLParam(r, "id") != "" {
		v, err := idParam(r, errWorkflow)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		id = &v
	}
	var in WorkflowInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.SaveWorkflow(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	status := http.StatusOK
	if id == nil {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, out)
}

func (h *handler) deleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errWorkflow)
	if err == nil {
		err = h.svc.DeleteWorkflow(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) inbox(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Inbox(r.Context(), auth.MustPrincipal(r.Context()))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) requests(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := RequestFilter{Status: q.Get("status"), Type: q.Get("type"), Mine: q.Get("mine") == "true"}
	if f.Status != "" && !slices.Contains([]string{"pending", "approved", "rejected", "withdrawn"}, f.Status) {
		httpx.Error(w, r, apperr.BadRequest("invalid_status", "status must be pending, approved, rejected or withdrawn."))
		return
	}
	if f.Type != "" && !slices.Contains(approval.Types, f.Type) {
		httpx.Error(w, r, apperr.BadRequest("invalid_type", "Unknown request type."))
		return
	}
	out, err := h.svc.Requests(r.Context(), auth.MustPrincipal(r.Context()), f)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) request(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errRequest)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.GetRequest(r.Context(), auth.MustPrincipal(r.Context()), id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

// subject returns {"request": <latest approval or null>} for an item.
func (h *handler) subject(w http.ResponseWriter, r *http.Request) {
	typ := r.URL.Query().Get("type")
	if !slices.Contains(approval.Types, typ) {
		httpx.Error(w, r, apperr.BadRequest("invalid_type", "Unknown request type."))
		return
	}
	id, err := uuid.Parse(r.URL.Query().Get("id"))
	if err != nil {
		httpx.Error(w, r, apperr.BadRequest("invalid_id", "id must be a UUID."))
		return
	}
	out, err := h.svc.Progress(r.Context(), auth.MustPrincipal(r.Context()), typ, id)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"request": out})
}

func (h *handler) act(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := idParam(r, errRequest)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var in DecisionInput
		if r.ContentLength != 0 {
			if err := httpx.Decode(r, &in); err != nil {
				httpx.Error(w, r, err)
				return
			}
		}
		out, err := h.svc.Act(r.Context(), auth.MustPrincipal(r.Context()), id, approve, in, audit.MetaFrom(r))
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, out)
	}
}

func (h *handler) delegations(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Delegations(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("all") == "true")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *handler) addDelegation(w http.ResponseWriter, r *http.Request) {
	var in DelegationInput
	if err := httpx.Decode(r, &in); err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.AddDelegation(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, out)
}

func (h *handler) deleteDelegation(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errDelegation)
	if err == nil {
		err = h.svc.DeleteDelegation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
