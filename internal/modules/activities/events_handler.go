package activities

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

// Event handlers (D068).

// byID parses {id} and calls fn.
func byID[Out any](w http.ResponseWriter, r *http.Request, notFound error, code int,
	fn func(*auth.Principal, uuid.UUID) (Out, error)) {
	id, err := pathUUID(r, "id", notFound)
	var out Out
	if err == nil {
		out, err = fn(auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, code, out, err)
}

// withBody parses {id}, decodes a body and calls fn.
func withBody[In, Out any](w http.ResponseWriter, r *http.Request, notFound error, code int,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) (Out, error)) {
	id, err := pathUUID(r, "id", notFound)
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

// withBodyNoContent is withBody for calls that return nothing.
func withBodyNoContent[In any](w http.ResponseWriter, r *http.Request, notFound error,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) error) {
	id, err := pathUUID(r, "id", notFound)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in In
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	noContent(w, r, fn(auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r)))
}

// remove parses {id} and calls a delete.
func remove(w http.ResponseWriter, r *http.Request, notFound error, fn func(*auth.Principal, uuid.UUID, audit.Meta) error) {
	id, err := pathUUID(r, "id", notFound)
	if err == nil {
		err = fn(auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func queryTime(r *http.Request, name string) (*time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return &t, nil
	}
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a date (YYYY-MM-DD) or an RFC 3339 time.")
	}
	return &t, nil
}

func (h *handler) events(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query()
	f := EventFilter{Type: qs.Get("type"), Status: qs.Get("status"), Q: strings.TrimSpace(qs.Get("q")),
		Mine: qs.Get("mine") == "true"}
	var err error
	if f.YearID, err = queryUUID(r, "academic_year_id"); err == nil {
		if f.From, err = queryTime(r, "from"); err == nil {
			f.To, err = queryTime(r, "to")
		}
	}
	var out []Event
	if err == nil {
		out, err = h.svc.Events(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createEvent(w http.ResponseWriter, r *http.Request) {
	var in eventRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateEvent(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) event(w http.ResponseWriter, r *http.Request) {
	byID(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID) (Event, error) {
		return h.svc.Event(r.Context(), p, id)
	})
}

func (h *handler) updateEvent(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in eventRequest, m audit.Meta) (Event, error) {
		return h.svc.UpdateEvent(r.Context(), p, id, in, m)
	})
}

func (h *handler) setEventStatus(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in statusRequest, m audit.Meta) (Event, error) {
		return h.svc.SetEventStatus(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteEvent(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errEvent, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteEvent(r.Context(), p, id, m)
	})
}

func (h *handler) participants(w http.ResponseWriter, r *http.Request) {
	byID(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID) ([]Participant, error) {
		return h.svc.Participants(r.Context(), p, id)
	})
}

func (h *handler) addParticipants(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in participantsRequest, m audit.Meta) (AddResult, error) {
		return h.svc.AddParticipants(r.Context(), p, id, in, m)
	})
}

func (h *handler) setParticipantRole(w http.ResponseWriter, r *http.Request) {
	withBodyNoContent(w, r, errParticipant, func(p *auth.Principal, id uuid.UUID, in roleRequest, m audit.Meta) error {
		return h.svc.SetParticipantRole(r.Context(), p, id, in, m)
	})
}

func (h *handler) removeParticipant(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errParticipant, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.RemoveParticipant(r.Context(), p, id, m)
	})
}

func (h *handler) recordConsent(w http.ResponseWriter, r *http.Request) {
	withBodyNoContent(w, r, errParticipant, func(p *auth.Principal, id uuid.UUID, in consentRequest, m audit.Meta) error {
		return h.svc.RecordConsent(r.Context(), p, id, in, m)
	})
}

func (h *handler) requestConsent(w http.ResponseWriter, r *http.Request) {
	id, err := pathUUID(r, "id", errEvent)
	var n int
	if err == nil {
		n, err = h.svc.RequestConsent(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, map[string]int{"requested": n}, err)
}

func (h *handler) expenses(w http.ResponseWriter, r *http.Request) {
	byID(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID) ([]Expense, error) {
		return h.svc.Expenses(r.Context(), p, id)
	})
}

func (h *handler) addExpense(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in expenseRequest, m audit.Meta) (Event, error) {
		return h.svc.AddExpense(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteExpense(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errExpense, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteExpense(r.Context(), p, id, m)
	})
}

func (h *handler) photos(w http.ResponseWriter, r *http.Request) {
	byID(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID) ([]Photo, error) {
		return h.svc.Photos(r.Context(), p, id)
	})
}

func (h *handler) photoUpload(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in photoUploadRequest, _ audit.Meta) (Upload, error) {
		return h.svc.PhotoUpload(r.Context(), p, id, in)
	})
}

func (h *handler) addPhoto(w http.ResponseWriter, r *http.Request) {
	withBody(w, r, errEvent, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in photoRequest, m audit.Meta) (Photo, error) {
		return h.svc.AddPhoto(r.Context(), p, id, in, m)
	})
}

func (h *handler) updatePhoto(w http.ResponseWriter, r *http.Request) {
	withBodyNoContent(w, r, errPhoto, func(p *auth.Principal, id uuid.UUID, in photoUpdateRequest, m audit.Meta) error {
		return h.svc.UpdatePhoto(r.Context(), p, id, in, m)
	})
}

func (h *handler) deletePhoto(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errPhoto, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeletePhoto(r.Context(), p, id, m)
	})
}

// studentParam reads the required ?student_id=.
func studentParam(r *http.Request) (uuid.UUID, error) {
	id, err := queryUUID(r, "student_id")
	if err == nil && id == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	if err != nil {
		return uuid.Nil, err
	}
	return *id, nil
}

func (h *handler) myEvents(w http.ResponseWriter, r *http.Request) {
	sid, err := studentParam(r)
	var out []MyEvent
	if err == nil {
		out, err = h.svc.MyEvents(r.Context(), auth.MustPrincipal(r.Context()), sid)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myConsent(w http.ResponseWriter, r *http.Request) {
	withBodyNoContent(w, r, errEvent, func(p *auth.Principal, id uuid.UUID, in myConsentRequest, m audit.Meta) error {
		return h.svc.MyConsent(r.Context(), p, id, in, m)
	})
}

func (h *handler) myPhotos(w http.ResponseWriter, r *http.Request) {
	sid, err := studentParam(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	byID(w, r, errEvent, http.StatusOK, func(p *auth.Principal, id uuid.UUID) ([]Photo, error) {
		return h.svc.MyPhotos(r.Context(), p, id, sid)
	})
}
