package transport

import (
	"net/http"
	"strconv"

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

func (h *handler) crew(w http.ResponseWriter, r *http.Request) {
	role := r.URL.Query().Get("role")
	if role != "" && role != RoleDriver && role != RoleConductor {
		httpx.Error(w, r, apperr.BadRequest("invalid_role", "role must be driver or conductor."))
		return
	}
	out, err := h.svc.CrewList(r.Context(), auth.MustPrincipal(r.Context()), role)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) addCrew(w http.ResponseWriter, r *http.Request) {
	var in crewRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.AddCrew(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateCrew(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errCrew, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in crewRequest, m audit.Meta) (Crew, error) {
		return h.svc.UpdateCrew(r.Context(), p, id, in, m)
	})
}

func (h *handler) removeCrew(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errCrew)
	if err == nil {
		err = h.svc.RemoveCrew(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) vehicles(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Vehicles(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) vehicle(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errVehicle)
	var out Vehicle
	if err == nil {
		out, err = h.svc.Vehicle(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createVehicle(w http.ResponseWriter, r *http.Request) {
	var in vehicleRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateVehicle(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateVehicle(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errVehicle, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in vehicleRequest, m audit.Meta) (Vehicle, error) {
		return h.svc.UpdateVehicle(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteVehicle(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errVehicle)
	if err == nil {
		err = h.svc.DeleteVehicle(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) alerts(w http.ResponseWriter, r *http.Request) {
	days := 0
	if v := r.URL.Query().Get("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 365 {
			httpx.Error(w, r, apperr.BadRequest("invalid_days", "days must be 1 to 365."))
			return
		}
		days = n
	}
	out, err := h.svc.Alerts(r.Context(), auth.MustPrincipal(r.Context()), days)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) routes(w http.ResponseWriter, r *http.Request) {
	var year *uuid.UUID
	if v := r.URL.Query().Get("academic_year_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			httpx.Error(w, r, apperr.BadRequest("invalid_academic_year_id", "academic_year_id must be a UUID."))
			return
		}
		year = &id
	}
	out, err := h.svc.Routes(r.Context(), auth.MustPrincipal(r.Context()), year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) route(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errRoute)
	var out Route
	if err == nil {
		out, err = h.svc.Route(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createRoute(w http.ResponseWriter, r *http.Request) {
	var in routeRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateRoute(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateRoute(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errRoute, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in routeRequest, m audit.Meta) (Route, error) {
		return h.svc.UpdateRoute(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteRoute(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errRoute)
	if err == nil {
		err = h.svc.DeleteRoute(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) copyRoutes(w http.ResponseWriter, r *http.Request) {
	var in copyRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CopyRoutes(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) addStop(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errRoute, http.StatusCreated, func(p *auth.Principal, id uuid.UUID, in stopRequest, m audit.Meta) (Route, error) {
		return h.svc.AddStop(r.Context(), p, id, in, m)
	})
}

func (h *handler) orderStops(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errRoute, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in orderRequest, m audit.Meta) (Route, error) {
		return h.svc.OrderStops(r.Context(), p, id, in, m)
	})
}

func (h *handler) updateStop(w http.ResponseWriter, r *http.Request) {
	withID(w, r, errStop, http.StatusOK, func(p *auth.Principal, id uuid.UUID, in stopRequest, m audit.Meta) (Route, error) {
		return h.svc.UpdateStop(r.Context(), p, id, in, m)
	})
}

func (h *handler) deleteStop(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, errStop)
	var out Route
	if err == nil {
		out, err = h.svc.DeleteStop(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}
