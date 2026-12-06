package timetable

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

func reply[T any](w http.ResponseWriter, r *http.Request, code int, out T, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.JSON(w, code, out)
}

func pathID(r *http.Request, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.Nil, apperr.NotFound(what)
	}
	return id, nil
}

func queryUUID(r *http.Request, key string) (uuid.UUID, error) {
	s := r.URL.Query().Get(key)
	if s == "" {
		return uuid.Nil, apperr.BadRequest("missing_"+key, key+" is required.")
	}
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, apperr.BadRequest("invalid_"+key, key+" must be a UUID.")
	}
	return id, nil
}

func queryDate(r *http.Request) (*time.Time, error) {
	s := r.URL.Query().Get("date")
	if s == "" {
		return nil, nil
	}
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return nil, apperr.BadRequest("invalid_date", "date must be YYYY-MM-DD.")
	}
	return &d, nil
}

func ptrID(s *string) *uuid.UUID {
	if s == nil || *s == "" {
		return nil
	}
	id, err := uuid.Parse(*s)
	if err != nil {
		return nil
	}
	return &id
}

func scheduleInput(req scheduleRequest) ScheduleInput {
	in := ScheduleInput{Name: req.Name, Weekdays: req.Weekdays}
	in.BranchID, _ = uuid.Parse(req.BranchID)
	in.AcademicYearID, _ = uuid.Parse(req.AcademicYearID)
	for _, p := range req.Periods {
		in.Periods = append(in.Periods, PeriodInput{ID: ptrID(p.ID), Name: p.Name, Start: p.StartTime, End: p.EndTime, IsBreak: p.IsBreak})
	}
	return in
}

func (h *handler) listSchedules(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := queryUUID(r, "academic_year_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ListSchedules(r.Context(), auth.MustPrincipal(r.Context()), branch, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createSchedule(w http.ResponseWriter, r *http.Request) {
	var req scheduleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	var fes []apperr.FieldError
	if req.BranchID == "" {
		fes = append(fes, fe("branch_id", "required", "Required."))
	}
	if req.AcademicYearID == "" {
		fes = append(fes, fe("academic_year_id", "required", "Required."))
	}
	if fes != nil {
		httpx.Error(w, r, apperr.Validation(fes))
		return
	}
	out, err := h.svc.CreateSchedule(r.Context(), auth.MustPrincipal(r.Context()), scheduleInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Bell schedule")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req scheduleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.UpdateSchedule(r.Context(), auth.MustPrincipal(r.Context()), id, scheduleInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Bell schedule")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if err := h.svc.DeleteSchedule(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)); err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) section(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.SectionTimetable(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveDraft(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req draftRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	slots := make([]SlotInput, len(req.Slots))
	for i, s := range req.Slots {
		pid, _ := uuid.Parse(s.PeriodID)
		slots[i] = SlotInput{Weekday: s.Weekday, PeriodID: pid, SubjectID: ptrID(s.SubjectID),
			EmployeeID: ptrID(s.EmployeeID), RoomID: ptrID(s.RoomID)}
	}
	out, err := h.svc.SaveDraft(r.Context(), auth.MustPrincipal(r.Context()), id, slots, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) discardDraft(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.DiscardDraft(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) publish(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req publishRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	var from *time.Time
	if req.EffectiveFrom != "" {
		d, _ := time.Parse(time.DateOnly, req.EffectiveFrom)
		from = &d
	}
	out, err := h.svc.Publish(r.Context(), auth.MustPrincipal(r.Context()), id, from, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) teacher(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Employee")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.TeacherWeek(r.Context(), auth.MustPrincipal(r.Context()), id, date)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) room(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Room")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.RoomWeek(r.Context(), auth.MustPrincipal(r.Context()), id, date)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) substitutionDay(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.SubstitutionDay(r.Context(), auth.MustPrincipal(r.Context()), branch, date)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) candidates(w http.ResponseWriter, r *http.Request) {
	slot, err := queryUUID(r, "slot_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if date == nil {
		httpx.Error(w, r, apperr.BadRequest("missing_date", "date is required."))
		return
	}
	out, err := h.svc.Candidates(r.Context(), auth.MustPrincipal(r.Context()), slot, *date)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) substitute(w http.ResponseWriter, r *http.Request) {
	var req substituteRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	in := SubstituteInput{Reason: req.Reason}
	in.SlotID, _ = uuid.Parse(req.SlotID)
	in.SubstituteID, _ = uuid.Parse(req.SubstituteEmployeeID)
	in.Date, _ = time.Parse(time.DateOnly, req.Date)
	out, err := h.svc.Substitute(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) removeSubstitution(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Substitution")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.RemoveSubstitution(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) lookups(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := queryUUID(r, "academic_year_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Lookups(r.Context(), auth.MustPrincipal(r.Context()), branch, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myTimetable(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	date, err := queryDate(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyTimetable(r.Context(), auth.MustPrincipal(r.Context()), id, date)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) teacherConstraints(w http.ResponseWriter, r *http.Request) {
	branch, err := queryUUID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	year, err := queryUUID(r, "academic_year_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.TeacherConstraints(r.Context(), auth.MustPrincipal(r.Context()), branch, year)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setTeacherConstraint(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Staff member")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req constraintRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	in := ConstraintInput{AcademicYearID: uuid.MustParse(req.AcademicYearID), MaxPeriodsPerDay: req.MaxPeriodsPerDay, Note: req.Note}
	for _, u := range req.Unavailable {
		in.Unavailable = append(in.Unavailable, struct {
			Weekday  int16
			PeriodID uuid.UUID
		}{u.Weekday, uuid.MustParse(u.PeriodID)})
	}
	out, err := h.svc.SetTeacherConstraint(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) generate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "Section")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req generateRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Generate(r.Context(), auth.MustPrincipal(r.Context()), id, GenerateInput{Mode: req.Mode}, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
