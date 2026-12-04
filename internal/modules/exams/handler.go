package exams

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

func noContent(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func urlID(r *http.Request, key, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, key))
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

func branchYear(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	b, err := queryUUID(r, "branch_id")
	if err != nil {
		return b, b, err
	}
	y, err := queryUUID(r, "academic_year_id")
	return b, y, err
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

func ptrDate(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	d, err := time.Parse(time.DateOnly, *s)
	if err != nil {
		return nil
	}
	return &d
}

func (h *handler) lookups(w http.ResponseWriter, r *http.Request) {
	b, y, err := branchYear(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Lookups(r.Context(), auth.MustPrincipal(r.Context()), b, y)
	reply(w, r, http.StatusOK, out, err)
}

// ── Grading scales and assessment types ─────────────────────────────────

func scaleInput(req scaleRequest) ScaleInput {
	in := ScaleInput{Name: req.Name, Type: req.Type, IsDefault: req.IsDefault}
	for _, b := range req.Bands {
		in.Bands = append(in.Bands, Band(b))
	}
	return in
}

func (h *handler) scales(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Scales(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createScale(w http.ResponseWriter, r *http.Request) {
	var req scaleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveScale(r.Context(), auth.MustPrincipal(r.Context()), nil, scaleInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateScale(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Grading scale")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req scaleRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveScale(r.Context(), auth.MustPrincipal(r.Context()), &id, scaleInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteScale(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Grading scale")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteScale(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) types(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Types(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createType(w http.ResponseWriter, r *http.Request) {
	var req typeRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveType(r.Context(), auth.MustPrincipal(r.Context()), nil, TypeInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateType(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Assessment type")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req typeRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveType(r.Context(), auth.MustPrincipal(r.Context()), &id, TypeInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteType(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Assessment type")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteType(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

// ── Exams ───────────────────────────────────────────────────────────────

func examInput(req examRequest) ExamInput {
	in := ExamInput{TermID: ptrID(req.TermID), Name: req.Name, StartDate: ptrDate(req.StartDate), EndDate: ptrDate(req.EndDate),
		GradingScaleID: ptrID(req.GradingScaleID), BlockDefaulters: req.BlockDefaulters, WithPapers: req.WithPapers}
	in.BranchID, _ = uuid.Parse(req.BranchID)
	in.AcademicYearID, _ = uuid.Parse(req.AcademicYearID)
	in.AssessmentTypeID, _ = uuid.Parse(req.AssessmentTypeID)
	for _, c := range req.ClassIDs {
		if id, err := uuid.Parse(c); err == nil {
			in.ClassIDs = append(in.ClassIDs, id)
		}
	}
	return in
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	b, y, err := branchYear(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.List(r.Context(), auth.MustPrincipal(r.Context()), b, y, r.URL.Query().Get("status"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var req examRequest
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
	out, err := h.svc.Create(r.Context(), auth.MustPrincipal(r.Context()), examInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Get(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) update(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req examRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Update(r.Context(), auth.MustPrincipal(r.Context()), id, examInput(req), audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.Delete(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) setStatus(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req statusRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SetStatus(r.Context(), auth.MustPrincipal(r.Context()), id, req.Status, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) savePapers(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req papersRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	papers := make([]PaperInput, 0, len(req.Papers))
	for _, pr := range req.Papers {
		pi := PaperInput{Date: ptrDate(pr.Date), StartTime: pr.StartTime, EndTime: pr.EndTime, RoomID: ptrID(pr.RoomID),
			MaxMarks: pr.MaxMarks, PassMarks: pr.PassMarks, Components: pr.Components}
		pi.ClassID, _ = uuid.Parse(pr.ClassID)
		pi.SubjectID, _ = uuid.Parse(pr.SubjectID)
		for _, v := range pr.Invigilators {
			e, _ := uuid.Parse(v.EmployeeID)
			pi.Invigilators = append(pi.Invigilators, InvigilatorInput{EmployeeID: e, RoomID: ptrID(v.RoomID)})
		}
		papers = append(papers, pi)
	}
	out, err := h.svc.SavePapers(r.Context(), auth.MustPrincipal(r.Context()), id, papers, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) approveAll(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.ApproveAll(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

// ── Marks ───────────────────────────────────────────────────────────────

func (h *handler) sheets(w http.ResponseWriter, r *http.Request) {
	b, y, err := branchYear(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Sheets(r.Context(), auth.MustPrincipal(r.Context()), b, y, r.URL.Query().Get("mine") == "true")
	reply(w, r, http.StatusOK, out, err)
}

func paperSection(r *http.Request) (uuid.UUID, uuid.UUID, error) {
	p, err := urlID(r, "id", "Paper")
	if err != nil {
		return p, p, err
	}
	s, err := urlID(r, "sectionId", "Section")
	return p, s, err
}

func (h *handler) sheet(w http.ResponseWriter, r *http.Request) {
	p, s, err := paperSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Sheet(r.Context(), auth.MustPrincipal(r.Context()), p, s)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveMarks(w http.ResponseWriter, r *http.Request) {
	p, s, err := paperSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req marksRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.SaveMarks(r.Context(), auth.MustPrincipal(r.Context()), p, s, req.Records, req.Submit, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) submit(w http.ResponseWriter, r *http.Request) {
	p, s, err := paperSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Submit(r.Context(), auth.MustPrincipal(r.Context()), p, s, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) approve(w http.ResponseWriter, r *http.Request) {
	p, s, err := paperSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Approve(r.Context(), auth.MustPrincipal(r.Context()), p, s, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) returnSheet(w http.ResponseWriter, r *http.Request) {
	p, s, err := paperSection(r)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var req returnRequest
	if !httpx.DecodeAndValidate(w, r, &req) {
		return
	}
	out, err := h.svc.Return(r.Context(), auth.MustPrincipal(r.Context()), p, s, req.Reason, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
