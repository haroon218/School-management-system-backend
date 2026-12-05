// Package activities is clubs and co-curricular activities (M15, 4.9, D067).
package activities

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

const (
	permView    = "activities.view"
	permManage  = "activities.manage"
	permMembers = "activities.members.manage"

	maxSlots     = 14
	maxJoinBatch = 100
)

var (
	errActivity        = apperr.NotFound("Activity")
	errMember          = apperr.NotFound("Member")
	errStudentNotFound = apperr.NotFound("Student")
	errYear            = apperr.BadRequest("invalid_academic_year", "Choose an academic year of the branch.")
	errYearClosed      = apperr.Rule("year_closed", "The academic year is closed.")
	errEmployee        = apperr.Rule("invalid_incharge", "Choose a current staff member of the branch to be in charge.")
	errNameTaken       = apperr.Conflict("duplicate_name", "An activity with this name already exists for the year.")
	errArchived        = apperr.Rule("activity_archived", "The activity is archived; restore it first.")
	errFull            = apperr.Rule("activity_full", "The activity is full.")
	errNotEnrolled     = apperr.Rule("not_enrolled", "The student isn't enrolled at this branch in the activity's year.")
	errAlready         = apperr.Conflict("already_member", "The student is already a member.")
	errHasMembers      = apperr.Rule("has_members", "The activity has had members, so archive it instead.")
	errMemberBilled    = apperr.Rule("member_billed", "The student was billed for this activity; mark them as left instead.")
	errLeft            = apperr.Rule("already_left", "The student has already left.")
	errNotInCharge     = apperr.ForbiddenCode("not_in_charge", "You can only manage members of activities you're in charge of.")
	errWaive           = apperr.ForbiddenCode("waive_not_allowed", "Only activity managers can waive the fee.")
	errCapacity        = apperr.Rule("capacity_below_members", "The capacity can't be below the current number of members.")
)

// Types of activity.
var Types = []string{"club", "sport", "art", "music", "academic", "other"}

// Fees bills a one-time activity fee to a student's fee account (adapted in internal/app).
type Fees interface {
	ChargeStudent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, by *uuid.UUID, c Charge) (uuid.UUID, string, bool, error)
}

// Charge is the activity fee for one student.
type Charge struct {
	StudentID   uuid.UUID
	Description string
	AmountMinor int64
	Label       string
	IssueDate   time.Time
}

// Date is a calendar date serialised as YYYY-MM-DD (null when zero).
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

// Slot is a weekly meeting: weekday 1 (Monday) … 7 (Sunday), start and end as HH:MM.
type Slot struct {
	Weekday int    `json:"weekday" validate:"min=1,max=7"`
	Start   string `json:"start" validate:"required"`
	End     string `json:"end" validate:"required"`
}

func minutes(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	if err != nil {
		return 0, false
	}
	return t.Hour()*60 + t.Minute(), true
}

// cleanSchedule validates the slots and sorts them by day and time.
func cleanSchedule(in []Slot) ([]Slot, error) {
	if len(in) > maxSlots {
		return nil, fieldErr("schedule", "max", fmt.Sprintf("Add at most %d meetings a week.", maxSlots))
	}
	out := make([]Slot, 0, len(in))
	for i, s := range in {
		from, ok1 := minutes(s.Start)
		to, ok2 := minutes(s.End)
		if s.Weekday < 1 || s.Weekday > 7 || !ok1 || !ok2 {
			return nil, fieldErr(fmt.Sprintf("schedule[%d]", i), "invalid", "Give a weekday and times as HH:MM.")
		}
		if to <= from {
			return nil, fieldErr(fmt.Sprintf("schedule[%d]", i), "invalid", "A meeting must end after it starts.")
		}
		out = append(out, Slot{Weekday: s.Weekday, Start: s.Start, End: s.End})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weekday != out[j].Weekday {
			return out[i].Weekday < out[j].Weekday
		}
		return out[i].Start < out[j].Start
	})
	for i := 1; i < len(out); i++ {
		if out[i].Weekday == out[i-1].Weekday && out[i].Start < out[i-1].End {
			return nil, fieldErr("schedule", "overlap", "Two meetings on the same day overlap.")
		}
	}
	return out, nil
}

func parseSchedule(b []byte) []Slot {
	out := []Slot{}
	_ = json.Unmarshal(b, &out)
	return out
}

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

// Activity is a club or co-curricular activity.
type Activity struct {
	ID                 uuid.UUID  `json:"id"`
	BranchID           uuid.UUID  `json:"branch_id"`
	AcademicYearID     uuid.UUID  `json:"academic_year_id"`
	YearName           string     `json:"year_name"`
	Name               string     `json:"name"`
	Type               string     `json:"type"`
	Description        string     `json:"description"`
	InchargeEmployeeID *uuid.UUID `json:"incharge_employee_id"`
	InchargeName       string     `json:"incharge_name"`
	Venue              string     `json:"venue"`
	Schedule           []Slot     `json:"schedule"`
	Capacity           *int32     `json:"capacity"`
	FeeMinor           int64      `json:"fee_minor"`
	Status             string     `json:"status"`
	MemberCount        int32      `json:"member_count"`
	CanManageMembers   bool       `json:"can_manage_members"`
	CreatedAt          time.Time  `json:"created_at"`
	inchargeUserID     *uuid.UUID
}

// Member is a student in an activity.
type Member struct {
	ID          uuid.UUID  `json:"id"`
	StudentID   uuid.UUID  `json:"student_id"`
	StudentName string     `json:"student_name"`
	AdmissionNo string     `json:"admission_no"`
	ClassName   string     `json:"class_name"`
	Role        string     `json:"role"`
	JoinedOn    Date       `json:"joined_on"`
	LeftOn      Date       `json:"left_on"`
	InvoiceID   *uuid.UUID `json:"invoice_id"`
	InvoiceNo   string     `json:"invoice_no"`
}

// JoinResult says what a join did.
type JoinResult struct {
	Added  int `json:"added"`
	Billed int `json:"billed"`
}

// Membership is an activity a student belongs to (student profile, family view).
type Membership struct {
	ActivityID   uuid.UUID `json:"activity_id"`
	MemberID     uuid.UUID `json:"member_id"`
	Name         string    `json:"name"`
	Type         string    `json:"type"`
	Venue        string    `json:"venue"`
	Schedule     []Slot    `json:"schedule"`
	InchargeName string    `json:"incharge_name"`
	YearName     string    `json:"year_name"`
	Role         string    `json:"role"`
	JoinedOn     Date      `json:"joined_on"`
}

type activityRequest struct {
	BranchID           string  `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID     string  `json:"academic_year_id" validate:"required,uuid"`
	Name               string  `json:"name" validate:"required,max=100"`
	Type               string  `json:"type" validate:"required,oneof=club sport art music academic other"`
	Description        *string `json:"description" validate:"omitempty,max=2000"`
	InchargeEmployeeID *string `json:"incharge_employee_id" validate:"omitempty,uuid"`
	Venue              *string `json:"venue" validate:"omitempty,max=100"`
	Schedule           []Slot  `json:"schedule" validate:"max=14,dive"`
	Capacity           *int32  `json:"capacity" validate:"omitempty,min=1,max=10000"`
	FeeMinor           int64   `json:"fee_minor" validate:"min=0,max=100000000000"`
}

type joinRequest struct {
	StudentIDs []string `json:"student_ids" validate:"required,min=1,max=100,dive,uuid"`
	Role       *string  `json:"role" validate:"omitempty,max=50"`
	JoinedOn   *string  `json:"joined_on" validate:"omitempty,datetime=2006-01-02"`
	WaiveFee   bool     `json:"waive_fee"`
}

type roleRequest struct {
	Role *string `json:"role" validate:"omitempty,max=50"`
}

type leaveRequest struct {
	LeftOn *string `json:"left_on" validate:"omitempty,datetime=2006-01-02"`
}

// Filter narrows the activity list.
type Filter struct {
	YearID          *uuid.UUID
	Type, Q         string
	IncludeArchived bool
	Mine            bool
}
