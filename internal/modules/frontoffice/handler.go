package frontoffice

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

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func urlUUID(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

// withID parses {id} and decodes a body, then calls fn.
func withID[In, Out any](w http.ResponseWriter, r *http.Request, notFound error, code int,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) (Out, error)) {
	id, err := urlUUID(r, notFound)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in In
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, code, out, err)
}

// create decodes a body and calls fn.
func create[In, Out any](w http.ResponseWriter, r *http.Request, fn func(*auth.Principal, In, audit.Meta) (Out, error)) {
	var in In
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func queryDate(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a date (YYYY-MM-DD).")
	}
	return &t, nil
}

// rangeOf reads ?date= (one day) or ?from=&to=, and ?q=.
func rangeOf(r *http.Request) (Range, error) {
	out := Range{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	day, err := queryDate(r, "date")
	if err != nil {
		return out, err
	}
	if day != nil {
		out.From, out.To = day, day
		return out, nil
	}
	if out.From, err = queryDate(r, "from"); err != nil {
		return out, err
	}
	if out.To, err = queryDate(r, "to"); err != nil {
		return out, err
	}
	if out.From != nil && out.To != nil {
		if out.To.Before(*out.From) {
			return out, apperr.BadRequest("invalid_range", "to must be on or after from.")
		}
		if out.To.Sub(*out.From) > maxSpan*24*time.Hour {
			return out, apperr.BadRequest("invalid_range", "Choose at most 92 days.")
		}
	}
	return out, nil
}

func (h *handler) summary(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Summary(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

// ── Visitors ──

func (h *handler) visitors(w http.ResponseWriter, r *http.Request) {
	rg, err := rangeOf(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Visitors(r.Context(), auth.MustPrincipal(r.Context()), rg, r.URL.Query().Get("inside") == "true")
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) checkIn(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in visitorRequest, m audit.Meta) (Visitor, error) {
		return h.svc.CheckIn(r.Context(), p, in, m)
	})
}

func (h *handler) updateVisitor(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errVisitor, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in visitorRequest, m audit.Meta) (Visitor, error) {
		return h.svc.UpdateVisitor(r.Context(), p, id, in, m)
	})
}

func (h *handler) checkOut(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errVisitor, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in checkoutRequest, m audit.Meta) (Visitor, error) {
		return h.svc.CheckOut(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteVisitor(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errVisitor)
	if err == nil {
		err = h.svc.DeleteVisitor(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

// ── Gate passes ──

func (h *handler) gatePasses(w http.ResponseWriter, r *http.Request) {
	rg, err := rangeOf(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var student *uuid.UUID
	if v := r.URL.Query().Get("student_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_student_id", "student_id must be a UUID."))
			return
		}
		student = &id
	}
	out, err := h.svc.GatePasses(r.Context(), auth.MustPrincipal(r.Context()), rg, student)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) gatePass(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errPass)
	var out GatePass
	if err == nil {
		out, err = h.svc.GatePass(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) pickups(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "studentID"))
	var out PickupCard
	if err != nil {
		err = errStudent
	} else {
		out, err = h.svc.Pickups(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) issue(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in gatePassRequest, m audit.Meta) (GatePass, error) {
		return h.svc.IssueGatePass(r.Context(), p, in, m)
	})
}

func (h *handler) returned(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errPass)
	var out GatePass
	if err == nil {
		out, err = h.svc.ReturnGatePass(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

// ── Post ──

func (h *handler) postal(w http.ResponseWriter, r *http.Request) {
	rg, err := rangeOf(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := PostalFilter{Range: rg, Direction: r.URL.Query().Get("direction"), Pending: r.URL.Query().Get("pending") == "true"}
	if f.Direction != "" && f.Direction != "in" && f.Direction != "out" {
		httpx.Error(w, r, apperr.BadRequest("invalid_direction", "direction must be in or out."))
		return
	}
	out, err := h.svc.PostalLog(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) logPost(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in postalRequest, m audit.Meta) (Postal, error) {
		return h.svc.LogPost(r.Context(), p, in, m)
	})
}

func (h *handler) updatePost(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errPostal, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in postalRequest, m audit.Meta) (Postal, error) {
		return h.svc.UpdatePost(r.Context(), p, id, in, m)
	})
}

func (h *handler) handOver(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errPostal, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in handoverRequest, m audit.Meta) (Postal, error) {
		return h.svc.HandOver(r.Context(), p, id, in, m)
	})
}

func (h *handler) deletePost(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errPostal)
	if err == nil {
		err = h.svc.DeletePost(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

// ── Calls ──

func (h *handler) calls(w http.ResponseWriter, r *http.Request) {
	rg, err := rangeOf(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	f := CallFilter{Range: rg, Purpose: r.URL.Query().Get("purpose"), Due: r.URL.Query().Get("due") == "true"}
	out, err := h.svc.Calls(r.Context(), auth.MustPrincipal(r.Context()), f)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) logCall(w http.ResponseWriter, r *http.Request) {
	create(w, r, func(p *auth.Principal, in callRequest, m audit.Meta) (Call, error) {
		return h.svc.LogCall(r.Context(), p, in, m)
	})
}

func (h *handler) updateCall(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errCall, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in callRequest, m audit.Meta) (Call, error) {
		return h.svc.UpdateCall(r.Context(), p, id, in, m)
	})
}

func (h *handler) followUp(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errCall, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in followUpRequest, m audit.Meta) (Call, error) {
		return h.svc.FollowUp(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteCall(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errCall)
	if err == nil {
		err = h.svc.DeleteCall(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}
