package exams

import (
	"mime"
	"net/http"
	"strconv"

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
	Kind           string                `json:"kind"`
}

func (req aggregationRequest) input() AggregationInput {
	in := AggregationInput{Name: req.Name, GradingScaleID: ptrID(req.GradingScaleID), Kind: req.Kind}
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

type coRequest struct {
	SectionID string  `json:"section_id" validate:"required,uuid"`
	TermID    *string `json:"term_id" validate:"omitempty,uuid"`
	Records   []struct {
		EnrollmentID string            `json:"enrollment_id" validate:"required,uuid"`
		Grades       map[string]string `json:"grades"`
	} `json:"records" validate:"required,max=200,dive"`
}

func sendPDF(w http.ResponseWriter, r *http.Request, b []byte, name string, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(b)
}

func (h *handler) reportCard(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ReportCard(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) reportCardPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.ReportCardPDF(r.Context(), auth.MustPrincipal(r.Context()), id)
	sendPDF(w, r, b, name, err)
}

func (h *handler) sectionCardsPDF(exam bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		what := "Aggregation"
		if exam {
			what = "Exam"
		}
		id, err := urlID(r, "id", what)
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		sec, err := queryUUID(r, "section_id")
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		examID, aggID := id, uuid.Nil
		if !exam {
			examID, aggID = uuid.Nil, id
		}
		b, name, err := h.svc.SectionReportCardsPDF(r.Context(), auth.MustPrincipal(r.Context()), examID, aggID, sec)
		sendPDF(w, r, b, name, err)
	}
}

func (h *handler) coScholastic(w http.ResponseWriter, r *http.Request) {
	sec, err := queryUUID(r, "section_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	term, err := optUUID(r, "term_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.CoScholastic(r.Context(), auth.MustPrincipal(r.Context()), sec, nilUUID(term))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveCoScholastic(w http.ResponseWriter, r *http.Request) {
	var req coRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	recs := make([]CoRecord, len(req.Records))
	for i, rc := range req.Records {
		recs[i] = CoRecord{EnrollmentID: uuid.MustParse(rc.EnrollmentID), Grades: rc.Grades}
	}
	out, err := h.svc.SaveCoScholastic(r.Context(), auth.MustPrincipal(r.Context()), uuid.MustParse(req.SectionID),
		ptrID(req.TermID), recs, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) promotion(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Aggregation")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Promotion(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

// ── Families ─────────────────────────────────────────────────────────────

func (h *handler) myResults(w http.ResponseWriter, r *http.Request) {
	id, err := queryUUID(r, "student_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyResults(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) studentResults(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Student")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.StudentResults(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myResult(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyResult(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myReportCard(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyReportCard(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myReportCardPDF(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	b, name, err := h.svc.MyReportCardPDF(r.Context(), auth.MustPrincipal(r.Context()), id)
	sendPDF(w, r, b, name, err)
}

// analysis: GET /exams/{id}/analysis?class_id&section_id&compare_exam_id&weak_below (E6).
func (h *handler) analysis(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	in := AnalysisInput{}
	if in.ClassID, in.SectionID, err = classSection(r); err == nil {
		in.CompareID, err = optUUID(r, "compare_exam_id")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	if v := r.URL.Query().Get("weak_below"); v != "" {
		n, convErr := strconv.Atoi(v)
		if convErr != nil || n < 1 || n > 100 {
			httpx.Error(w, r, apperr.Validation([]apperr.FieldError{fe("weak_below", "range", "Use a whole percentage from 1 to 100.")}))
			return
		}
		in.WeakBelow = Score(n * 100)
	}
	out, err := h.svc.ExamAnalysis(r.Context(), auth.MustPrincipal(r.Context()), id, in)
	reply(w, r, http.StatusOK, out, err)
}
