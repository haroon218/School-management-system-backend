package learning

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Study materials and quizzes (3.11, D057).

const (
	permContentView   = "learning.content.view"
	permContentAssign = "learning.content.assign"
	permContentManage = "learning.content.manage"

	ownerMaterial = "study_material"

	KindFile = "file"
	KindLink = "link"
	KindNote = "note"

	QMCQ       = "mcq"
	QMulti     = "multi"
	QTrueFalse = "true_false"
	QShort     = "short"

	// Quiz states for families.
	QuizUpcoming   = "upcoming"
	QuizOpen       = "open"
	QuizInProgress = "in_progress"
	QuizDone       = "done" // every attempt used while the quiz is still open
	QuizClosed     = "closed"

	// attemptGrace absorbs network delay on the last save before the deadline.
	attemptGrace = 30 * time.Second
	maxResponse  = 2000
)

var (
	errMaterial       = apperr.NotFound("Study material")
	errQuiz           = apperr.NotFound("Quiz")
	errAttempt        = apperr.NotFound("Attempt")
	errNotYourContent = apperr.ForbiddenCode("not_your_class", "You can only add content for the classes and subjects you teach.")
	errQuizPublished  = apperr.Conflict("already_published", "This quiz is already published.")
	errNoQuestions    = apperr.Rule("no_questions", "Add at least one question before publishing.")
	errQuizLocked     = apperr.Conflict("quiz_locked", "Students have started this quiz; its questions and section can't change.")
	errHasAttempts    = apperr.Conflict("has_attempts", "Students have taken this quiz; it can't be deleted.")
	errQuizNotOpen    = apperr.Rule("quiz_not_open", "This quiz isn't open right now.")
	errNoAttemptsLeft = apperr.Rule("no_attempts_left", "All attempts have been used.")
	errTimeUp         = apperr.Rule("time_up", "Time is up; the answers saved before the deadline were submitted.")
	errAttemptDone    = apperr.Conflict("attempt_submitted", "This attempt has already been submitted.")
)

// Material is a study material of a class subject.
type Material struct {
	ID            uuid.UUID   `json:"id"`
	BranchID      uuid.UUID   `json:"branch_id"`
	ClassID       uuid.UUID   `json:"class_id"`
	ClassName     string      `json:"class_name"`
	SubjectID     uuid.UUID   `json:"subject_id"`
	SubjectName   string      `json:"subject_name"`
	Title         string      `json:"title"`
	Description   *string     `json:"description"`
	Kind          string      `json:"kind"`
	File          *Attachment `json:"file"`
	URL           *string     `json:"url"`
	Body          *string     `json:"body,omitempty"` // notes; left out of lists
	Published     bool        `json:"published"`
	CreatedByName string      `json:"created_by_name"`
	CreatedAt     time.Time   `json:"created_at"`
	CanEdit       bool        `json:"can_edit"`
}

// MyMaterial is a family's view of a published material.
type MyMaterial struct {
	ID          uuid.UUID   `json:"id"`
	SubjectID   uuid.UUID   `json:"subject_id"`
	SubjectName string      `json:"subject_name"`
	Title       string      `json:"title"`
	Description *string     `json:"description"`
	Kind        string      `json:"kind"`
	File        *Attachment `json:"file"`
	URL         *string     `json:"url"`
	Body        *string     `json:"body"`
	CreatedAt   time.Time   `json:"created_at"`
}

// Question is a quiz question; Answer is only shown to staff who can see the quiz.
type Question struct {
	ID      uuid.UUID       `json:"id"`
	Kind    string          `json:"kind"`
	Prompt  string          `json:"prompt"`
	Options []string        `json:"options"`
	Answer  json.RawMessage `json:"answer,omitempty"`
	Marks   int16           `json:"marks"`
}

// QuizSummary is a row of the staff quiz list.
type QuizSummary struct {
	ID            uuid.UUID `json:"id"`
	BranchID      uuid.UUID `json:"branch_id"`
	SectionID     uuid.UUID `json:"section_id"`
	SectionName   string    `json:"section_name"`
	ClassName     string    `json:"class_name"`
	SubjectID     uuid.UUID `json:"subject_id"`
	SubjectName   string    `json:"subject_name"`
	Title         string    `json:"title"`
	OpensAt       time.Time `json:"opens_at"`
	ClosesAt      time.Time `json:"closes_at"`
	DurationMin   *int16    `json:"duration_min"`
	MaxAttempts   int16     `json:"max_attempts"`
	Status        string    `json:"status"`
	TotalMarks    int16     `json:"total_marks"`
	QuestionCount int32     `json:"question_count"`
	TakenCount    int32     `json:"taken_count"`
	StudentCount  int32     `json:"student_count"`
}

// Quiz is one quiz with its questions.
type Quiz struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	BranchName     string     `json:"branch_name"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	SectionID      uuid.UUID  `json:"section_id"`
	SectionName    string     `json:"section_name"`
	ClassName      string     `json:"class_name"`
	SubjectID      uuid.UUID  `json:"subject_id"`
	SubjectName    string     `json:"subject_name"`
	Title          string     `json:"title"`
	Instructions   *string    `json:"instructions"`
	OpensAt        time.Time  `json:"opens_at"`
	ClosesAt       time.Time  `json:"closes_at"`
	DurationMin    *int16     `json:"duration_min"`
	MaxAttempts    int16      `json:"max_attempts"`
	Shuffle        bool       `json:"shuffle"`
	Status         string     `json:"status"`
	PublishedAt    *time.Time `json:"published_at"`
	TotalMarks     int16      `json:"total_marks"`
	AttemptCount   int32      `json:"attempt_count"`
	Questions      []Question `json:"questions"`
	CreatedByName  string     `json:"created_by_name"`
	CreatedAt      time.Time  `json:"created_at"`
	CanEdit        bool       `json:"can_edit"`
}

// QuizRosterEntry is a student of the section and their attempts.
type QuizRosterEntry struct {
	StudentID       uuid.UUID  `json:"student_id"`
	AdmissionNo     string     `json:"admission_no"`
	FullName        string     `json:"full_name"`
	RollNo          string     `json:"roll_no"`
	Attempts        int32      `json:"attempts"`
	BestScore       *int16     `json:"best_score"`
	LastSubmittedAt *time.Time `json:"last_submitted_at"`
	InProgress      bool       `json:"in_progress"`
}

// AttemptQuestion is a question as asked in an attempt; Correct, Awarded and Answer appear on review.
type AttemptQuestion struct {
	ID       uuid.UUID       `json:"id"`
	Kind     string          `json:"kind"`
	Prompt   string          `json:"prompt"`
	Options  []string        `json:"options"`
	Marks    int16           `json:"marks"`
	Response json.RawMessage `json:"response"`
	Correct  *bool           `json:"correct,omitempty"`
	Awarded  *int16          `json:"awarded,omitempty"`
	Answer   json.RawMessage `json:"answer,omitempty"`
}

// Attempt is one try at a quiz. Questions are present while it is in progress, and on review.
type Attempt struct {
	ID          uuid.UUID         `json:"id"`
	StudentID   uuid.UUID         `json:"student_id"`
	AttemptNo   int16             `json:"attempt_no"`
	StartedAt   time.Time         `json:"started_at"`
	DeadlineAt  time.Time         `json:"deadline_at"`
	SubmittedAt *time.Time        `json:"submitted_at"`
	Score       *int16            `json:"score"`
	TotalMarks  int16             `json:"total_marks"`
	Questions   []AttemptQuestion `json:"questions,omitempty"`
}

// MyQuizSummary is a family's view of a quiz in the list.
type MyQuizSummary struct {
	ID            uuid.UUID `json:"id"`
	SubjectID     uuid.UUID `json:"subject_id"`
	SubjectName   string    `json:"subject_name"`
	Title         string    `json:"title"`
	OpensAt       time.Time `json:"opens_at"`
	ClosesAt      time.Time `json:"closes_at"`
	DurationMin   *int16    `json:"duration_min"`
	MaxAttempts   int16     `json:"max_attempts"`
	TotalMarks    int16     `json:"total_marks"`
	QuestionCount int32     `json:"question_count"`
	Attempts      int32     `json:"attempts"`
	BestScore     *int16    `json:"best_score"`
	State         string    `json:"state"`
}

// MyQuiz is a family's view of one quiz: past attempts, the attempt in progress, and the review once it closes.
type MyQuiz struct {
	ID            uuid.UUID `json:"id"`
	SubjectName   string    `json:"subject_name"`
	SectionName   string    `json:"section_name"`
	ClassName     string    `json:"class_name"`
	Title         string    `json:"title"`
	Instructions  *string   `json:"instructions"`
	OpensAt       time.Time `json:"opens_at"`
	ClosesAt      time.Time `json:"closes_at"`
	DurationMin   *int16    `json:"duration_min"`
	MaxAttempts   int16     `json:"max_attempts"`
	TotalMarks    int16     `json:"total_marks"`
	QuestionCount int32     `json:"question_count"`
	State         string    `json:"state"`
	Attempts      []Attempt `json:"attempts"`
	Current       *Attempt  `json:"current"`
	CanStart      bool      `json:"can_start"`
	// Review: answers and marking are shown once the quiz has closed.
	Review bool `json:"review"`
}

// ── Requests ──

type materialRequest struct {
	ClassID     string  `json:"class_id" validate:"required,uuid"`
	SubjectID   string  `json:"subject_id" validate:"required,uuid"`
	Title       string  `json:"title" validate:"required,max=200"`
	Description *string `json:"description" validate:"omitempty,max=2000"`
	Kind        string  `json:"kind" validate:"required,oneof=file link note"`
	FileID      *string `json:"file_id" validate:"omitempty,uuid"`
	URL         *string `json:"url" validate:"omitempty,max=2000"`
	Body        *string `json:"body" validate:"omitempty,max=20000"`
	Published   bool    `json:"published"`
}

type questionRequest struct {
	Kind    string          `json:"kind" validate:"required,oneof=mcq multi true_false short"`
	Prompt  string          `json:"prompt" validate:"required,max=2000"`
	Options []string        `json:"options" validate:"max=10,dive,max=500"`
	Answer  json.RawMessage `json:"answer"`
	Marks   int             `json:"marks" validate:"min=1,max=100"`
}

type quizRequest struct {
	SectionID    string  `json:"section_id" validate:"required,uuid"`
	SubjectID    string  `json:"subject_id" validate:"required,uuid"`
	Title        string  `json:"title" validate:"required,max=200"`
	Instructions *string `json:"instructions" validate:"omitempty,max=2000"`
	OpensAt      string  `json:"opens_at" validate:"required"`
	ClosesAt     string  `json:"closes_at" validate:"required"`
	DurationMin  *int    `json:"duration_min" validate:"omitempty,min=1,max=300"`
	MaxAttempts  int     `json:"max_attempts" validate:"omitempty,min=1,max=10"`
	Shuffle      bool    `json:"shuffle"`
	// Questions replaces every question; leave it out (null) to keep them.
	Questions []questionRequest `json:"questions" validate:"max=100,dive"`
	Publish   bool              `json:"publish"`
}

type startRequest struct {
	StudentID string `json:"student_id" validate:"required,uuid"`
}

type answersRequest struct {
	StudentID string                     `json:"student_id" validate:"required,uuid"`
	Answers   map[string]json.RawMessage `json:"answers" validate:"max=100"`
	Submit    bool                       `json:"submit"`
}

// ── Rules ──

// checkMaterial validates what a material of its kind needs and drops the other fields.
func checkMaterial(in *materialRequest) error {
	in.Description = trimPtr(in.Description)
	switch in.Kind {
	case KindFile:
		in.URL, in.Body = nil, nil
		if in.FileID == nil {
			return fieldErr("file_id", "required", "Attach a file.")
		}
	case KindLink:
		in.FileID, in.Body = nil, nil
		in.URL = trimPtr(in.URL)
		if in.URL == nil {
			return fieldErr("url", "required", "Enter a link.")
		}
		u, err := url.Parse(*in.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fieldErr("url", "url", "Enter a web address starting with http:// or https://.")
		}
	case KindNote:
		in.FileID, in.URL = nil, nil
		in.Body = trimPtr(in.Body)
		if in.Body == nil {
			return fieldErr("body", "required", "Write the note.")
		}
	}
	return nil
}

func normShort(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// checkQuestion validates a question and returns its options and answer in stored form.
func checkQuestion(i int, q questionRequest) ([]string, []byte, error) {
	field := func(f string) string { return fmt.Sprintf("questions[%d].%s", i, f) }
	bad := func(f, msg string) ([]string, []byte, error) { return nil, nil, fieldErr(field(f), "invalid", msg) }
	if strings.TrimSpace(q.Prompt) == "" {
		return bad("prompt", "Enter the question.")
	}
	opts := make([]string, 0, len(q.Options))
	for _, o := range q.Options {
		opts = append(opts, strings.TrimSpace(o))
	}
	switch q.Kind {
	case QMCQ, QMulti:
		if len(opts) < 2 || slices.Contains(opts, "") {
			return bad("options", "Give at least two options, none empty.")
		}
		if q.Kind == QMCQ {
			var a int
			if json.Unmarshal(q.Answer, &a) != nil || a < 0 || a >= len(opts) {
				return bad("answer", "Mark the correct option.")
			}
			b, _ := json.Marshal(a)
			return opts, b, nil
		}
		var a []int
		if json.Unmarshal(q.Answer, &a) != nil || len(a) == 0 {
			return bad("answer", "Mark at least one correct option.")
		}
		a = sortedSet(a)
		if a[0] < 0 || a[len(a)-1] >= len(opts) {
			return bad("answer", "Mark at least one correct option.")
		}
		b, _ := json.Marshal(a)
		return opts, b, nil
	case QTrueFalse:
		var a bool
		if json.Unmarshal(q.Answer, &a) != nil {
			return bad("answer", "Choose true or false.")
		}
		b, _ := json.Marshal(a)
		return []string{}, b, nil
	default: // short
		var a []string
		if json.Unmarshal(q.Answer, &a) != nil {
			return bad("answer", "Give at least one accepted answer.")
		}
		out := []string{}
		for _, s := range a {
			if s = strings.TrimSpace(s); s != "" && len(s) <= 200 && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		if len(out) == 0 || len(out) > 10 {
			return bad("answer", "Give between one and ten accepted answers.")
		}
		b, _ := json.Marshal(out)
		return []string{}, b, nil
	}
}

func sortedSet(a []int) []int {
	out := slices.Clone(a)
	slices.Sort(out)
	return slices.Compact(out)
}

// gradeOne reports whether a response matches the stored answer. Short answers ignore case and extra spaces.
func gradeOne(kind string, answer, resp json.RawMessage) bool {
	if len(resp) == 0 || bytes.Equal(resp, []byte("null")) {
		return false
	}
	switch kind {
	case QMCQ:
		var a, r int
		return json.Unmarshal(answer, &a) == nil && json.Unmarshal(resp, &r) == nil && a == r
	case QMulti:
		var a, r []int
		return json.Unmarshal(answer, &a) == nil && json.Unmarshal(resp, &r) == nil && slices.Equal(sortedSet(a), sortedSet(r))
	case QTrueFalse:
		var a, r bool
		return json.Unmarshal(answer, &a) == nil && json.Unmarshal(resp, &r) == nil && a == r
	case QShort:
		var a []string
		var r string
		if json.Unmarshal(answer, &a) != nil || json.Unmarshal(resp, &r) != nil {
			return false
		}
		n := normShort(r)
		return n != "" && slices.ContainsFunc(a, func(s string) bool { return normShort(s) == n })
	}
	return false
}

// keepResponses keeps responses to the quiz's questions, each of a sane size.
func keepResponses(in map[string]json.RawMessage, ids []uuid.UUID) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	for k, v := range in {
		id, err := uuid.Parse(k)
		if err != nil || !slices.Contains(ids, id) {
			continue
		}
		if len(v) > maxResponse {
			return nil, fieldErr("answers", "too_long", "An answer is too long.")
		}
		if len(v) > 0 && !bytes.Equal(v, []byte("null")) {
			out[k] = v
		}
	}
	return out, nil
}

// quizState is where a quiz stands for a student at now.
func quizState(now, opens, closes time.Time, attempts, maxAttempts int, inProgress bool) string {
	switch {
	case inProgress:
		return QuizInProgress
	case now.Before(opens):
		return QuizUpcoming
	case !now.Before(closes):
		return QuizClosed
	case attempts >= maxAttempts:
		return QuizDone
	}
	return QuizOpen
}

// deadline is when an attempt started at now must end: after the time limit, and never after the quiz closes.
func deadline(now, closes time.Time, durationMin *int16) time.Time {
	if durationMin == nil {
		return closes
	}
	d := now.Add(time.Duration(*durationMin) * time.Minute)
	if d.After(closes) {
		return closes
	}
	return d
}
