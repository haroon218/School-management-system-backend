package learning

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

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

func requiredUUID(r *http.Request, key string) (uuid.UUID, error) {
	id, err := queryUUID(r, key)
	if err != nil {
		return uuid.Nil, err
	}
	if id == nil {
		return uuid.Nil, apperr.BadRequest(key+"_required", key+" is required.")
	}
	return *id, nil
}

func (h *handler) planTargets(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.PlanTargets(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) syllabus(w http.ResponseWriter, r *http.Request) {
	var f SyllabusQuery
	var err error
	f.ClassID, err = requiredUUID(r, "class_id")
	if err == nil {
		f.SubjectID, err = requiredUUID(r, "subject_id")
	}
	if err == nil {
		f.SectionID, err = queryUUID(r, "section_id")
	}
	if err == nil {
		f.YearID, err = queryUUID(r, "academic_year_id")
	}
	var out Syllabus
	if err == nil {
		out, err = h.svc.Syllabus(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) coverage(w http.ResponseWriter, r *http.Request) {
	classID, err := queryUUID(r, "class_id")
	var sectionID, subjectID *uuid.UUID
	if err == nil {
		sectionID, err = queryUUID(r, "section_id")
	}
	if err == nil {
		subjectID, err = queryUUID(r, "subject_id")
	}
	var out []Coverage
	if err == nil {
		out, err = h.svc.Coverage(r.Context(), auth.MustPrincipal(r.Context()), classID, sectionID, subjectID)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createUnit(w http.ResponseWriter, r *http.Request) {
	var in unitRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateUnit(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateUnit(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errUnit)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in unitUpdateRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateUnit(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteUnit(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errUnit)
	if err == nil {
		err = h.svc.DeleteUnit(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) orderUnits(w http.ResponseWriter, r *http.Request) {
	var in orderRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.OrderUnits(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) copySyllabus(w http.ResponseWriter, r *http.Request) {
	var in copyRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CopySyllabus(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) plans(w http.ResponseWriter, r *http.Request) {
	var f PlanFilter
	var err error
	f.SectionID, err = queryUUID(r, "section_id")
	if err == nil {
		f.SubjectID, err = queryUUID(r, "subject_id")
	}
	if err == nil {
		f.From, err = queryDate(r, "from")
	}
	if err == nil {
		f.To, err = queryDate(r, "to")
	}
	if err == nil {
		switch st := r.URL.Query().Get("status"); st {
		case "", PlanPlanned, PlanDone, PlanSkipped:
			f.Status = st
		default:
			err = apperr.BadRequest("invalid_status", "status must be planned, done or skipped.")
		}
	}
	f.Mine = r.URL.Query().Get("mine") == "true"
	var out []LessonPlanSummary
	if err == nil {
		out, err = h.svc.Plans(r.Context(), auth.MustPrincipal(r.Context()), f)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) plan(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errPlan)
	var out LessonPlan
	if err == nil {
		out, err = h.svc.Plan(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createPlan(w http.ResponseWriter, r *http.Request) {
	var in planRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreatePlan(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updatePlan(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errPlan)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in planRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdatePlan(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) planStatus(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errPlan)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in planStatusRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetPlanStatus(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deletePlan(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errPlan)
	if err == nil {
		err = h.svc.DeletePlan(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}
