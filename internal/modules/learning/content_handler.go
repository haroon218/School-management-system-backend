package learning

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
)

func listReply[T any](w http.ResponseWriter, r *http.Request, out []T, meta httpx.ListMeta, err error) {
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.List(w, out, meta)
}

func (h *handler) contentTargets(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.ContentTargets(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

// ── Materials ──

func (h *handler) materials(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var f MaterialFilter
	if err == nil {
		f.ClassID, err = queryUUID(r, "class_id")
	}
	if err == nil {
		f.SubjectID, err = queryUUID(r, "subject_id")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Materials(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	listReply(w, r, out, meta, err)
}

func (h *handler) material(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errMaterial)
	var out Material
	if err == nil {
		out, err = h.svc.Material(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createMaterial(w http.ResponseWriter, r *http.Request) {
	var in materialRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateMaterial(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateMaterial(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errMaterial)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in materialRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateMaterial(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteMaterial(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errMaterial)
	if err == nil {
		err = h.svc.DeleteMaterial(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) materialFile(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errMaterial)
	var out Link
	if err == nil {
		out, err = h.svc.MaterialFile(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myMaterials(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var studentID uuid.UUID
	var subjectID *uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	if err == nil {
		subjectID, err = queryUUID(r, "subject_id")
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.MyMaterials(r.Context(), auth.MustPrincipal(r.Context()), studentID, subjectID, page)
	listReply(w, r, out, meta, err)
}

func (h *handler) myMaterialFile(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errMaterial)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	var out Link
	if err == nil {
		out, err = h.svc.MyMaterialFile(r.Context(), auth.MustPrincipal(r.Context()), id, studentID)
	}
	reply(w, r, http.StatusOK, out, err)
}

// ── Quizzes ──

func (h *handler) quizzes(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var f QuizFilter
	if err == nil {
		f.SectionID, err = queryUUID(r, "section_id")
	}
	if err == nil {
		f.SubjectID, err = queryUUID(r, "subject_id")
	}
	if err == nil {
		switch st := r.URL.Query().Get("status"); st {
		case "", StatusDraft, StatusPublished:
			f.Status = st
		default:
			err = apperr.BadRequest("invalid_status", "status must be draft or published.")
		}
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.Quizzes(r.Context(), auth.MustPrincipal(r.Context()), f, page)
	listReply(w, r, out, meta, err)
}

func (h *handler) quiz(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var out Quiz
	if err == nil {
		out, err = h.svc.Quiz(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) createQuiz(w http.ResponseWriter, r *http.Request) {
	var in quizRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.CreateQuiz(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) updateQuiz(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in quizRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.UpdateQuiz(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) publishQuiz(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var out Quiz
	if err == nil {
		out, err = h.svc.PublishQuiz(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) deleteQuiz(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	if err == nil {
		err = h.svc.DeleteQuiz(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	httpx.NoContent(w)
}

func (h *handler) quizRoster(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var out []QuizRosterEntry
	if err == nil {
		out, err = h.svc.QuizRoster(r.Context(), auth.MustPrincipal(r.Context()), id)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) studentAttempts(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = urlUUID(r, "studentID", errStudent)
	}
	var out []Attempt
	if err == nil {
		out, err = h.svc.StudentAttempts(r.Context(), auth.MustPrincipal(r.Context()), id, studentID)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myQuizzes(w http.ResponseWriter, r *http.Request) {
	page, err := httpx.ParsePage(r)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, meta, err := h.svc.MyQuizzes(r.Context(), auth.MustPrincipal(r.Context()), studentID, page)
	listReply(w, r, out, meta, err)
}

func (h *handler) myQuiz(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var studentID uuid.UUID
	if err == nil {
		studentID, err = student(r)
	}
	var out MyQuiz
	if err == nil {
		out, err = h.svc.MyQuiz(r.Context(), auth.MustPrincipal(r.Context()), id, studentID)
	}
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) startAttempt(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in startRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.StartAttempt(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveAttempt(w http.ResponseWriter, r *http.Request) {
	id, err := urlUUID(r, "id", errQuiz)
	var attemptID uuid.UUID
	if err == nil {
		attemptID, err = urlUUID(r, "attemptID", errAttempt)
	}
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in answersRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SaveAttempt(r.Context(), auth.MustPrincipal(r.Context()), id, attemptID, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
