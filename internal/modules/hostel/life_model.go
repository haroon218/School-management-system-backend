package hostel

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Hostel life (4.11b, D071): a weekly mess menu, a visitor log and out-passes.

const (
	permVisitors = "hostel.visitor.log"
	permOutpass  = "hostel.outpass.manage"
)

// Meals in serving order.
var Meals = []string{"breakfast", "lunch", "snack", "dinner"}

var (
	errVisitor      = apperr.NotFound("Visitor")
	errPass         = apperr.NotFound("Out-pass")
	errNotResident  = apperr.Rule("not_resident", "The student doesn't stay in this hostel.")
	errNoStay       = apperr.Rule("not_resident", "The student has no hostel bed on that day.")
	errAlreadyOut   = apperr.Rule("already_out", "This visitor has already left.")
	errPassClash    = apperr.Conflict("outpass_overlap", "The student already has an out-pass for some of this time.")
	errPassSpan     = fieldErr("expected_in_at", "after", "The return must be after leaving.")
	errPassState    = apperr.Rule("outpass_state", "The out-pass can't do that now.")
	errDuplicateDay = apperr.Validation([]apperr.FieldError{{Field: "items", Code: "duplicate",
		Message: "Each day and meal can appear only once."}})
)

// MenuItem is one meal on one weekday (0 = Sunday).
type MenuItem struct {
	Weekday int16  `json:"weekday" validate:"min=0,max=6"`
	Meal    string `json:"meal" validate:"required,oneof=breakfast lunch snack dinner"`
	Items   string `json:"items" validate:"required,max=300"`
}

type menuRequest struct {
	Items []MenuItem `json:"items" validate:"max=28,dive"`
}

// MyMenu is the menu of the hostel a child stays in today.
type MyMenu struct {
	HostelID   uuid.UUID  `json:"hostel_id"`
	HostelName string     `json:"hostel_name"`
	Items      []MenuItem `json:"items"`
}

// Visitor is someone who came to the hostel.
type Visitor struct {
	ID           uuid.UUID  `json:"id"`
	BranchID     uuid.UUID  `json:"branch_id"`
	HostelID     uuid.UUID  `json:"hostel_id"`
	HostelName   string     `json:"hostel_name"`
	StudentID    *uuid.UUID `json:"student_id"`
	StudentName  string     `json:"student_name"`
	VisitorName  string     `json:"visitor_name"`
	Relation     string     `json:"relation"`
	Phone        string     `json:"phone"`
	IDNo         string     `json:"id_no"`
	Purpose      string     `json:"purpose"`
	InAt         time.Time  `json:"in_at"`
	OutAt        *time.Time `json:"out_at"`
	LoggedByName string     `json:"logged_by_name"`
}

type visitorRequest struct {
	HostelID    string     `json:"hostel_id" validate:"required,uuid"`
	StudentID   *string    `json:"student_id" validate:"omitempty,uuid"`
	VisitorName string     `json:"visitor_name" validate:"required,max=100"`
	Relation    *string    `json:"relation" validate:"omitempty,max=50"`
	Phone       *string    `json:"phone" validate:"omitempty,max=30"`
	IDNo        *string    `json:"id_no" validate:"omitempty,max=50"`
	Purpose     *string    `json:"purpose" validate:"omitempty,max=300"`
	InAt        *time.Time `json:"in_at"`
}

// VisitorFilter narrows the visitor log.
type VisitorFilter struct {
	HostelID *uuid.UUID
	Day      *time.Time
	Inside   bool
}

// Outpass lets a resident leave the hostel for a while.
type Outpass struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	HostelID        uuid.UUID  `json:"hostel_id"`
	HostelName      string     `json:"hostel_name"`
	StudentID       uuid.UUID  `json:"student_id"`
	StudentName     string     `json:"student_name"`
	AdmissionNo     string     `json:"admission_no"`
	Reason          string     `json:"reason"`
	OutAt           time.Time  `json:"out_at"`
	ExpectedInAt    time.Time  `json:"expected_in_at"`
	EscortName      string     `json:"escort_name"`
	Status          string     `json:"status"`
	ByFamily        bool       `json:"by_family"`
	RequestedByName string     `json:"requested_by_name"`
	DecidedByName   string     `json:"decided_by_name"`
	DecidedAt       *time.Time `json:"decided_at"`
	DecisionNote    string     `json:"decision_note"`
	LeftAt          *time.Time `json:"left_at"`
	ReturnedAt      *time.Time `json:"returned_at"`
	Overdue         bool       `json:"overdue"`
	CreatedAt       time.Time  `json:"created_at"`
}

type outpassRequest struct {
	StudentID    string    `json:"student_id" validate:"required,uuid"`
	Reason       string    `json:"reason" validate:"required,max=300"`
	OutAt        time.Time `json:"out_at" validate:"required"`
	ExpectedInAt time.Time `json:"expected_in_at" validate:"required"`
	EscortName   *string   `json:"escort_name" validate:"omitempty,max=100"`
}

type decideRequest struct {
	Approve bool    `json:"approve"`
	Note    *string `json:"note" validate:"omitempty,max=300"`
}

// OutpassFilter narrows the out-pass list. Status "open" means asked, approved or out.
type OutpassFilter struct {
	HostelID, StudentID *uuid.UUID
	Status              string
}

// Notifier tells guardians how an out-pass is going (Communication, adapted in internal/app).
type Notifier interface {
	OutpassUpdate(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n OutpassNotice) error
}

// OutpassNotice is one step of an out-pass, sent to the student's guardians.
type OutpassNotice struct {
	StudentID uuid.UUID
	Ref       string
	Update    string
	Hostel    string
	Reason    string
	When      string
}

// passNext says which status an action moves an out-pass to from its current one ("" = not allowed).
func passNext(status, action string) string {
	switch {
	case action == "approve" && status == "requested":
		return "approved"
	case action == "reject" && status == "requested":
		return "rejected"
	case action == "out" && status == "approved":
		return "out"
	case action == "in" && status == "out":
		return "returned"
	case action == "cancel" && (status == "requested" || status == "approved"):
		return "cancelled"
	}
	return ""
}

// overdue says whether a student who is out should be back by now.
func overdue(status string, expected, now time.Time) bool {
	return status == "out" && now.After(expected)
}

type cancelRequest struct {
	Note *string `json:"note" validate:"omitempty,max=300"`
}
