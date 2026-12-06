package platform

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func ticketID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound("ticket")
	}
	return id, nil
}

func (h *handler) schoolTickets(w http.ResponseWriter, r *http.Request) {
	t, err := h.svc.SchoolTickets(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, map[string]any{"items": t}, err)
}

func (h *handler) openTicket(w http.ResponseWriter, r *http.Request) {
	var req NewTicketRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.OpenTicket(r.Context(), auth.MustPrincipal(r.Context()), req)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, t)
}

func (h *handler) schoolTicket(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.SchoolTicket(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, t, err)
}

func (h *handler) schoolReply(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req TicketReplyRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.SchoolReply(r.Context(), auth.MustPrincipal(r.Context()), id, req)
	reply(w, r, t, err)
}

func (h *handler) resolveTicket(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.ResolveTicket(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, t, err)
}

func (h *handler) supportInbox(w http.ResponseWriter, r *http.Request) {
	in, err := h.svc.SupportInbox(r.Context(), r.URL.Query().Get("status"), r.URL.Query().Get("q"))
	reply(w, r, in, err)
}

func (h *handler) supportTicket(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	t, err := h.svc.SupportTicket(r.Context(), id)
	reply(w, r, t, err)
}

func (h *handler) supportReply(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req TicketReplyRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.SupportReply(r.Context(), auth.MustPrincipal(r.Context()), id, req)
	reply(w, r, t, err)
}

func (h *handler) triageTicket(w http.ResponseWriter, r *http.Request) {
	id, err := ticketID(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req TriageRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	t, err := h.svc.TriageTicket(r.Context(), id, req)
	reply(w, r, t, err)
}
