package transport

import (
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Assignment and boarding (M17, 4.4, D062).

const (
	permAssign = "transport.assign"
	permBoard  = "transport.boarding.mark"
)

var (
	errAssignment   = apperr.NotFound("Transport assignment")
	errStudent      = apperr.NotFound("Student")
	errNotEnrolled  = apperr.Rule("not_enrolled", "The student isn't enrolled in this route's academic year.")
	errOtherBranch  = apperr.Rule("other_branch", "The student studies at another branch.")
	errRouteOff     = apperr.Rule("route_inactive", "This route isn't running.")
	errOverlap      = apperr.Conflict("already_assigned", "The student already has transport on some of these days.")
	errRouteFull    = apperr.Rule("route_full", "The route's vehicle is full on that day.")
	errOutsideYear  = apperr.Rule("outside_year", "Transport dates must fall inside the route's academic year.")
	errEndBefore    = apperr.Rule("end_before_start", "Transport can't end before it starts.")
	errEnded        = apperr.Conflict("already_ended", "This assignment has already ended.")
	errStopUsed     = apperr.Conflict("stop_in_use", "Students are assigned to this stop; move them first.")
	errRouteUsed    = apperr.Conflict("route_in_use", "Students ride this route; set it inactive instead.")
	errNotRiding    = apperr.Rule("not_riding", "These students don't ride this route in that direction that day.")
	errFutureDay    = apperr.Rule("future_day", "Boarding can't be marked for a future day.")
	errDeleteBilled = apperr.Conflict("assignment_started", "This assignment has started; end it instead.")
)

// Assignment is a student riding a route from a stop for a period.
type Assignment struct {
	ID             uuid.UUID `json:"id"`
	BranchID       uuid.UUID `json:"branch_id"`
	AcademicYearID uuid.UUID `json:"academic_year_id"`
	StudentID      uuid.UUID `json:"student_id"`
	StudentName    string    `json:"student_name"`
	AdmissionNo    string    `json:"admission_no"`
	ClassName      string    `json:"class_name"`
	RouteID        uuid.UUID `json:"route_id"`
	RouteName      string    `json:"route_name"`
	StopID         uuid.UUID `json:"stop_id"`
	StopName       string    `json:"stop_name"`
	PickupTime     *string   `json:"pickup_time"`
	DropTime       *string   `json:"drop_time"`
	FeeMinor       int64     `json:"fee_minor"`
	Direction      string    `json:"direction"`
	FromDate       Date      `json:"from_date"`
	ToDate         *Date     `json:"to_date"`
	Active         bool      `json:"active"`
}

// BoardingEntry is one rider on a route's trip.
type BoardingEntry struct {
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	AdmissionNo string    `json:"admission_no"`
	ClassName   string    `json:"class_name"`
	StopName    string    `json:"stop_name"`
	StopTime    *string   `json:"stop_time"`
	Status      *string   `json:"status"` // boarded | absent | null (not marked)
}

// Boarding is a route's roster for one day and direction.
type Boarding struct {
	RouteID      uuid.UUID       `json:"route_id"`
	RouteName    string          `json:"route_name"`
	Date         Date            `json:"date"`
	Direction    string          `json:"direction"`
	Marked       bool            `json:"marked"`
	MarkedAt     *time.Time      `json:"marked_at"`
	MarkedByName string          `json:"marked_by_name,omitempty"`
	Boarded      int             `json:"boarded"`
	Absent       int             `json:"absent"`
	Entries      []BoardingEntry `json:"entries"`
}

// Ride is a child's transport for the family portal.
type Ride struct {
	RouteName      string  `json:"route_name"`
	StopName       string  `json:"stop_name"`
	Landmark       *string `json:"landmark"`
	PickupTime     *string `json:"pickup_time"`
	DropTime       *string `json:"drop_time"`
	Direction      string  `json:"direction"`
	FromDate       Date    `json:"from_date"`
	ToDate         *Date   `json:"to_date"`
	FeeMinor       int64   `json:"fee_minor"`
	VehicleReg     string  `json:"vehicle_reg"`
	VehicleType    string  `json:"vehicle_type"`
	DriverName     string  `json:"driver_name"`
	DriverPhone    string  `json:"driver_phone"`
	ConductorName  string  `json:"conductor_name"`
	ConductorPhone string  `json:"conductor_phone"`
}

// MyTransport is a child's rides and recent boarding.
type MyTransport struct {
	Rides    []Ride         `json:"rides"`
	Boarding []BoardingMark `json:"boarding"`
}

// BoardingMark is one day's mark for a child.
type BoardingMark struct {
	Date      Date   `json:"date"`
	Direction string `json:"direction"`
	Status    string `json:"status"`
	RouteName string `json:"route_name"`
}

type assignRequest struct {
	StudentID string  `json:"student_id" validate:"required,uuid"`
	StopID    string  `json:"stop_id" validate:"required,uuid"`
	Direction string  `json:"direction" validate:"omitempty,oneof=both pickup drop"`
	FromDate  string  `json:"from_date" validate:"required,datetime=2006-01-02"`
	ToDate    *string `json:"to_date" validate:"omitempty,datetime=2006-01-02"`
}

type endRequest struct {
	ToDate string `json:"to_date" validate:"required,datetime=2006-01-02"`
}

type changeRequest struct {
	StopID    string `json:"stop_id" validate:"required,uuid"`
	Direction string `json:"direction" validate:"omitempty,oneof=both pickup drop"`
	FromDate  string `json:"from_date" validate:"required,datetime=2006-01-02"`
}

type boardingRequest struct {
	Date      string `json:"date" validate:"required,datetime=2006-01-02"`
	Direction string `json:"direction" validate:"required,oneof=pickup drop"`
	Records   []struct {
		StudentID string `json:"student_id" validate:"required,uuid"`
		Status    string `json:"status" validate:"required,oneof=boarded absent"`
	} `json:"records" validate:"required,max=300,dive"`
}

// rides reports whether a rider with this direction travels on a trip in dir.
func rides(direction, dir string) bool { return direction == "both" || direction == dir }
