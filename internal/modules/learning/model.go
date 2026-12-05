// Package learning is M11 Homework & Learning: homework per section and subject, submissions and grading (D056).
package learning

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Homework and submission states.
const (
	StatusDraft     = "draft"
	StatusPublished = "published"

	SubSubmitted = "submitted"
	SubLate      = "late"
	SubGraded    = "graded"
	SubReturned  = "returned"
	// Roster-only states for students with no submission.
	SubPending = "pending"
	SubMissing = "missing"
)

const (
	maxHomeworkFiles   = 10
	maxSubmissionFiles = 5
)

var (
	errHomework   = apperr.NotFound("Homework")
	errSection    = apperr.NotFound("Section")
	errStudent    = apperr.NotFound("Student")
	errFile       = apperr.NotFound("File")
	errNotYours   = apperr.ForbiddenCode("not_your_class", "You can only set homework for the sections and subjects you teach.")
	errYearClosed = apperr.Rule("year_closed", "This academic year is closed.")
	errNotPublic  = apperr.Rule("not_published", "Publish the homework first.")
	errPublished  = apperr.Conflict("already_published", "This homework is already published.")
	errHasWork    = apperr.Conflict("has_submissions", "Work has been handed in for this homework; it can't be deleted.")
	errSubmitted  = apperr.Conflict("already_submitted", "This student's work is already recorded.")
	errNoWork     = apperr.Rule("not_submitted", "Nothing has been handed in yet.")
	errGraded     = apperr.Conflict("already_graded", "This work has been graded; it can't be changed now.")
	errClosed     = apperr.Rule("past_due", "The due time has passed and late work isn't accepted.")
	errMoveClass  = apperr.Conflict("published_locked", "The section and subject can't change once homework is published.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

// Attachment is a file on homework or a submission.
type Attachment struct {
	ID        uuid.UUID `json:"id"`
	FileName  string    `json:"file_name"`
	Mime      string    `json:"mime"`
	SizeBytes int64     `json:"size_bytes"`
}

// HomeworkSummary is a row of the homework list.
type HomeworkSummary struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	SectionID       uuid.UUID  `json:"section_id"`
	SectionName     string     `json:"section_name"`
	ClassName       string     `json:"class_name"`
	SubjectID       uuid.UUID  `json:"subject_id"`
	SubjectName     string     `json:"subject_name"`
	Title           string     `json:"title"`
	AssignedOn      Date       `json:"assigned_on"`
	DueAt           time.Time  `json:"due_at"`
	MaxMarks        *int16     `json:"max_marks"`
	AllowLate       bool       `json:"allow_late"`
	Status          string     `json:"status"`
	PublishedAt     *time.Time `json:"published_at"`
	AttachmentCount int32      `json:"attachment_count"`
	StudentCount    int32      `json:"student_count"`
	SubmittedCount  int32      `json:"submitted_count"`
	GradedCount     int32      `json:"graded_count"`
}

// Homework is one homework with its handouts.
type Homework struct {
	ID             uuid.UUID    `json:"id"`
	BranchID       uuid.UUID    `json:"branch_id"`
	BranchName     string       `json:"branch_name"`
	AcademicYearID uuid.UUID    `json:"academic_year_id"`
	SectionID      uuid.UUID    `json:"section_id"`
	SectionName    string       `json:"section_name"`
	ClassName      string       `json:"class_name"`
	SubjectID      uuid.UUID    `json:"subject_id"`
	SubjectName    string       `json:"subject_name"`
	Title          string       `json:"title"`
	Description    *string      `json:"description"`
	AssignedOn     Date         `json:"assigned_on"`
	DueAt          time.Time    `json:"due_at"`
	MaxMarks       *int16       `json:"max_marks"`
	AllowLate      bool         `json:"allow_late"`
	Status         string       `json:"status"`
	PublishedAt    *time.Time   `json:"published_at"`
	Attachments    []Attachment `json:"attachments"`
	CreatedByName  string       `json:"created_by_name"`
	SubmittedCount int32        `json:"submitted_count"`
	GradedCount    int32        `json:"graded_count"`
	CreatedAt      time.Time    `json:"created_at"`
	// CanEdit: the caller may edit, publish, delete and grade it.
	CanEdit bool `json:"can_edit"`
}

// RosterEntry is a student of the section and where their work stands.
type RosterEntry struct {
	StudentID    uuid.UUID    `json:"student_id"`
	AdmissionNo  string       `json:"admission_no"`
	FullName     string       `json:"full_name"`
	RollNo       string       `json:"roll_no"`
	Status       string       `json:"status"`
	SubmittedAt  *time.Time   `json:"submitted_at"`
	Late         bool         `json:"late"`
	Content      *string      `json:"content"`
	Attachments  []Attachment `json:"attachments"`
	Marks        *int16       `json:"marks"`
	Feedback     *string      `json:"feedback"`
	GradedAt     *time.Time   `json:"graded_at"`
	GradedByName string       `json:"graded_by_name"`
}

// Child is a guardian's student and their current section.
type Child struct {
	StudentID   uuid.UUID  `json:"student_id"`
	FullName    string     `json:"full_name"`
	SectionID   *uuid.UUID `json:"section_id"`
	SectionName *string    `json:"section_name"`
	ClassName   *string    `json:"class_name"`
}

// MyHomeworkSummary is a family's view of a homework in the list.
type MyHomeworkSummary struct {
	ID              uuid.UUID  `json:"id"`
	SubjectID       uuid.UUID  `json:"subject_id"`
	SubjectName     string     `json:"subject_name"`
	Title           string     `json:"title"`
	AssignedOn      Date       `json:"assigned_on"`
	DueAt           time.Time  `json:"due_at"`
	MaxMarks        *int16     `json:"max_marks"`
	AllowLate       bool       `json:"allow_late"`
	AttachmentCount int32      `json:"attachment_count"`
	Status          string     `json:"status"` // the submission state, pending or missing when none
	SubmittedAt     *time.Time `json:"submitted_at"`
	Marks           *int16     `json:"marks"`
}

// MyHomework is a family's view of one homework and the child's submission.
type MyHomework struct {
	ID          uuid.UUID    `json:"id"`
	SubjectName string       `json:"subject_name"`
	SectionName string       `json:"section_name"`
	ClassName   string       `json:"class_name"`
	Title       string       `json:"title"`
	Description *string      `json:"description"`
	AssignedOn  Date         `json:"assigned_on"`
	DueAt       time.Time    `json:"due_at"`
	MaxMarks    *int16       `json:"max_marks"`
	AllowLate   bool         `json:"allow_late"`
	Attachments []Attachment `json:"attachments"`
	Submission  RosterEntry  `json:"submission"`
	// CanSubmit: work can be handed in (or replaced) now.
	CanSubmit bool `json:"can_submit"`
}

// ── Requests ──

type homeworkRequest struct {
	SectionID   string   `json:"section_id" validate:"required,uuid"`
	SubjectID   string   `json:"subject_id" validate:"required,uuid"`
	Title       string   `json:"title" validate:"required,max=200"`
	Description *string  `json:"description" validate:"omitempty,max=5000"`
	AssignedOn  *string  `json:"assigned_on" validate:"omitempty,datetime=2006-01-02"`
	DueAt       string   `json:"due_at" validate:"required"`
	MaxMarks    *int     `json:"max_marks" validate:"omitempty,min=1,max=1000"`
	AllowLate   bool     `json:"allow_late"`
	Attachments []string `json:"attachments" validate:"max=10,dive,uuid"`
	Publish     bool     `json:"publish"`
}

type reviewRequest struct {
	Action   string  `json:"action" validate:"required,oneof=receive grade return"`
	Marks    *int    `json:"marks" validate:"omitempty,min=0,max=1000"`
	Feedback *string `json:"feedback" validate:"omitempty,max=2000"`
}

type submitRequest struct {
	StudentID   string   `json:"student_id" validate:"required,uuid"`
	Content     *string  `json:"content" validate:"omitempty,max=5000"`
	Attachments []string `json:"attachments" validate:"max=5,dive,uuid"`
}

type uploadRequest struct {
	StudentID string `json:"student_id" validate:"required,uuid"`
	FileName  string `json:"file_name" validate:"required,max=255"`
	Mime      string `json:"mime" validate:"required,max=100"`
	SizeBytes int64  `json:"size_bytes" validate:"required,min=1"`
}

// ── Rules ──

// rosterStatus is a student's state for the roster: their submission's, else pending until due, then missing.
func rosterStatus(sub *string, dueAt, now time.Time) string {
	if sub != nil {
		return *sub
	}
	if now.After(dueAt) {
		return SubMissing
	}
	return SubPending
}

// submissionState is the state of work handed in at `at`: late after the due time.
func submissionState(dueAt, at time.Time) (string, bool) {
	if at.After(dueAt) {
		return SubLate, true
	}
	return SubSubmitted, false
}

// canSubmit: families may hand in (or replace) work until it is graded, and after the due time only when late
// work is allowed. Returned work can always be handed in again.
func canSubmit(subStatus *string, dueAt time.Time, allowLate bool, now time.Time) error {
	if subStatus != nil && *subStatus == SubGraded {
		return errGraded
	}
	if subStatus != nil && *subStatus == SubReturned {
		return nil
	}
	if now.After(dueAt) && !allowLate {
		return errClosed
	}
	return nil
}

// checkMarks validates marks against the homework's maximum (ungraded homework takes no marks).
func checkMarks(marks *int, max *int16) error {
	if max == nil {
		if marks != nil {
			return fieldErr("marks", "not_marked", "This homework isn't marked; leave marks empty.")
		}
		return nil
	}
	if marks == nil {
		return fieldErr("marks", "required", "Enter the marks.")
	}
	if *marks < 0 || *marks > int(*max) {
		return fieldErr("marks", "max", "Marks must be between 0 and the maximum.")
	}
	return nil
}

// parseIDs parses UUID strings, dropping duplicates.
func parseIDs(field string, in []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(in))
	seen := map[uuid.UUID]bool{}
	for _, s := range in {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fieldErr(field, "uuid", "Must be a file id.")
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out, nil
}
