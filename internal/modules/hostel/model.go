package hostel

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Hostel (M18, 4.11a, D070): hostels, rooms and beds, and students placed in a bed.

const (
	permView     = "hostel.view"
	permManage   = "hostel.manage"
	permAllocate = "hostel.allocate"
)

var (
	errHostel       = apperr.NotFound("Hostel")
	errRoom         = apperr.NotFound("Room")
	errAllocation   = apperr.NotFound("Allocation")
	errYear         = apperr.NotFound("Academic year")
	errNameTaken    = apperr.Conflict("duplicate_hostel", "A hostel with this name already exists at the branch.")
	errRoomTaken    = apperr.Conflict("duplicate_room", "This hostel already has a room with this number.")
	errHostelUsed   = apperr.Conflict("hostel_in_use", "Students have stayed here; archive the hostel instead.")
	errRoomUsed     = apperr.Conflict("room_in_use", "Students have stayed in this room; archive it instead.")
	errHasStudents  = apperr.Rule("hostel_occupied", "Students are placed here now or later; move them out first.")
	errCapacityUsed = apperr.Rule("capacity_in_use", "A bed above the new capacity is taken; move that student first.")
	errTypeClash    = apperr.Rule("type_in_use", "Students placed here don't fit the new hostel type.")
	errYearClosed   = apperr.Rule("year_closed", "This academic year is closed.")
	errNotEnrolled  = apperr.Rule("not_enrolled", "The student isn't enrolled in that academic year.")
	errOtherBranch  = apperr.Rule("other_branch", "The student studies at another branch.")
	errWrongHostel  = apperr.Rule("wrong_hostel", "This hostel doesn't take this student (boys, girls or staff only).")
	errInactive     = apperr.Rule("room_inactive", "The room or hostel is archived.")
	errOutsideYear  = apperr.Rule("outside_year", "The dates must fall inside the academic year.")
	errEndBefore    = fieldErr("to_date", "after", "The last day can't be before the first day.")
	errOverlap      = apperr.Conflict("already_allocated", "The student already has a hostel bed on some of these days.")
	errBedTaken     = apperr.Conflict("bed_taken", "Someone else has this bed on some of these days.")
	errBedRange     = fieldErr("bed_no", "range", "Choose a bed between 1 and the room's capacity.")
	errRoomFull     = apperr.Rule("room_full", "Every bed in this room is taken on some of these days.")
	errEnded        = apperr.Rule("already_ended", "This stay has already ended.")
	errStarted      = apperr.Rule("already_started", "This stay has started; end it instead.")
	errMoveDate     = fieldErr("from_date", "after", "The move must start after the stay began.")
	errStudent      = apperr.NotFound("Student")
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

// Date is a calendar date written as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

// Hostel is a residence of a branch.
type Hostel struct {
	ID          uuid.UUID  `json:"id"`
	BranchID    uuid.UUID  `json:"branch_id"`
	BranchName  string     `json:"branch_name"`
	Name        string     `json:"name"`
	Type        string     `json:"type"`
	WardenID    *uuid.UUID `json:"warden_employee_id"`
	WardenName  string     `json:"warden_name"`
	WardenPhone string     `json:"warden_phone"`
	Phone       string     `json:"phone"`
	Address     string     `json:"address"`
	Notes       string     `json:"notes"`
	Active      bool       `json:"active"`
	Rooms       int32      `json:"rooms"`
	Beds        int32      `json:"beds"`
	Occupied    int32      `json:"occupied"`
	CreatedAt   time.Time  `json:"created_at"`
	RoomList    []Room     `json:"room_list,omitempty"`
}

type hostelRequest struct {
	BranchID string  `json:"branch_id" validate:"required,uuid"`
	Name     string  `json:"name" validate:"required,max=100"`
	Type     string  `json:"type" validate:"required,oneof=boys girls mixed staff"`
	WardenID *string `json:"warden_employee_id" validate:"omitempty,uuid"`
	Phone    *string `json:"phone" validate:"omitempty,max=30"`
	Address  *string `json:"address" validate:"omitempty,max=300"`
	Notes    *string `json:"notes" validate:"omitempty,max=1000"`
	Active   *bool   `json:"active"`
}

// Room is a hostel room; its beds are numbered 1..capacity.
type Room struct {
	ID       uuid.UUID `json:"id"`
	HostelID uuid.UUID `json:"hostel_id"`
	Floor    string    `json:"floor"`
	RoomNo   string    `json:"room_no"`
	Capacity int16     `json:"capacity"`
	FeeMinor int64     `json:"fee_minor"`
	Notes    string    `json:"notes"`
	Active   bool      `json:"active"`
	Occupied int32     `json:"occupied"`
}

type roomRequest struct {
	Floor    string  `json:"floor" validate:"required,max=30"`
	RoomNo   string  `json:"room_no" validate:"required,max=20"`
	Capacity int16   `json:"capacity" validate:"required,min=1,max=30"`
	FeeMinor int64   `json:"fee_minor" validate:"min=0"`
	Notes    *string `json:"notes" validate:"omitempty,max=500"`
	Active   *bool   `json:"active"`
}

// Bed is one bed of a room on a day.
type Bed struct {
	BedNo        int16      `json:"bed_no"`
	AllocationID *uuid.UUID `json:"allocation_id"`
	StudentID    *uuid.UUID `json:"student_id"`
	StudentName  string     `json:"student_name"`
	AdmissionNo  string     `json:"admission_no"`
	ClassName    string     `json:"class_name"`
	ToDate       *Date      `json:"to_date"`
}

// Allocation is a student's stay in a bed.
type Allocation struct {
	ID             uuid.UUID `json:"id"`
	BranchID       uuid.UUID `json:"branch_id"`
	AcademicYearID uuid.UUID `json:"academic_year_id"`
	StudentID      uuid.UUID `json:"student_id"`
	StudentName    string    `json:"student_name"`
	AdmissionNo    string    `json:"admission_no"`
	Gender         string    `json:"gender"`
	ClassName      string    `json:"class_name"`
	HostelID       uuid.UUID `json:"hostel_id"`
	HostelName     string    `json:"hostel_name"`
	RoomID         uuid.UUID `json:"room_id"`
	RoomNo         string    `json:"room_no"`
	Floor          string    `json:"floor"`
	BedNo          int16     `json:"bed_no"`
	FeeMinor       int64     `json:"fee_minor"`
	FromDate       Date      `json:"from_date"`
	ToDate         *Date     `json:"to_date"`
	Notes          string    `json:"notes"`
	Active         bool      `json:"active"`
	CreatedAt      time.Time `json:"created_at"`
}

type allocateRequest struct {
	StudentID      string  `json:"student_id" validate:"required,uuid"`
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	RoomID         string  `json:"room_id" validate:"required,uuid"`
	BedNo          *int16  `json:"bed_no" validate:"omitempty,min=1,max=30"`
	FromDate       string  `json:"from_date" validate:"required,datetime=2006-01-02"`
	ToDate         *string `json:"to_date" validate:"omitempty,datetime=2006-01-02"`
	Notes          *string `json:"notes" validate:"omitempty,max=500"`
}

type endRequest struct {
	ToDate string `json:"to_date" validate:"required,datetime=2006-01-02"`
}

type moveRequest struct {
	RoomID   string `json:"room_id" validate:"required,uuid"`
	BedNo    *int16 `json:"bed_no" validate:"omitempty,min=1,max=30"`
	FromDate string `json:"from_date" validate:"required,datetime=2006-01-02"`
}

// AllocationFilter narrows the allocation list.
type AllocationFilter struct {
	YearID, HostelID, RoomID, StudentID *uuid.UUID
	ActiveOn                            *time.Time
	Q                                   string
}

// MyStay is a child's hostel stay as a family sees it.
type MyStay struct {
	ID          uuid.UUID `json:"id"`
	HostelName  string    `json:"hostel_name"`
	HostelPhone string    `json:"hostel_phone"`
	Address     string    `json:"address"`
	RoomNo      string    `json:"room_no"`
	Floor       string    `json:"floor"`
	BedNo       int16     `json:"bed_no"`
	FromDate    Date      `json:"from_date"`
	ToDate      *Date     `json:"to_date"`
	WardenName  string    `json:"warden_name"`
	WardenPhone string    `json:"warden_phone"`
}

// fits says whether a student of a gender may stay in a hostel type.
func fits(hostelType, gender string) bool {
	switch hostelType {
	case "boys":
		return gender == "male"
	case "girls":
		return gender == "female"
	case "mixed":
		return true
	}
	return false // staff hostels take no students
}

// freeBed picks the lowest bed not in busy (0 = none free).
func freeBed(capacity int16, busy []int16) int16 {
	taken := map[int16]bool{}
	for _, b := range busy {
		taken[b] = true
	}
	for b := int16(1); b <= capacity; b++ {
		if !taken[b] {
			return b
		}
	}
	return 0
}
