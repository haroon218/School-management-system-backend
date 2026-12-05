package inventory

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func (h *handler) vendors(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Vendors(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("q"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) purchaseOrders(w http.ResponseWriter, r *http.Request) {
	f := POFilter{Status: r.URL.Query().Get("status"), Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	var err error
	if f.VendorID, err = queryUUID(r, "vendor_id"); err == nil {
		f.StoreID, err = queryUUID(r, "store_id")
	}
	switch f.Status {
	case "", "open", PODraft, POOrdered, POPartial, POReceived, POClosed, POCancelled:
	default:
		err = apperr.BadRequest("invalid_status", "status is not a purchase order status.")
	}
	var out []PurchaseOrder
	if err == nil {
		out, err = h.svc.PurchaseOrders(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) purchaseOrder(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errPO)
	var out PurchaseOrder
	if err == nil {
		out, err = h.svc.PurchaseOrder(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createPO(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in poRequest, m audit.Meta) (PurchaseOrder, error) {
		return h.svc.CreatePurchaseOrder(r.Context(), p, in, m)
	})
}

func (h *handler) updatePO(w http.ResponseWriter, r *http.Request) {
	update(w, r, errPO, func(p *auth.Principal, id uuid.UUID, in poRequest, m audit.Meta) (PurchaseOrder, error) {
		return h.svc.UpdatePurchaseOrder(r.Context(), p, id, in, m)
	})
}

func (h *handler) deletePO(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errPO)
	if err == nil {
		err = h.svc.DeletePurchaseOrder(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// poAction runs place, cancel or close (no body).
func (h *handler) poAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := idParam(r, errPO)
		var out PurchaseOrder
		if err == nil {
			out, err = h.svc.POAction(r.Context(), auth.MustPrincipal(r.Context()), id, action, audit.MetaFrom(r))
		}
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) receivePO(w http.ResponseWriter, r *http.Request) {
	update(w, r, errPO, func(p *auth.Principal, id uuid.UUID, in receiveRequest, m audit.Meta) (PurchaseOrder, error) {
		return h.svc.Receive(r.Context(), p, id, in, m)
	})
}
