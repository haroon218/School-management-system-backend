package exams

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

type remarksRequest struct {
	TeacherRemarks   *string `json:"teacher_remarks"`
	PrincipalRemarks *string `json:"principal_remarks"`
}

type aggComponentRequest struct {
	ExamID string `json:"exam_id" validate:"required,uuid"`
	Weight Score  `json:"weight"`
}

type aggregationRequest struct {
	BranchID       string                `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID string                `json:"academic_year_id" validate:"omitempty,uuid"`
	Name           string                `json:"name" validate:"required,max=80"`
	ClassIDs       []string              `json:"class_ids" validate:"required,min=1,max=50,dive,uuid"`
	Components     []aggComponentRequest `json:"components" validate:"required,min=1,max=20,dive"`
	GradingScaleID *string               `json:"grading_scale_id" validate:"omitempty,uuid"`
}

func (req aggregationRequest) input() AggregationInput {
	in := AggregationInput{Name: req.Name, GradingScaleID: ptrID(req.GradingScaleID)}
	in.BranchID, _ = uuid.Parse(req.BranchID)
	in.AcademicYearID, _ = uuid.Parse(req.AcademicYearID)
	for _, c := range req.ClassIDs {
		in.ClassIDs = append(in.ClassIDs, uuid.MustParse(c))
	}
	for _, c := range req.Components {
		in.Components = append(in.Components, AggComponent{ExamID: uuid.MustParse(c.ExamID), Weight: c.Weight})
	}
	return in
}

// optUUID reads an optional UUID query parameter (uuid.Nil when absent).
func optUUID(r *http.Request, key string) (uuid.UUID, error) {
	if r.URL.Query().Get(key) == "" {
		return uuid.Nil, nil
	}
	return queryUUID(r, key)
}

func classSection(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	c, err := optUUID(r, "class_id")
	if err != nil {
		return c, c, err
	}
	s, err := optUUID(r, "section_id")
	return c, s, err
}

func (h *handler) examResults(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	c, s, err := classSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ExamResults(r.Context(), auth.MustPrincipal(r.Context()), id, c, s)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) computeExam(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ComputeExam(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) examResultAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", "Exam")
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		out, err := h.svc.ExamResultAction(r.Context(), auth.MustPrincipal(r.Context()), id, action, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) result(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Result(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setRemarks(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req remarksRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetRemarks(r.Context(), auth.MustPrincipal(r.Context()), id,
		RemarksInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) aggregations(w http.ResponseWriter, r *http.Request) {
	b, y, err := branchYear(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Aggregations(r.Context(), auth.MustPrincipal(r.Context()), b, y)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createAggregation(w http.ResponseWriter, r *http.Request) {
	var req aggregationRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	if req.BranchID == "" || req.AcademicYearID == "" {
		httpx.Error(w, r, apperr.Validation([]apperr.FieldError{fe("branch_id", "required", "Pick the branch and academic year.")}))
		return
	}
	out, err := h.svc.SaveAggregation(r.Context(), auth.MustPrincipal(r.Context()), uuid.Nil, req.input(), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateAggregation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Aggregation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req aggregationRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveAggregation(r.Context(), auth.MustPrincipal(r.Context()), id, req.input(), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteAggregation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Aggregation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteAggregation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) aggregationResults(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Aggregation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	c, s, err := classSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.AggregationResults(r.Context(), auth.MustPrincipal(r.Context()), id, c, s)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) computeAggregation(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Aggregation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ComputeAggregation(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) aggregationAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", "Aggregation")
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		out, err := h.svc.AggregationAction(r.Context(), auth.MustPrincipal(r.Context()), id, action, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}
