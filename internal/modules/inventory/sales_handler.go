package inventory

import (
	"net/http"
	"strings"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

func (h *handler) sales(w http.ResponseWriter, r *http.Request) {
	f := SaleFilter{Payment: r.URL.Query().Get("payment"), Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	var err error
	if f.StudentID, err = queryUUID(r, "student_id"); err == nil {
		if f.StoreID, err = queryUUID(r, "store_id"); err == nil {
			if f.From, err = queryDate(r, "from"); err == nil {
				f.To, err = queryDate(r, "to")
			}
		}
	}
	if err == nil && f.Payment != "" && f.Payment != PayCash && f.Payment != PayFeeLedger {
		err = apperr.BadRequest("invalid_payment", "payment is cash or fee_ledger.")
	}
	var out []Sale
	if err == nil {
		out, err = h.svc.Sales(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) sale(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errSale)
	var out Sale
	if err == nil {
		out, err = h.svc.Sale(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createSale(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in saleRequest, m audit.Meta) (Sale, error) {
		return h.svc.CreateSale(r.Context(), p, in, m)
	})
}

func (h *handler) myPurchases(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.MyPurchases(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}
