package frontoffice

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Front office (M20, 4.5, D063).

const (
	permView     = "frontoffice.view"
	permManage   = "frontoffice.manage"
	permIssue    = "frontoffice.gatepass.issue"
	permOverride = "frontoffice.gatepass.override"

	// maxSpan bounds a list's date range.
	maxSpan = 92
	// clockSkew is how far ahead of the server clock a typed time may be.
	clockSkew = 5 * time.Minute
)

var (
	errVisitor       = apperr.NotFound("Visitor")
	errPass          = apperr.NotFound("Gate pass")
	errPostal        = apperr.NotFound("Postal entry")
	errCall          = apperr.NotFound("Call")
	errStudent       = apperr.NotFound("Student")
	errBranch        = apperr.NotFound("Branch")
	errCheckedOut    = apperr.Conflict("already_checked_out", "This visitor has already left.")
	errReturned      = apperr.Conflict("already_returned", "The student is already back.")
	errAlreadyOut    = apperr.Conflict("already_out", "This student already left on a gate pass that hasn't been closed.")
	errNotActive     = apperr.Rule("student_not_active", "Only current students can be given a gate pass.")
	errNotGuardian   = apperr.Rule("not_guardian", "This guardian isn't linked to the student.")
	errNeedsOverride = apperr.ForbiddenCode("pickup_not_authorised", "This person isn't on the student's pick-up list; someone allowed to override must issue the pass.")
	errHandedOver    = apperr.Conflict("already_handed_over", "This post has already been handed over.")
	errOutgoing      = apperr.Rule("outgoing_post", "Only incoming post is handed over.")
	errNoFollowUp    = apperr.Rule("no_follow_up", "This call has no follow-up date.")
	errFuture        = apperr.Rule("future_time", "The time can't be in the future.")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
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

func squeeze(s string) string { return strings.Join(strings.Fields(s), " ") }

// Date is a calendar date serialised as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

// Visitor is someone who came to the school.
type Visitor struct {
	ID           uuid.UUID  `json:"id"`
	BranchID     uuid.UUID  `json:"branch_id"`
	Name         string     `json:"name"`
	Phone        string     `json:"phone"`
	Purpose      string     `json:"purpose"`
	PurposeNote  string     `json:"purpose_note"`
	ToMeet       string     `json:"to_meet"`
	EmployeeID   *uuid.UUID `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	IDProof      string     `json:"id_proof"`
	People       int        `json:"people"`
	BadgeNo      string     `json:"badge_no"`
	InAt         time.Time  `json:"in_at"`
	OutAt        *time.Time `json:"out_at"`
	Notes        string     `json:"notes"`
}

// Pickup is a guardian of a student, and whether they may take the student out.
type Pickup struct {
	GuardianID   uuid.UUID  `json:"guardian_id"`
	Name         string     `json:"name"`
	Relationship string     `json:"relationship"`
	Phone        string     `json:"phone"`
	NationalID   string     `json:"national_id"`
	PhotoFileID  *uuid.UUID `json:"photo_file_id"`
	CanPickup    bool       `json:"can_pickup"`
}

// PickupCard is what the desk checks before a student leaves.
type PickupCard struct {
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	AdmissionNo string    `json:"admission_no"`
	ClassName   string    `json:"class_name"`
	Status      string    `json:"status"`
	Pickups     []Pickup  `json:"pickups"`
	// OpenPass is the gate pass the student is out on, if any.
	OpenPass *GatePass `json:"open_pass"`
}

// GatePass lets a student leave school early with someone.
type GatePass struct {
	ID               uuid.UUID  `json:"id"`
	BranchID         uuid.UUID  `json:"branch_id"`
	PassNo           string     `json:"pass_no"`
	StudentID        uuid.UUID  `json:"student_id"`
	StudentName      string     `json:"student_name"`
	AdmissionNo      string     `json:"admission_no"`
	ClassName        string     `json:"class_name"`
	GuardianID       *uuid.UUID `json:"guardian_id"`
	PickedByName     string     `json:"picked_by_name"`
	PickedByRelation string     `json:"picked_by_relation"`
	PickedByPhone    string     `json:"picked_by_phone"`
	PickedByIDNo     string     `json:"picked_by_id_no"`
	Authorised       bool       `json:"authorised"`
	OverrideReason   string     `json:"override_reason"`
	Reason           string     `json:"reason"`
	OutAt            time.Time  `json:"out_at"`
	ReturnedAt       *time.Time `json:"returned_at"`
	IssuedByName     string     `json:"issued_by_name"`
}

// Postal is a letter or parcel received or dispatched.
type Postal struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	Direction     string     `json:"direction"`
	Date          Date       `json:"date"`
	Party         string     `json:"party"`
	Address       string     `json:"address"`
	Kind          string     `json:"kind"`
	Courier       string     `json:"courier"`
	ReferenceNo   string     `json:"reference_no"`
	Subject       string     `json:"subject"`
	InternalParty string     `json:"internal_party"`
	HandedOverAt  *time.Time `json:"handed_over_at"`
	HandedOverTo  string     `json:"handed_over_to"`
	Notes         string     `json:"notes"`
}

// Call is a phone call taken or made.
type Call struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	Direction       string     `json:"direction"`
	CalledAt        time.Time  `json:"called_at"`
	Name            string     `json:"name"`
	Phone           string     `json:"phone"`
	Purpose         string     `json:"purpose"`
	Notes           string     `json:"notes"`
	DurationMinutes *int       `json:"duration_minutes"`
	FollowUpOn      *Date      `json:"follow_up_on"`
	FollowedUpAt    *time.Time `json:"followed_up_at"`
	FollowUpDue     bool       `json:"follow_up_due"`
}

// Summary is today at the front desk.
type Summary struct {
	Date            Date `json:"date"`
	VisitorsToday   int  `json:"visitors_today"`
	InsideNow       int  `json:"inside_now"`
	GatePassesToday int  `json:"gate_passes_today"`
	PostToday       int  `json:"post_today"`
	PostPending     int  `json:"post_pending"`
	CallsToday      int  `json:"calls_today"`
	FollowUpsDue    int  `json:"follow_ups_due"`
}

type visitorRequest struct {
	BranchID    string     `json:"branch_id" validate:"required,uuid"`
	Name        string     `json:"name" validate:"required,max=100"`
	Phone       *string    `json:"phone" validate:"omitempty,max=30"`
	Purpose     string     `json:"purpose" validate:"required,oneof=meeting parent admission delivery vendor interview official other"`
	PurposeNote *string    `json:"purpose_note" validate:"omitempty,max=200"`
	ToMeet      *string    `json:"to_meet" validate:"omitempty,max=100"`
	EmployeeID  *string    `json:"employee_id" validate:"omitempty,uuid"`
	IDProof     *string    `json:"id_proof" validate:"omitempty,max=50"`
	People      int        `json:"people" validate:"omitempty,min=1,max=50"`
	BadgeNo     *string    `json:"badge_no" validate:"omitempty,max=20"`
	InAt        *time.Time `json:"in_at"`
	Notes       *string    `json:"notes" validate:"omitempty,max=1000"`
}

type checkoutRequest struct {
	OutAt *time.Time `json:"out_at"`
}

type gatePassRequest struct {
	StudentID        string  `json:"student_id" validate:"required,uuid"`
	GuardianID       *string `json:"guardian_id" validate:"omitempty,uuid"`
	PickedByName     *string `json:"picked_by_name" validate:"omitempty,max=100"`
	PickedByRelation *string `json:"picked_by_relation" validate:"omitempty,max=50"`
	PickedByPhone    *string `json:"picked_by_phone" validate:"omitempty,max=30"`
	PickedByIDNo     *string `json:"picked_by_id_no" validate:"omitempty,max=50"`
	Reason           string  `json:"reason" validate:"required,max=500"`
	OverrideReason   *string `json:"override_reason" validate:"omitempty,max=500"`
}

type postalRequest struct {
	BranchID      string  `json:"branch_id" validate:"required,uuid"`
	Direction     string  `json:"direction" validate:"required,oneof=in out"`
	Date          string  `json:"date" validate:"required,datetime=2006-01-02"`
	Party         string  `json:"party" validate:"required,max=200"`
	Address       *string `json:"address" validate:"omitempty,max=500"`
	Kind          string  `json:"kind" validate:"omitempty,oneof=letter parcel document cheque other"`
	Courier       *string `json:"courier" validate:"omitempty,max=100"`
	ReferenceNo   *string `json:"reference_no" validate:"omitempty,max=100"`
	Subject       *string `json:"subject" validate:"omitempty,max=200"`
	InternalParty *string `json:"internal_party" validate:"omitempty,max=100"`
	Notes         *string `json:"notes" validate:"omitempty,max=1000"`
}

type handoverRequest struct {
	HandedOverTo string `json:"handed_over_to" validate:"required,max=100"`
}

type callRequest struct {
	BranchID        string     `json:"branch_id" validate:"required,uuid"`
	Direction       string     `json:"direction" validate:"required,oneof=in out"`
	CalledAt        *time.Time `json:"called_at"`
	Name            string     `json:"name" validate:"required,max=100"`
	Phone           *string    `json:"phone" validate:"omitempty,max=30"`
	Purpose         string     `json:"purpose" validate:"required,oneof=enquiry parent complaint vendor official other"`
	Notes           *string    `json:"notes" validate:"omitempty,max=2000"`
	DurationMinutes *int       `json:"duration_minutes" validate:"omitempty,min=0,max=600"`
	FollowUpOn      *string    `json:"follow_up_on" validate:"omitempty,datetime=2006-01-02"`
}

type followUpRequest struct {
	Done bool `json:"done"`
}

// dayBounds is the [start, end) instants of a school-local calendar day.
func dayBounds(day time.Time, loc *time.Location) (time.Time, time.Time) {
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
	return start, start.AddDate(0, 0, 1)
}

// pickupDecision decides whether a pass is authorised: the chosen guardian may pick up. A guardian who may
// not, or someone not on the list, needs an override.
func pickupDecision(pickups []Pickup, guardianID *uuid.UUID) (pickup *Pickup, authorised bool, err error) {
	if guardianID == nil {
		return nil, false, nil
	}
	for i := range pickups {
		if pickups[i].GuardianID == *guardianID {
			return &pickups[i], pickups[i].CanPickup, nil
		}
	}
	return nil, false, errNotGuardian
}
