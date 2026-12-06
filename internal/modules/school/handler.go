package school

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

type handler struct{ svc *Service }

func pathID(r *http.Request, entity string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(entity)
	}
	return id, nil
}

func queryBranch(r *http.Request) (*uuid.UUID, error) {
	s := r.URL.Query().Get("branch_id")
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_branch_id", "branch_id must be a UUID.")
	}
	return &id, nil
}

// respond writes v (or the error) as JSON with the given status.
func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, status, v)
}

// ── Profile ──────────────────────────────────────────────────────────────

func (h *handler) getProfile(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.GetProfile(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) subscription(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Subscription(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) updateProfile(w http.ResponseWriter, r *http.Request) {
	var req profileUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateProfile(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Branches ─────────────────────────────────────────────────────────────

func (h *handler) listBranches(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListBranches(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) getBranch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Branch")
	var out BranchResponse
	if err == nil {
		out, err = h.svc.GetBranch(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createBranch(w http.ResponseWriter, r *http.Request) {
	var req branchRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateBranch(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateBranch(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Branch")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req branchUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateBranch(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Academic years ───────────────────────────────────────────────────────

func (h *handler) listYears(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []YearResponse
	if err == nil {
		out, err = h.svc.ListYears(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) getYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	var out YearResponse
	if err == nil {
		out, err = h.svc.GetYear(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createYear(w http.ResponseWriter, r *http.Request) {
	var req yearRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateYear(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req yearUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateYear(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) activateYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req activateRequest
	if r.ContentLength != 0 && !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.ActivateYear(r.Context(), auth.MustPrincipal(r.Context()), id, req.CloseCurrent, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) closeYear(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	var out YearResponse
	if err == nil {
		out, err = h.svc.CloseYear(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) setTerms(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Academic year")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req termsRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetTerms(r.Context(), auth.MustPrincipal(r.Context()), id, req.Terms, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Settings & sequences ─────────────────────────────────────────────────

func (h *handler) listSettings(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []SettingResponse
	if err == nil {
		out, err = h.svc.ListSettings(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) putSetting(w http.ResponseWriter, r *http.Request) {
	var req settingRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	var branchID *uuid.UUID
	if req.BranchID != nil {
		id, _ := uuid.Parse(*req.BranchID)
		branchID = &id
	}
	p := auth.MustPrincipal(r.Context())
	key := chi.URLParam(r, "key")
	if err := h.svc.PutSetting(r.Context(), p, key, branchID, req.Value, audit.MetaFrom(r)); err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ListSettings(r.Context(), p, branchID)
	respond(w, r, http.StatusOK, pick(out, key), err)
}

func (h *handler) resetSetting(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	if err == nil {
		err = h.svc.ResetSetting(r.Context(), auth.MustPrincipal(r.Context()), chi.URLParam(r, "key"), branchID, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func pick(all []SettingResponse, key string) *SettingResponse {
	for i := range all {
		if all[i].Key == key {
			return &all[i]
		}
	}
	return nil
}

func (h *handler) listSequences(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListSequences(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) updateSequence(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Number sequence")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req sequenceUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateSequence(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

// ── Calendar ─────────────────────────────────────────────────────────────

func queryDate(r *http.Request, key string) (time.Time, error) {
	t, err := parseDate(r.URL.Query().Get(key))
	if err != nil {
		return t, apperr.BadRequest("invalid_"+key, key+" is required as YYYY-MM-DD.")
	}
	return t, nil
}

func queryRange(r *http.Request) (from, to time.Time, err error) {
	if from, err = queryDate(r, "from"); err != nil {
		return
	}
	to, err = queryDate(r, "to")
	return
}

func queryUUIDParam(r *http.Request, key string) (*uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return nil, nil
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return &id, nil
}

func (h *handler) listEvents(w http.ResponseWriter, r *http.Request) {
	from, to, err := queryRange(r)
	var branchID *uuid.UUID
	if err == nil {
		branchID, err = queryBranch(r)
	}
	var out []EventResponse
	if err == nil {
		out, err = h.svc.ListEvents(r.Context(), auth.MustPrincipal(r.Context()), branchID, from, to)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createEvent(w http.ResponseWriter, r *http.Request) {
	var req eventRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateEvent(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateEvent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Event")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req eventRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateEvent(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteEvent(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Event")
	if err == nil {
		err = h.svc.DeleteEvent(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) listWeeklyOffs(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []WeeklyOffsResponse
	if err == nil {
		out, err = h.svc.ListWeeklyOffs(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) setWeeklyOffs(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Branch")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req weeklyOffsRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetWeeklyOffs(r.Context(), auth.MustPrincipal(r.Context()), id, req.Weekdays, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) workingDays(w http.ResponseWriter, r *http.Request) {
	from, to, err := queryRange(r)
	var branchID *uuid.UUID
	if err == nil {
		branchID, err = queryBranch(r)
	}
	if err == nil && branchID == nil {
		err = apperr.BadRequest("invalid_branch_id", "branch_id is required.")
	}
	var out WorkingDaysResponse
	if err == nil {
		out, err = h.svc.WorkingDays(r.Context(), auth.MustPrincipal(r.Context()), *branchID, from, to)
	}
	respond(w, r, http.StatusOK, out, err)
}

// ── Buildings & rooms ────────────────────────────────────────────────────

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) listBuildings(w http.ResponseWriter, r *http.Request) {
	branchID, err := queryBranch(r)
	var out []BuildingResponse
	if err == nil {
		out, err = h.svc.ListBuildings(r.Context(), auth.MustPrincipal(r.Context()), branchID)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createBuilding(w http.ResponseWriter, r *http.Request) {
	var req buildingRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateBuilding(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateBuilding(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Building")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req buildingUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateBuilding(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteBuilding(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Building")
	if err == nil {
		err = h.svc.DeleteBuilding(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) listRooms(w http.ResponseWriter, r *http.Request) {
	var f RoomFilter
	var err error
	if f.BranchID, err = queryBranch(r); err == nil {
		f.BuildingID, err = queryUUIDParam(r, "building_id")
	}
	if t := r.URL.Query().Get("type"); t != "" {
		f.Type = &t
	}
	var out []RoomResponse
	if err == nil {
		out, err = h.svc.ListRooms(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createRoom(w http.ResponseWriter, r *http.Request) {
	var req roomRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateRoom(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateRoom(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Room")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req roomUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateRoom(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteRoom(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Room")
	if err == nil {
		err = h.svc.DeleteRoom(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

// ── Departments & designations ───────────────────────────────────────────

func (h *handler) listDepartments(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListDepartments(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createDepartment(w http.ResponseWriter, r *http.Request) {
	var req lookupRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateDepartment(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateDepartment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Department")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req lookupUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateDepartment(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteDepartment(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Department")
	if err == nil {
		err = h.svc.DeleteDepartment(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}

func (h *handler) listDesignations(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ListDesignations(r.Context(), auth.MustPrincipal(r.Context()))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) createDesignation(w http.ResponseWriter, r *http.Request) {
	var req lookupRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.CreateDesignation(r.Context(), auth.MustPrincipal(r.Context()), req, audit.MetaFrom(r))
	respond(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateDesignation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Designation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req lookupUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateDesignation(r.Context(), auth.MustPrincipal(r.Context()), id, req, audit.MetaFrom(r))
	respond(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteDesignation(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Designation")
	if err == nil {
		err = h.svc.DeleteDesignation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	noContent(w, r, err)
}
