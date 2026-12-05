package welfare

import (
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

// maxRangeDays caps a ?from=&to= range.
const maxRangeDays = 366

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

func queryRange(r *http.Request) (*time.Time, *time.Time, error) {
	from, err := queryDate(r, "from")
	if err != nil {
		return nil, nil, err
	}
	to, err := queryDate(r, "to")
	if err != nil {
		return nil, nil, err
	}
	if from != nil && to != nil {
		if to.Before(*from) {
			return nil, nil, apperr.BadRequest("invalid_range", "to must be on or after from.")
		}
		if to.Sub(*from) > maxRangeDays*24*time.Hour {
			return nil, nil, apperr.BadRequest("invalid_range", "Choose at most a year.")
		}
	}
	return from, to, nil
}

// idCall parses {id} and calls fn with an optional decoded body.
func idCall[In, Out any](w http.ResponseWriter, r *http.Request, notFound error, decode bool,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) (Out, error)) {
	id, err := pathUUID(r, "id", notFound)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in In
	if decode && !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := fn(auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) incidents(w http.ResponseWriter, r *http.Request) {
	f := IncidentFilter{Status: r.URL.Query().Get("status"), Severity: r.URL.Query().Get("severity"),
		Category: r.URL.Query().Get("category"), Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	var err error
	if f.From, f.To, err = queryRange(r); err == nil {
		f.StudentID, err = queryUUID(r, "student_id")
	}
	if err == nil && f.Status != "" && f.Status != "open" && f.Status != "resolved" {
		err = apperr.BadRequest("invalid_status", "status must be open or resolved.")
	}
	var out []Incident
	if err == nil {
		out, err = h.svc.Incidents(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reportIncident(w http.ResponseWriter, r *http.Request) {
	var in incidentRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ReportIncident(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) incident(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, false, func(p *auth.Principal, id uuid.UUID, _ struct{}, _ audit.Meta) (Incident, error) {
		return h.svc.Incident(r.Context(), p, id)
	})
}

func (h *handler) updateIncident(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, true, func(p *auth.Principal, id uuid.UUID, in incidentRequest, m audit.Meta) (Incident, error) {
		return h.svc.UpdateIncident(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteIncident(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errIncident)
	if err == nil {
		err = h.svc.DeleteIncident(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) addAction(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, true, func(p *auth.Principal, id uuid.UUID, in actionRequest, m audit.Meta) (Incident, error) {
		return h.svc.AddAction(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteAction(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errAction, false, func(p *auth.Principal, id uuid.UUID, _ struct{}, m audit.Meta) (Incident, error) {
		return h.svc.DeleteAction(r.Context(), p, id, m)
	})
}

func (h *handler) resolve(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, true, func(p *auth.Principal, id uuid.UUID, in resolveRequest, m audit.Meta) (Incident, error) {
		return h.svc.Resolve(r.Context(), p, id, in, m)
	})
}

func (h *handler) reopen(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, false, func(p *auth.Principal, id uuid.UUID, _ struct{}, m audit.Meta) (Incident, error) {
		return h.svc.Reopen(r.Context(), p, id, m)
	})
}

func (h *handler) notifyGuardians(w http.ResponseWriter, r *http.Request) {
	idCall(w, r, errIncident, false, func(p *auth.Principal, id uuid.UUID, _ struct{}, m audit.Meta) (Incident, error) {
		return h.svc.NotifyGuardians(r.Context(), p, id, m)
	})
}

func pointsFilter(r *http.Request) (PointsFilter, error) {
	var f PointsFilter
	var err error
	if f.From, f.To, err = queryRange(r); err != nil {
		return f, err
	}
	if f.StudentID, err = queryUUID(r, "student_id"); err != nil {
		return f, err
	}
	if f.ClassID, err = queryUUID(r, "class_id"); err != nil {
		return f, err
	}
	f.SectionID, err = queryUUID(r, "section_id")
	return f, err
}

func (h *handler) points(w http.ResponseWriter, r *http.Request) {
	f, err := pointsFilter(r)
	var out []PointsEntry
	if err == nil {
		out, err = h.svc.Points(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) award(w http.ResponseWriter, r *http.Request) {
	var in pointsRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Award(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) board(w http.ResponseWriter, r *http.Request) {
	f, err := pointsFilter(r)
	var out []BoardRow
	if err == nil {
		out, err = h.svc.Board(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) removePoints(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errPoints)
	if err == nil {
		err = h.svc.RemovePoints(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) studentBehaviour(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "studentID", errStudent)
	var out Behaviour
	if err == nil {
		out, err = h.svc.StudentBehaviour(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myBehaviour(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	var out Behaviour
	if err == nil {
		out, err = h.svc.MyBehaviour(r.Context(), auth.MustPrincipal(r.Context()), *id)
	}
	reply(w, r, http.StatusOK, out, err)
}
