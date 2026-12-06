package inventory

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

func (h *handler) assets(w http.ResponseWriter, r *http.Request) {
	qv := r.URL.Query()
	f := AssetFilter{Category: strings.TrimSpace(qv.Get("category")), Status: qv.Get("status"), Q: strings.TrimSpace(qv.Get("q"))}
	var err error
	if f.BranchID, err = queryUUID(r, "branch_id"); err == nil {
		if f.RoomID, err = queryUUID(r, "room_id"); err == nil {
			f.EmployeeID, err = queryUUID(r, "employee_id")
		}
	}
	switch f.Status {
	case "", "active", AssetInUse, AssetInStore, AssetRepair, AssetDisposed:
	default:
		if err == nil {
			err = apperr.BadRequest("invalid_status", "status is active, in_use, in_store, under_repair or disposed.")
		}
	}
	var out []Asset
	if err == nil {
		out, err = h.svc.Assets(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) assetCategories(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.AssetCategories(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) asset(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errAsset)
	var out Asset
	if err == nil {
		out, err = h.svc.Asset(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createAsset(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in assetRequest, m audit.Meta) (Asset, error) {
		return h.svc.CreateAsset(r.Context(), p, in, m)
	})
}

func (h *handler) updateAsset(w http.ResponseWriter, r *http.Request) {
	update(w, r, errAsset, func(p *auth.Principal, id uuid.UUID, in assetRequest, m audit.Meta) (Asset, error) {
		return h.svc.UpdateAsset(r.Context(), p, id, in, m)
	})
}

func (h *handler) moveAsset(w http.ResponseWriter, r *http.Request) {
	update(w, r, errAsset, func(p *auth.Principal, id uuid.UUID, in moveRequest, m audit.Meta) (Asset, error) {
		return h.svc.MoveAsset(r.Context(), p, id, in, m)
	})
}

func (h *handler) disposeAsset(w http.ResponseWriter, r *http.Request) {
	update(w, r, errAsset, func(p *auth.Principal, id uuid.UUID, in disposeRequest, m audit.Meta) (Asset, error) {
		return h.svc.DisposeAsset(r.Context(), p, id, in, m)
	})
}

func (h *handler) runDepreciation(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in runRequest, m audit.Meta) (DepreciationRun, error) {
		return h.svc.RunDepreciation(r.Context(), p, in, m)
	})
}
