package hostel

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// act parses {id} and calls fn with no body.
func act[Out any](w http.ResponseWriter, r *http.Request, notFound error, fn func(*auth.Principal, uuid.UUID, audit.Meta) (Out, error)) {
	id, err := idParam(r, notFound)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

// studentParam reads the required ?student_id.
func studentParam(r *http.Request) (uuid.UUID, error) {
	sid, err := queryUUID(r, "student_id")
	if err == nil && sid == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	if err != nil {
		return uuid.Nil, err
	}
	return *sid, nil
}

func (h *handler) menu(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errHostel)
	var out []MenuItem
	if err == nil {
		out, err = h.svc.Menu(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setMenu(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errHostel, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in menuRequest, m audit.Meta) ([]MenuItem, error) {
		return h.svc.SetMenu(r.Context(), p, id, in, m)
	})
}

func (h *handler) myMenu(w http.ResponseWriter, r *http.Request) {
	sid, err := studentParam(r)
	var out *MyMenu
	if err == nil {
		out, err = h.svc.MyMenu(r.Context(), auth.MustPrincipal(r.Context()), sid)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) visitors(w http.ResponseWriter, r *http.Request) {
	var f VisitorFilter
	var err error
	if f.HostelID, err = queryUUID(r, "hostel_id"); err == nil {
		f.Day, err = queryDate(r, "date")
	}
	f.Inside = r.URL.Query().Get("inside") == "true"
	var out []Visitor
	if err == nil {
		out, err = h.svc.Visitors(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) logVisitor(w http.ResponseWriter, r *http.Request) {
	var in visitorRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.LogVisitor(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) visitorOut(w http.ResponseWriter, r *http.Request) {
	act(w, r, errVisitor, func(p *auth.Principal, id uuid.UUID, m audit.Meta) (Visitor, error) {
		return h.svc.VisitorOut(r.Context(), p, id, m)
	})
}

func (h *handler) outpasses(w http.ResponseWriter, r *http.Request) {
	f := OutpassFilter{Status: r.URL.Query().Get("status")}
	var err error
	if f.HostelID, err = queryUUID(r, "hostel_id"); err == nil {
		f.StudentID, err = queryUUID(r, "student_id")
	}
	switch f.Status {
	case "", "open", "requested", "approved", "rejected", "out", "returned", "cancelled":
	default:
		err = apperr.BadRequest("invalid_status", "status is not a known out-pass status.")
	}
	var out []Outpass
	if err == nil {
		out, err = h.svc.Outpasses(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) issueOutpass(w http.ResponseWriter, r *http.Request) {
	var in outpassRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.IssueOutpass(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) decideOutpass(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errPass, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in decideRequest, m audit.Meta) (Outpass, error) {
		return h.svc.DecideOutpass(r.Context(), p, id, in, m)
	})
}

func (h *handler) outpassLeft(w http.ResponseWriter, r *http.Request) {
	act(w, r, errPass, func(p *auth.Principal, id uuid.UUID, m audit.Meta) (Outpass, error) {
		return h.svc.OutpassLeft(r.Context(), p, id, m)
	})
}

func (h *handler) outpassReturned(w http.ResponseWriter, r *http.Request) {
	act(w, r, errPass, func(p *auth.Principal, id uuid.UUID, m audit.Meta) (Outpass, error) {
		return h.svc.OutpassReturned(r.Context(), p, id, m)
	})
}

func (h *handler) cancelOutpass(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errPass, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in cancelRequest, m audit.Meta) (Outpass, error) {
		return h.svc.CancelOutpass(r.Context(), p, id, in, m)
	})
}

func (h *handler) myOutpasses(w http.ResponseWriter, r *http.Request) {
	sid, err := studentParam(r)
	var out []Outpass
	if err == nil {
		out, err = h.svc.MyOutpasses(r.Context(), auth.MustPrincipal(r.Context()), sid)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) requestOutpass(w http.ResponseWriter, r *http.Request) {
	var in outpassRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.RequestOutpass(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) cancelMyOutpass(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errPass, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in cancelRequest, m audit.Meta) (Outpass, error) {
		return h.svc.CancelMyOutpass(r.Context(), p, id, in, m)
	})
}
