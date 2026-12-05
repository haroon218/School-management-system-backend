package library

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Circulation (4.2, D060).

const (
	permCirculation = "library.circulation.manage"

	CopyOnHold = "on_hold"

	BorrowerStudent  = "student"
	BorrowerEmployee = "employee"

	FineNone      = "none"
	FineInvoiced  = "invoiced"
	FineDue       = "due"
	FineCollected = "collected"
	FineWaived    = "waived"

	ResWaiting   = "waiting"
	ResReady     = "ready"
	ResFulfilled = "fulfilled"
	ResCancelled = "cancelled"
	ResExpired   = "expired"
)

var (
	errIssue           = apperr.NotFound("Issue")
	errReservation     = apperr.NotFound("Reservation")
	errBorrower        = apperr.NotFound("Borrower")
	errNotAvailable    = apperr.Conflict("copy_not_available", "This copy isn't on the shelf.")
	errOnHold          = apperr.Conflict("copy_on_hold", "This copy is held for a reservation by someone else.")
	errInactive        = apperr.Rule("borrower_inactive", "This borrower isn't active.")
	errOverdueBlock    = apperr.Rule("borrower_overdue", "This borrower has overdue books; return them first.")
	errLimit           = apperr.Rule("borrower_limit", "This borrower already has the most books allowed.")
	errReturned        = apperr.Conflict("already_returned", "This book has already been returned.")
	errRenewOverdue    = apperr.Rule("overdue", "Overdue books can't be renewed; return it first.")
	errRenewLimit      = apperr.Rule("renewal_limit", "This book has been renewed as often as allowed.")
	errRenewReserved   = apperr.Rule("reserved", "Someone is waiting for this book, so it can't be renewed.")
	errNoFineDue       = apperr.Conflict("no_fine_due", "There's no fine to settle on this issue.")
	errCopyAvailable   = apperr.Rule("copy_available", "A copy is on the shelf; issue it instead of reserving.")
	errAlreadyBorrowed = apperr.Conflict("already_borrowed", "This borrower already has this book.")
	errAlreadyReserved = apperr.Conflict("already_reserved", "This borrower has already reserved this book.")
	errResClosed       = apperr.Conflict("reservation_closed", "This reservation is no longer active.")
	errDueInPast       = apperr.Rule("due_in_past", "The due date can't be in the past.")
)

// Policy is library.policy (school-wide, branch overridable).
type Policy struct {
	LoanDaysStudent  int   `json:"loan_days_student"`
	LoanDaysStaff    int   `json:"loan_days_staff"`
	MaxBooksStudent  int   `json:"max_books_student"`
	MaxBooksStaff    int   `json:"max_books_staff"`
	MaxRenewals      int   `json:"max_renewals"`
	FinePerDayMinor  int64 `json:"fine_per_day_minor"`
	MaxFineMinor     int64 `json:"max_fine_minor"`
	GraceDays        int   `json:"grace_days"`
	HoldDays         int   `json:"hold_days"`
	BlockWhenOverdue bool  `json:"block_when_overdue"`
}

var defaultPolicy = Policy{LoanDaysStudent: 14, LoanDaysStaff: 30, MaxBooksStudent: 2, MaxBooksStaff: 5, MaxRenewals: 2,
	HoldDays: 3, BlockWhenOverdue: true}

func parsePolicy(raw []byte) Policy {
	p := defaultPolicy
	if len(raw) > 0 && json.Unmarshal(raw, &p) != nil {
		return defaultPolicy
	}
	return p
}

func (p Policy) loanDays(borrowerType string) int {
	if borrowerType == BorrowerEmployee {
		return p.LoanDaysStaff
	}
	return p.LoanDaysStudent
}

func (p Policy) maxBooks(borrowerType string) int {
	if borrowerType == BorrowerEmployee {
		return p.MaxBooksStaff
	}
	return p.MaxBooksStudent
}

// daysLate is how many whole days after the due date today is (0 if not late).
func daysLate(due, today time.Time) int {
	d := int(today.Sub(due).Hours() / 24)
	return max(d, 0)
}

// fine is the overdue fine for a return today: days beyond the grace period × the daily rate, capped.
func (p Policy) fine(due, today time.Time) int64 {
	late := daysLate(due, today)
	if late <= p.GraceDays || p.FinePerDayMinor <= 0 {
		return 0
	}
	f := int64(late-p.GraceDays) * p.FinePerDayMinor
	if p.MaxFineMinor > 0 && f > p.MaxFineMinor {
		f = p.MaxFineMinor
	}
	return f
}

// Borrower is a student or staff member at the desk.
type Borrower struct {
	Type     string    `json:"type"`
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Code     string    `json:"code"`
	Detail   string    `json:"detail"`
	BranchID uuid.UUID `json:"branch_id"`
}

// Issue is a loan.
type Issue struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	CopyID          uuid.UUID  `json:"copy_id"`
	BookID          uuid.UUID  `json:"book_id"`
	Title           string     `json:"title"`
	AccessionNo     string     `json:"accession_no"`
	BorrowerType    string     `json:"borrower_type"`
	StudentID       *uuid.UUID `json:"student_id"`
	EmployeeID      *uuid.UUID `json:"employee_id"`
	BorrowerName    string     `json:"borrower_name"`
	BorrowerCode    string     `json:"borrower_code"`
	IssuedAt        time.Time  `json:"issued_at"`
	DueOn           Date       `json:"due_on"`
	Renewals        int        `json:"renewals"`
	ReturnedAt      *time.Time `json:"returned_at"`
	ReturnCondition *string    `json:"return_condition"`
	FineMinor       int64      `json:"fine_minor"`
	ChargeMinor     int64      `json:"charge_minor"`
	FineStatus      string     `json:"fine_status"`
	FineInvoiceID   *uuid.UUID `json:"fine_invoice_id,omitempty"`
	FineInvoiceNo   string     `json:"fine_invoice_no,omitempty"`
	Overdue         bool       `json:"overdue"`
	DaysOverdue     int        `json:"days_overdue"`
	Note            *string    `json:"note,omitempty"`
	// HeldFor names the reserver a returned copy is now held for.
	HeldFor string `json:"held_for,omitempty"`
}

// Reservation is a borrower waiting for a title in a branch.
type Reservation struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	BookID          uuid.UUID  `json:"book_id"`
	Title           string     `json:"title"`
	BorrowerType    string     `json:"borrower_type"`
	StudentID       *uuid.UUID `json:"student_id"`
	EmployeeID      *uuid.UUID `json:"employee_id"`
	BorrowerName    string     `json:"borrower_name"`
	BorrowerCode    string     `json:"borrower_code"`
	Status          string     `json:"status"`
	CopyAccessionNo *string    `json:"copy_accession_no"`
	ReadyUntil      *Date      `json:"ready_until"`
	QueuePosition   int        `json:"queue_position"`
	CreatedAt       time.Time  `json:"created_at"`
}

// BorrowerCard is everything the desk needs about one borrower.
type BorrowerCard struct {
	Borrower
	Open          int           `json:"open"`
	OverdueCount  int           `json:"overdue_count"`
	MaxBooks      int           `json:"max_books"`
	CanBorrow     bool          `json:"can_borrow"`
	Blocked       string        `json:"blocked,omitempty"`
	Issues        []Issue       `json:"issues"`
	History       []Issue       `json:"history"`
	Reservations  []Reservation `json:"reservations"`
	FinesDueMinor int64         `json:"fines_due_minor"`
}

// Summary is the library at a glance.
type Summary struct {
	Titles        int   `json:"titles"`
	Copies        int   `json:"copies"`
	Available     int   `json:"available"`
	Issued        int   `json:"issued"`
	OnHold        int   `json:"on_hold"`
	Lost          int   `json:"lost"`
	Damaged       int   `json:"damaged"`
	Overdue       int   `json:"overdue"`
	FinesDueMinor int64 `json:"fines_due_minor"`
}

// Popular is a much-borrowed title.
type Popular struct {
	BookID  uuid.UUID `json:"book_id"`
	Title   string    `json:"title"`
	Authors []string  `json:"authors"`
	Issues  int       `json:"issues"`
}

// MyLibrary is a child's library account for the family portal.
type MyLibrary struct {
	Issues       []Issue       `json:"issues"`
	History      []Issue       `json:"history"`
	Reservations []Reservation `json:"reservations"`
}

type issueRequest struct {
	CopyID     *string `json:"copy_id" validate:"omitempty,uuid"`
	Code       *string `json:"code" validate:"omitempty,max=100"`
	StudentID  *string `json:"student_id" validate:"omitempty,uuid"`
	EmployeeID *string `json:"employee_id" validate:"omitempty,uuid"`
	DueOn      *string `json:"due_on" validate:"omitempty,datetime=2006-01-02"`
	Note       *string `json:"note" validate:"omitempty,max=500"`
}

type returnRequest struct {
	IssueID     *string `json:"issue_id" validate:"omitempty,uuid"`
	Code        *string `json:"code" validate:"omitempty,max=100"`
	Condition   string  `json:"condition" validate:"omitempty,oneof=ok damaged lost"`
	ChargeMinor *int64  `json:"charge_minor" validate:"omitempty,min=0"`
	WaiveFine   bool    `json:"waive_fine"`
	Note        *string `json:"note" validate:"omitempty,max=500"`
}

type fineRequest struct {
	Action string `json:"action" validate:"required,oneof=collect waive"`
}

type reservationRequest struct {
	BookID     string  `json:"book_id" validate:"required,uuid"`
	BranchID   string  `json:"branch_id" validate:"required,uuid"`
	StudentID  *string `json:"student_id" validate:"omitempty,uuid"`
	EmployeeID *string `json:"employee_id" validate:"omitempty,uuid"`
}
