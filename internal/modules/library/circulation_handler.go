package library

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

func (h *handler) issue(w http.ResponseWriter, r *http.Request) {
	var in issueRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.IssueBook(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) returnBook(w http.ResponseWriter, r *http.Request) {
	var in returnRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ReturnBook(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) renew(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errIssue)
	var out Issue
	if err == nil {
		out, err = h.svc.Renew(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) settleFine(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errIssue)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in fineRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SettleFine(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) issues(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	f := IssueFilter{Status: r.URL.Query().Get("status")}
	switch f.Status {
	case "", "open", "overdue", "returned", "fines_due":
	default:
		err = apperr.BadRequest("invalid_status", "status must be open, overdue, returned or fines_due.")
	}
	if err == nil {
		f.StudentID, err = queryUUID(r, "student_id")
	}
	if err == nil {
		f.EmployeeID, err = queryUUID(r, "employee_id")
	}
	if err == nil {
		f.BookID, err = queryUUID(r, "book_id")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Issues(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) borrowers(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.SearchBorrowers(r.Context(), auth.MustPrincipal(r.Context()), r.URL.Query().Get("q"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) card(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errBorrower)
	var out BorrowerCard
	if err == nil {
		out, err = h.svc.Card(r.Context(), auth.MustPrincipal(r.Context()), chi.URLParam(r, "type"), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reservations(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Reservations(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reserve(w http.ResponseWriter, r *http.Request) {
	var in reservationRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Reserve(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) cancelReservation(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errReservation)
	if err == nil {
		err = h.svc.CancelReservation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) summary(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Summary(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) popular(w http.ResponseWriter, r *http.Request) {
	from, err := queryDate(r, "from")
	var to *time.Time
	if err == nil {
		to, err = queryDate(r, "to")
	}
	var out []Popular
	if err == nil {
		out, err = h.svc.PopularBooks(r.Context(), auth.MustPrincipal(r.Context()), from, to)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myLibrary(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("student_id_required", "student_id is required.")
	}
	var out MyLibrary
	if err == nil {
		out, err = h.svc.MyLibrary(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}
