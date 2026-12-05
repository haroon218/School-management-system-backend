package hostel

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

func idParam(r *http.Request, notFound error) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return id, notFound
	}
	return id, nil
}

// withID parses {id} and decodes a body, then calls fn.
func withID[In, Out any](w http.ResponseWriter, r *http.Request, notFound error, code int,
	fn func(*auth.Principal, uuid.UUID, In, audit.Meta) (Out, error)) {
	id, err := idParam(r, notFound)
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

func remove(w http.ResponseWriter, r *http.Request, notFound error, fn func(*auth.Principal, uuid.UUID, audit.Meta) error) {
	id, err := idParam(r, notFound)
	if err == nil {
		err = fn(auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func queryUUID(r *http.Request, name string) (*uuid.UUID, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return nil, nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+name, name+" must be a UUID.")
	}
	return &id, nil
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

func (h *handler) hostels(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	var out []Hostel
	if err == nil {
		out, err = h.svc.Hostels(r.Context(), auth.MustPrincipal(r.Context()), branch, r.URL.Query().Get("archived") == "true")
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) hostel(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errHostel)
	var out Hostel
	if err == nil {
		out, err = h.svc.Hostel(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createHostel(w http.ResponseWriter, r *http.Request) {
	var in hostelRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateHostel(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateHostel(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errHostel, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in hostelRequest, m audit.Meta) (Hostel, error) {
		return h.svc.UpdateHostel(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteHostel(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errHostel, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteHostel(r.Context(), p, id, m)
	})
}

func (h *handler) addRoom(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errHostel, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in roomRequest, m audit.Meta) (Room, error) {
		return h.svc.AddRoom(r.Context(), p, id, in, m)
	})
}

func (h *handler) updateRoom(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errRoom, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in roomRequest, m audit.Meta) (Room, error) {
		return h.svc.UpdateRoom(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteRoom(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errRoom, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.DeleteRoom(r.Context(), p, id, m)
	})
}

func (h *handler) beds(w http.ResponseWriter, r *http.Request) {
	id, err := idParam(r, errRoom)
	var on *time.Time
	if err == nil {
		on, err = queryDate(r, "on")
	}
	var out []Bed
	if err == nil {
		out, err = h.svc.Beds(r.Context(), auth.MustPrincipal(r.Context()), id, on)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) allocations(w http.ResponseWriter, r *http.Request) {
	f := AllocationFilter{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	var err error
	if f.YearID, err = queryUUID(r, "academic_year_id"); err == nil {
		if f.HostelID, err = queryUUID(r, "hostel_id"); err == nil {
			if f.RoomID, err = queryUUID(r, "room_id"); err == nil {
				if f.StudentID, err = queryUUID(r, "student_id"); err == nil {
					f.ActiveOn, err = queryDate(r, "active_on")
				}
			}
		}
	}
	var out []Allocation
	if err == nil {
		out, err = h.svc.Allocations(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) allocate(w http.ResponseWriter, r *http.Request) {
	var in allocateRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Allocate(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) end(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errAllocation, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in endRequest, m audit.Meta) (Allocation, error) {
		return h.svc.End(r.Context(), p, id, in, m)
	})
}

func (h *handler) move(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errAllocation, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in moveRequest, m audit.Meta) (Allocation, error) {
		return h.svc.Move(r.Context(), p, id, in, m)
	})
}

func (h *handler) unallocate(w http.ResponseWriter, r *http.Request) {
	remove(w, r, errAllocation, func(p *auth.Principal, id uuid.UUID, m audit.Meta) error {
		return h.svc.Unallocate(r.Context(), p, id, m)
	})
}

func (h *handler) myHostel(w http.ResponseWriter, r *http.Request) {
	sid, err := queryUUID(r, "student_id")
	if err == nil && sid == nil {
		err = apperr.BadRequest("missing_student_id", "student_id is required.")
	}
	var out []MyStay
	if err == nil {
		out, err = h.svc.MyHostel(r.Context(), auth.MustPrincipal(r.Context()), *sid)
	}
	reply(w, r, http.StatusOK, out, err)
}
