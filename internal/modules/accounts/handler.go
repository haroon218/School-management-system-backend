package accounts

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type handler struct{ svc *Service }

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func urlID(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

func queryUUID(r *http.Request, key string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func queryDate(r *http.Request, key string) (*time.Time, error) {
	v := r.URL.Query().Get(key)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a date (YYYY-MM-DD).")
	}
	return &t, nil
}

func period(r *http.Request) (Period, error) {
	var f Period
	from, err := queryDate(r, "from")
	if err != nil {
		return f, err
	}
	to, err := queryDate(r, "to")
	if err != nil {
		return f, err
	}
	if f.BranchID, err = queryUUID(r, "branch_id"); err != nil {
		return f, err
	}
	if from != nil {
		f.From = *from
	}
	if to != nil {
		f.To = *to
	}
	return f, nil
}

func (h *handler) chart(w http.ResponseWriter, r *http.Request) {
	var f ChartFilter
	var err error
	if f.BranchID, err = queryUUID(r, "branch_id"); err == nil {
		f.AsOf, err = queryDate(r, "as_of")
	}
	var out []Account
	if err == nil {
		out, err = h.svc.Chart(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveAccount(w http.ResponseWriter, r *http.Request) {
	var id *uuid.UUID
	code := http.StatusCreated
	if chi.URLParam(r, "id") != "" {
		v, err := urlID(r, errAccount)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		id, code = &v, http.StatusOK
	}
	var in accountRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveAccount(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, code, out, err)
}

func (h *handler) deleteAccount(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errAccount)
	if err == nil {
		err = h.svc.DeleteAccount(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) fiscalYears(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.FiscalYears(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createFiscalYear(w http.ResponseWriter, r *http.Request) {
	var in fiscalYearRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateFiscalYear(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) lockYear(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errFiscalYear)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in lockRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.LockThrough(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) closeYear(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errFiscalYear)
	var out FiscalYear
	if err == nil {
		out, err = h.svc.CloseYear(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

var (
	journalStatuses = map[string]bool{"draft": true, "pending": true, "posted": true, "rejected": true, "reversed": true}
	sourceTypes     = map[string]bool{"manual": true, "fee_invoice": true, "fee_payment": true, "fee_reversal": true,
		"fee_credit": true, "payroll": true, "expense": true, "income": true, "closing": true, "reversal": true, "store_sale": true, "depreciation": true}
)

func (h *handler) journals(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	q := r.URL.Query()
	f := JournalFilter{Status: q.Get("status"), SourceType: q.Get("source_type"), Q: strings.TrimSpace(q.Get("q"))}
	if f.Status != "" && !journalStatuses[f.Status] {
		err = apperr.BadRequest("invalid_status", "Unknown journal status.")
	} else if f.SourceType != "" && !sourceTypes[f.SourceType] {
		err = apperr.BadRequest("invalid_source_type", "Unknown source type.")
	}
	if err == nil {
		f.BranchID, err = queryUUID(r, "branch_id")
	}
	if err == nil {
		f.AccountID, err = queryUUID(r, "account_id")
	}
	if err == nil {
		f.From, err = queryDate(r, "from")
	}
	if err == nil {
		f.To, err = queryDate(r, "to")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Journals(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) journal(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errJournal)
	var out Journal
	if err == nil {
		out, err = h.svc.Journal(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createVoucher(w http.ResponseWriter, r *http.Request) {
	var in voucherRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateVoucher(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateVoucher(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errJournal)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in voucherRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateVoucher(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteVoucher(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errJournal)
	if err == nil {
		err = h.svc.DeleteVoucher(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) transition(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, errJournal)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var reason string
		if action == "reject" {
			var in rejectRequest
			if !httpx.DecodeAndValidate(w, r, &in) {
				return
			}
			if reason = strings.TrimSpace(in.Reason); reason == "" {
				httpx.Error(w, r, fieldErr("reason", "required", "Say why it's rejected."))
				return
			}
		}
		out, err := h.svc.Transition(r.Context(), auth.MustPrincipal(r.Context()), id, action, reason, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) reverse(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, errJournal)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in reverseRequest
	if r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Reverse(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) ledger(w http.ResponseWriter, r *http.Request) {
	f, err := period(r)
	var acct *uuid.UUID
	if err == nil {
		acct, err = queryUUID(r, "account_id")
		if err == nil && acct == nil {
			err = apperr.BadRequest("account_required", "account_id is required.")
		}
	}
	var out Ledger
	if err == nil {
		out, err = h.svc.Ledger(r.Context(), auth.MustPrincipal(r.Context()), *acct, f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) trialBalance(w http.ResponseWriter, r *http.Request) {
	f, err := period(r)
	var out TrialBalance
	if err == nil {
		out, err = h.svc.TrialBalance(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}
