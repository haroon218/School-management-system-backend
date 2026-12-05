package learning

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// mayEditQuiz: managers edit any quiz; teachers those of a section subject they teach, or that they set.
func mayEditQuiz(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sectionID, subjectID uuid.UUID, createdBy *uuid.UUID) (bool, error) {
	if p.Can(permContentManage) {
		return true, nil
	}
	if !p.Can(permContentAssign) {
		return false, nil
	}
	if createdBy != nil && *createdBy == p.UserID {
		return true, nil
	}
	return q.LnTeaches(ctx, sqlc.LnTeachesParams{TenantID: p.TenantID, SectionID: sectionID, SubjectID: subjectID, UserID: &p.UserID})
}

// QuizFilter narrows the quiz list.
type QuizFilter struct {
	SectionID, SubjectID *uuid.UUID
	Status               string
}

// Quizzes lists quizzes, latest opening first. Teachers without view see their own sections' quizzes.
func (s *Service) Quizzes(ctx context.Context, p *auth.Principal, f QuizFilter, page httpx.PageParams) ([]QuizSummary, httpx.ListMeta, error) {
	arg := sqlc.LnQuizListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, SectionID: f.SectionID, SubjectID: f.SubjectID,
		Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if !seesAllContent(p) {
		arg.TeacherID = &p.UserID
	}
	if page.Cursor != nil {
		arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []QuizSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnQuizList(ctx, arg)
		for _, r := range rows {
			out = append(out, QuizSummary(r))
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.OpensAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

func (s *Service) loadQuiz(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LnQuizRow, bool, error) {
	r, err := q.LnQuiz(ctx, sqlc.LnQuizParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, false, errQuiz
	}
	if err != nil {
		return r, false, err
	}
	edit, err := mayEditQuiz(ctx, q, p, r.SectionID, r.SubjectID, r.CreatedBy)
	if err != nil {
		return r, false, err
	}
	if !edit && !seesAllContent(p) {
		return r, false, errQuiz
	}
	return r, edit, nil
}

func questions(ctx context.Context, q *sqlc.Queries, tenantID, quizID uuid.UUID) ([]Question, error) {
	rows, err := q.LnQuestions(ctx, sqlc.LnQuestionsParams{TenantID: tenantID, QuizID: quizID})
	out := make([]Question, 0, len(rows))
	for _, r := range rows {
		var opts []string
		_ = json.Unmarshal(r.Options, &opts)
		if opts == nil {
			opts = []string{}
		}
		out = append(out, Question{ID: r.ID, Kind: r.Kind, Prompt: r.Prompt, Options: opts, Answer: r.Answer, Marks: r.Marks})
	}
	return out, err
}

func (s *Service) quizView(ctx context.Context, q *sqlc.Queries, r sqlc.LnQuizRow, edit bool) (Quiz, error) {
	qs, err := questions(ctx, q, r.TenantID, r.ID)
	return Quiz{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, AcademicYearID: r.AcademicYearID, SectionID: r.SectionID,
		SectionName: r.SectionName, ClassName: r.ClassName, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title,
		Instructions: r.Instructions, OpensAt: r.OpensAt, ClosesAt: r.ClosesAt, DurationMin: r.DurationMin,
		MaxAttempts: r.MaxAttempts, Shuffle: r.Shuffle, Status: r.Status, PublishedAt: r.PublishedAt, TotalMarks: r.TotalMarks,
		AttemptCount: r.AttemptCount, Questions: qs, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt, CanEdit: edit}, err
}

func (s *Service) reloadQuiz(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Quiz, error) {
	r, edit, err := s.loadQuiz(ctx, q, p, id)
	if err != nil {
		return Quiz{}, err
	}
	return s.quizView(ctx, q, r, edit)
}

// Quiz returns one quiz with its questions and answers.
func (s *Service) Quiz(ctx context.Context, p *auth.Principal, id uuid.UUID) (Quiz, error) {
	var out Quiz
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.reloadQuiz(ctx, q, p, id)
		return err
	})
	return out, err
}

type parsedQuiz struct {
	sectionID, subjectID uuid.UUID
	title                string
	instructions         *string
	opensAt, closesAt    time.Time
	durationMin          *int16
	maxAttempts          int16
	questions            []parsedQuestion // nil: keep
}

type parsedQuestion struct {
	kind, prompt string
	options      []byte
	answer       []byte
	marks        int16
}

func parseQuiz(in quizRequest) (parsedQuiz, error) {
	z := parsedQuiz{sectionID: uuid.MustParse(in.SectionID), subjectID: uuid.MustParse(in.SubjectID),
		title: strings.TrimSpace(in.Title), instructions: trimPtr(in.Instructions), maxAttempts: 1}
	if z.title == "" {
		return z, fieldErr("title", "required", "Enter a title.")
	}
	var err error
	if z.opensAt, err = time.Parse(time.RFC3339, in.OpensAt); err != nil {
		return z, fieldErr("opens_at", "datetime", "Must be a date and time (RFC 3339).")
	}
	if z.closesAt, err = time.Parse(time.RFC3339, in.ClosesAt); err != nil {
		return z, fieldErr("closes_at", "datetime", "Must be a date and time (RFC 3339).")
	}
	if !z.closesAt.After(z.opensAt) {
		return z, fieldErr("closes_at", "after_opens", "The quiz must close after it opens.")
	}
	if in.DurationMin != nil {
		d := int16(*in.DurationMin) //nolint:gosec // validated 1..300
		z.durationMin = &d
	}
	if in.MaxAttempts > 0 {
		z.maxAttempts = int16(in.MaxAttempts) //nolint:gosec // validated 1..10
	}
	if in.Questions != nil {
		z.questions = []parsedQuestion{}
		for i, qr := range in.Questions {
			opts, ans, err := checkQuestion(i, qr)
			if err != nil {
				return z, err
			}
			ob, _ := json.Marshal(opts)
			z.questions = append(z.questions, parsedQuestion{kind: qr.Kind, prompt: strings.TrimSpace(qr.Prompt), options: ob,
				answer: ans, marks: int16(qr.Marks)}) //nolint:gosec // validated 1..100
		}
	}
	return z, nil
}

// quizTarget checks the section and subject and the caller's right to set a quiz there.
func (s *Service) quizTarget(ctx context.Context, q *sqlc.Queries, p *auth.Principal, z parsedQuiz, createdBy *uuid.UUID) (sqlc.LnSectionRow, error) {
	sec, err := q.LnSection(ctx, sqlc.LnSectionParams{TenantID: p.TenantID, ID: z.sectionID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(sec.BranchID) {
		return sec, fieldErr("section_id", "not_found", "Choose a section.")
	}
	if err != nil {
		return sec, err
	}
	if sec.YearStatus == "closed" {
		return sec, errYearClosed
	}
	if _, err := q.LnClassSubject(ctx, sqlc.LnClassSubjectParams{TenantID: p.TenantID, ClassID: sec.ClassID,
		AcademicYearID: sec.AcademicYearID, SubjectID: z.subjectID}); database.IsNoRows(err) {
		return sec, fieldErr("subject_id", "not_taught", "This subject isn't taught in the section's class.")
	} else if err != nil {
		return sec, err
	}
	ok, err := mayEditQuiz(ctx, q, p, z.sectionID, z.subjectID, createdBy)
	if err != nil {
		return sec, err
	}
	if !ok {
		return sec, errNotYourContent
	}
	return sec, nil
}

func (s *Service) saveQuestions(ctx context.Context, q *sqlc.Queries, tenantID, quizID uuid.UUID, qs []parsedQuestion) error {
	if qs == nil {
		return nil
	}
	if err := q.LnDeleteQuestions(ctx, sqlc.LnDeleteQuestionsParams{TenantID: tenantID, QuizID: quizID}); err != nil {
		return err
	}
	for i, x := range qs {
		if err := q.LnInsertQuestion(ctx, sqlc.LnInsertQuestionParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
			QuizID: quizID, Sort: int16(i), Kind: x.kind, Prompt: x.prompt, Options: x.options, Answer: x.answer, //nolint:gosec // ≤ 100
			Marks: x.marks}); err != nil {
			return err
		}
	}
	return q.LnSetQuizTotal(ctx, sqlc.LnSetQuizTotalParams{TenantID: tenantID, ID: quizID})
}

// publishCheck: a quiz needs questions and must close in the future to be published.
func (s *Service) publishCheck(questionCount int, closesAt time.Time) error {
	if questionCount == 0 {
		return errNoQuestions
	}
	if !closesAt.After(s.clock.Now()) {
		return fieldErr("closes_at", "past", "The quiz must close in the future.")
	}
	return nil
}

// CreateQuiz sets a quiz as a draft, or publishes it at once.
func (s *Service) CreateQuiz(ctx context.Context, p *auth.Principal, in quizRequest, m audit.Meta) (Quiz, error) {
	z, err := parseQuiz(in)
	if err != nil {
		return Quiz{}, err
	}
	var out Quiz
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.quizTarget(ctx, q, p, z, nil)
		if err != nil {
			return err
		}
		if in.Publish {
			if err := s.publishCheck(len(z.questions), z.closesAt); err != nil {
				return err
			}
		}
		id := uuid.Must(uuid.NewV7())
		arg := sqlc.LnInsertQuizParams{ID: id, TenantID: p.TenantID, BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID,
			SectionID: z.sectionID, SubjectID: z.subjectID, Title: z.title, Instructions: z.instructions, OpensAt: z.opensAt,
			ClosesAt: z.closesAt, DurationMin: z.durationMin, MaxAttempts: z.maxAttempts, Shuffle: in.Shuffle,
			Status: StatusDraft, CreatedBy: &p.UserID}
		if in.Publish {
			now := s.clock.Now()
			arg.Status, arg.PublishedAt = StatusPublished, &now
		}
		if err := q.LnInsertQuiz(ctx, arg); err != nil {
			return err
		}
		if err := s.saveQuestions(ctx, q, p.TenantID, id, z.questions); err != nil {
			return err
		}
		if out, err = s.reloadQuiz(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "quiz", "learning.quiz.create", id, &sec.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateQuiz edits a quiz. Once a student has started it, its section, subject and questions stay.
func (s *Service) UpdateQuiz(ctx context.Context, p *auth.Principal, id uuid.UUID, in quizRequest, m audit.Meta) (Quiz, error) {
	z, err := parseQuiz(in)
	if err != nil {
		return Quiz{}, err
	}
	var out Quiz
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadQuiz(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYourContent
		}
		if r.AttemptCount > 0 && (z.questions != nil || r.SectionID != z.sectionID || r.SubjectID != z.subjectID) {
			return errQuizLocked
		}
		before, err := s.quizView(ctx, q, r, edit)
		if err != nil {
			return err
		}
		sec, err := s.quizTarget(ctx, q, p, z, r.CreatedBy)
		if err != nil {
			return err
		}
		count := int(r.QuestionCount)
		if z.questions != nil {
			count = len(z.questions)
		}
		if r.Status == StatusPublished || in.Publish {
			if count == 0 {
				return errNoQuestions
			}
		}
		if in.Publish && r.Status == StatusDraft {
			if err := s.publishCheck(count, z.closesAt); err != nil {
				return err
			}
		}
		if err := q.LnUpdateQuiz(ctx, sqlc.LnUpdateQuizParams{TenantID: p.TenantID, ID: id, SectionID: z.sectionID,
			SubjectID: z.subjectID, BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID, Title: z.title,
			Instructions: z.instructions, OpensAt: z.opensAt, ClosesAt: z.closesAt, DurationMin: z.durationMin,
			MaxAttempts: z.maxAttempts, Shuffle: in.Shuffle}); err != nil {
			return err
		}
		if err := s.saveQuestions(ctx, q, p.TenantID, id, z.questions); err != nil {
			return err
		}
		if in.Publish && r.Status == StatusDraft {
			if err := q.LnPublishQuiz(ctx, sqlc.LnPublishQuizParams{TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		if out, err = s.reloadQuiz(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "quiz", "learning.quiz.update", id, &sec.BranchID, before, out, m)
	})
	return out, err
}

// PublishQuiz opens a draft quiz to families.
func (s *Service) PublishQuiz(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Quiz, error) {
	var out Quiz
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadQuiz(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYourContent
		}
		if r.Status != StatusDraft {
			return errQuizPublished
		}
		if err := s.publishCheck(int(r.QuestionCount), r.ClosesAt); err != nil {
			return err
		}
		if err := q.LnPublishQuiz(ctx, sqlc.LnPublishQuizParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.reloadQuiz(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "quiz", "learning.quiz.publish", id, &r.BranchID,
			map[string]any{"status": r.Status}, map[string]any{"status": out.Status}, m)
	})
	return out, err
}

// DeleteQuiz removes a quiz nobody has started.
func (s *Service) DeleteQuiz(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadQuiz(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYourContent
		}
		if r.AttemptCount > 0 {
			return errHasAttempts
		}
		before, err := s.quizView(ctx, q, r, edit)
		if err != nil {
			return err
		}
		if err := q.LnDeleteQuiz(ctx, sqlc.LnDeleteQuizParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "quiz", "learning.quiz.delete", id, &r.BranchID, before, nil, m)
	})
}

// ── Attempts ──

// score marks an attempt's responses against the questions.
func score(qs []Question, answers []byte) int16 {
	resp := map[string]json.RawMessage{}
	_ = json.Unmarshal(answers, &resp)
	var total int16
	for _, x := range qs {
		if gradeOne(x.Kind, x.Answer, resp[x.ID.String()]) {
			total += x.Marks
		}
	}
	return total
}

// sweep submits attempts whose time ran out (with the answers saved before the deadline).
func (s *Service) sweep(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, quizID, studentID *uuid.UUID) error {
	rows, err := q.LnExpiredAttempts(ctx, sqlc.LnExpiredAttemptsParams{TenantID: tenantID, Cutoff: s.clock.Now().Add(-attemptGrace),
		QuizID: quizID, StudentID: studentID})
	if err != nil {
		return err
	}
	cache := map[uuid.UUID][]Question{}
	for _, a := range rows {
		qs, ok := cache[a.QuizID]
		if !ok {
			if qs, err = questions(ctx, q, tenantID, a.QuizID); err != nil {
				return err
			}
			cache[a.QuizID] = qs
		}
		sc, at := score(qs, a.Answers), a.DeadlineAt
		if err := q.LnFinishAttempt(ctx, sqlc.LnFinishAttemptParams{TenantID: tenantID, ID: a.ID, Answers: a.Answers,
			SubmittedAt: &at, Score: &sc}); err != nil {
			return err
		}
	}
	return nil
}

// attemptView builds an attempt; withQuestions adds the questions in the attempt's order, and review the marking.
func attemptView(a sqlc.QuizAttempt, qs []Question, total int16, withQuestions, review bool) Attempt {
	out := Attempt{ID: a.ID, StudentID: a.StudentID, AttemptNo: a.AttemptNo, StartedAt: a.StartedAt, DeadlineAt: a.DeadlineAt,
		SubmittedAt: a.SubmittedAt, Score: a.Score, TotalMarks: total}
	if !withQuestions && !review {
		return out
	}
	resp := map[string]json.RawMessage{}
	_ = json.Unmarshal(a.Answers, &resp)
	byID := map[uuid.UUID]Question{}
	for _, x := range qs {
		byID[x.ID] = x
	}
	order := a.QuestionOrder
	if len(order) == 0 {
		for _, x := range qs {
			order = append(order, x.ID)
		}
	}
	out.Questions = []AttemptQuestion{}
	for _, id := range order {
		x, ok := byID[id]
		if !ok {
			continue
		}
		aq := AttemptQuestion{ID: x.ID, Kind: x.Kind, Prompt: x.Prompt, Options: x.Options, Marks: x.Marks, Response: resp[id.String()]}
		if review {
			ok := gradeOne(x.Kind, x.Answer, aq.Response)
			var aw int16
			if ok {
				aw = x.Marks
			}
			aq.Correct, aq.Awarded, aq.Answer = &ok, &aw, x.Answer
		}
		out.Questions = append(out.Questions, aq)
	}
	return out
}

// QuizRoster lists the section's students and how they did.
func (s *Service) QuizRoster(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]QuizRosterEntry, error) {
	out := []QuizRosterEntry{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, _, err := s.loadQuiz(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.sweep(ctx, q, p.TenantID, &id, nil); err != nil {
			return err
		}
		rows, err := q.LnQuizRoster(ctx, sqlc.LnQuizRosterParams{TenantID: p.TenantID, SectionID: &r.SectionID, QuizID: id})
		for _, x := range rows {
			e := QuizRosterEntry{StudentID: x.StudentID, AdmissionNo: x.AdmissionNo, FullName: x.FullName, RollNo: x.RollNo,
				Attempts: x.Attempts, InProgress: x.InProgress}
			if x.BestScore >= 0 {
				b := x.BestScore
				e.BestScore = &b
			}
			if x.LastSubmittedAt.Unix() > 0 {
				t := x.LastSubmittedAt
				e.LastSubmittedAt = &t
			}
			out = append(out, e)
		}
		return err
	})
	return out, err
}

// StudentAttempts returns one student's attempts at a quiz with their answers marked.
func (s *Service) StudentAttempts(ctx context.Context, p *auth.Principal, id, studentID uuid.UUID) ([]Attempt, error) {
	out := []Attempt{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, _, err := s.loadQuiz(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.sweep(ctx, q, p.TenantID, &id, &studentID); err != nil {
			return err
		}
		qs, err := questions(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		rows, err := q.LnAttempts(ctx, sqlc.LnAttemptsParams{TenantID: p.TenantID, QuizID: id, StudentID: studentID})
		for _, a := range rows {
			out = append(out, attemptView(a, qs, r.TotalMarks, false, a.SubmittedAt != nil))
		}
		return err
	})
	return out, err
}

// ── Families ──

// MyQuizzes lists the published quizzes of a child's current section, latest opening first.
func (s *Service) MyQuizzes(ctx context.Context, p *auth.Principal, studentID uuid.UUID, page httpx.PageParams) ([]MyQuizSummary, httpx.ListMeta, error) {
	out := []MyQuizSummary{}
	now := s.clock.Now()
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.child(ctx, q, p, studentID)
		if err != nil || c.SectionID == nil {
			return err
		}
		if err := s.sweep(ctx, q, p.TenantID, nil, &studentID); err != nil {
			return err
		}
		arg := sqlc.LnMyQuizzesParams{TenantID: p.TenantID, SectionID: *c.SectionID, StudentID: studentID,
			Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
		if page.Cursor != nil {
			arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.LnMyQuizzes(ctx, arg)
		for _, r := range rows {
			x := MyQuizSummary{ID: r.ID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title, OpensAt: r.OpensAt,
				ClosesAt: r.ClosesAt, DurationMin: r.DurationMin, MaxAttempts: r.MaxAttempts, TotalMarks: r.TotalMarks,
				QuestionCount: r.QuestionCount, Attempts: r.Attempts,
				State: quizState(now, r.OpensAt, r.ClosesAt, int(r.Attempts), int(r.MaxAttempts), r.InProgress)}
			if r.BestScore >= 0 {
				b := r.BestScore
				x.BestScore = &b
			}
			out = append(out, x)
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.OpensAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// myQuiz loads a published quiz of the child's section (or one they already attempted).
func (s *Service) myQuiz(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id, studentID uuid.UUID) (sqlc.LnQuizRow, error) {
	c, err := s.child(ctx, q, p, studentID)
	if err != nil {
		return sqlc.LnQuizRow{}, err
	}
	r, err := q.LnQuiz(ctx, sqlc.LnQuizParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && r.Status != StatusPublished {
		return r, errQuiz
	}
	if err != nil {
		return r, err
	}
	if c.SectionID == nil || *c.SectionID != r.SectionID {
		rows, err := q.LnAttempts(ctx, sqlc.LnAttemptsParams{TenantID: p.TenantID, QuizID: id, StudentID: studentID})
		if err != nil {
			return r, err
		}
		if len(rows) == 0 {
			return r, errQuiz
		}
	}
	return r, nil
}

func (s *Service) myQuizView(ctx context.Context, q *sqlc.Queries, r sqlc.LnQuizRow, studentID uuid.UUID) (MyQuiz, error) {
	now := s.clock.Now()
	qs, err := questions(ctx, q, r.TenantID, r.ID)
	if err != nil {
		return MyQuiz{}, err
	}
	rows, err := q.LnAttempts(ctx, sqlc.LnAttemptsParams{TenantID: r.TenantID, QuizID: r.ID, StudentID: studentID})
	if err != nil {
		return MyQuiz{}, err
	}
	review := !now.Before(r.ClosesAt)
	out := MyQuiz{ID: r.ID, SubjectName: r.SubjectName, SectionName: r.SectionName, ClassName: r.ClassName, Title: r.Title,
		Instructions: r.Instructions, OpensAt: r.OpensAt, ClosesAt: r.ClosesAt, DurationMin: r.DurationMin,
		MaxAttempts: r.MaxAttempts, TotalMarks: r.TotalMarks, QuestionCount: r.QuestionCount, Attempts: []Attempt{}, Review: review}
	for _, a := range rows {
		if a.SubmittedAt == nil {
			v := attemptView(a, qs, r.TotalMarks, true, false)
			out.Current = &v
			continue
		}
		out.Attempts = append(out.Attempts, attemptView(a, qs, r.TotalMarks, false, review))
	}
	out.State = quizState(now, r.OpensAt, r.ClosesAt, len(rows), int(r.MaxAttempts), out.Current != nil)
	out.CanStart = out.State == QuizOpen
	return out, nil
}

// MyQuiz returns a quiz for a child: attempts so far, the one in progress, and the marking once it closes.
func (s *Service) MyQuiz(ctx context.Context, p *auth.Principal, id, studentID uuid.UUID) (MyQuiz, error) {
	var out MyQuiz
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.myQuiz(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		if err := s.sweep(ctx, q, p.TenantID, &id, &studentID); err != nil {
			return err
		}
		out, err = s.myQuizView(ctx, q, r, studentID)
		return err
	})
	return out, err
}

// StartAttempt starts (or resumes) the child's attempt while the quiz is open and attempts remain.
func (s *Service) StartAttempt(ctx context.Context, p *auth.Principal, id uuid.UUID, in startRequest, m audit.Meta) (MyQuiz, error) {
	studentID := uuid.MustParse(in.StudentID)
	var out MyQuiz
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.myQuiz(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		if err := s.sweep(ctx, q, p.TenantID, &id, &studentID); err != nil {
			return err
		}
		rows, err := q.LnAttempts(ctx, sqlc.LnAttemptsParams{TenantID: p.TenantID, QuizID: id, StudentID: studentID})
		if err != nil {
			return err
		}
		for _, a := range rows {
			if a.SubmittedAt == nil { // resume
				out, err = s.myQuizView(ctx, q, r, studentID)
				return err
			}
		}
		now := s.clock.Now()
		if now.Before(r.OpensAt) || !now.Before(r.ClosesAt) {
			return errQuizNotOpen
		}
		if len(rows) >= int(r.MaxAttempts) {
			return errNoAttemptsLeft
		}
		qs, err := questions(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		order := make([]uuid.UUID, 0, len(qs))
		for _, x := range qs {
			order = append(order, x.ID)
		}
		if r.Shuffle {
			rand.Shuffle(len(order), func(i, j int) { order[i], order[j] = order[j], order[i] })
		}
		aid := uuid.Must(uuid.NewV7())
		if err := q.LnInsertAttempt(ctx, sqlc.LnInsertAttemptParams{ID: aid, TenantID: p.TenantID, QuizID: id, StudentID: studentID,
			AttemptNo: int16(len(rows) + 1), StartedBy: &p.UserID, StartedAt: now, //nolint:gosec // ≤ 10
			DeadlineAt: deadline(now, r.ClosesAt, r.DurationMin), QuestionOrder: order}); err != nil {
			return err
		}
		if out, err = s.myQuizView(ctx, q, r, studentID); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "quiz_attempt", "learning.quiz.start", aid, &r.BranchID, nil,
			map[string]any{"quiz_id": id, "student_id": studentID, "attempt_no": len(rows) + 1}, m)
	})
	return out, err
}

// SaveAttempt saves the child's answers, and submits and marks them when submit is set. After the deadline
// (plus a short grace) the attempt is submitted with the answers saved before, and time_up is returned.
func (s *Service) SaveAttempt(ctx context.Context, p *auth.Principal, id, attemptID uuid.UUID, in answersRequest, m audit.Meta) (MyQuiz, error) {
	studentID := uuid.MustParse(in.StudentID)
	var out MyQuiz
	timeUp := false
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.myQuiz(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		a, err := q.LnAttempt(ctx, sqlc.LnAttemptParams{TenantID: p.TenantID, ID: attemptID})
		if database.IsNoRows(err) || err == nil && (a.QuizID != id || a.StudentID != studentID) {
			return errAttempt
		}
		if err != nil {
			return err
		}
		if a.SubmittedAt != nil {
			return errAttemptDone
		}
		now := s.clock.Now()
		if now.After(a.DeadlineAt.Add(attemptGrace)) {
			timeUp = true
			return s.sweep(ctx, q, p.TenantID, &id, &studentID)
		}
		qs, err := questions(ctx, q, p.TenantID, id)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, 0, len(qs))
		for _, x := range qs {
			ids = append(ids, x.ID)
		}
		kept, err := keepResponses(in.Answers, ids)
		if err != nil {
			return err
		}
		answers, _ := json.Marshal(kept)
		if in.Submit {
			sc := score(qs, answers)
			if err := q.LnFinishAttempt(ctx, sqlc.LnFinishAttemptParams{TenantID: p.TenantID, ID: attemptID, Answers: answers,
				SubmittedAt: &now, Score: &sc}); err != nil {
				return err
			}
			if err := s.contentAudit(ctx, tx, p, "quiz_attempt", "learning.quiz.submit", attemptID, &r.BranchID, nil,
				map[string]any{"score": sc, "total": r.TotalMarks}, m); err != nil {
				return err
			}
		} else if err := q.LnSaveAnswers(ctx, sqlc.LnSaveAnswersParams{TenantID: p.TenantID, ID: attemptID, Answers: answers}); err != nil {
			return err
		}
		out, err = s.myQuizView(ctx, q, r, studentID)
		return err
	})
	if err == nil && timeUp {
		return MyQuiz{}, errTimeUp
	}
	return out, err
}
