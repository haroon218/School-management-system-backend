package transport

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Transport setup (M17, 4.3, D061).

const (
	permView   = "transport.view"
	permManage = "transport.manage"

	RoleDriver    = "driver"
	RoleConductor = "conductor"

	defaultAlertDays = 30
)

var (
	errVehicle     = apperr.NotFound("Vehicle")
	errCrew        = apperr.NotFound("Crew member")
	errRoute       = apperr.NotFound("Route")
	errStop        = apperr.NotFound("Stop")
	errEmployee    = apperr.NotFound("Employee")
	errYear        = apperr.NotFound("Academic year")
	errRegTaken    = apperr.Conflict("duplicate_reg_no", "A vehicle with this registration number already exists.")
	errCrewTaken   = apperr.Conflict("already_crew", "This employee is already on the transport crew.")
	errCrewBusy    = apperr.Conflict("crew_busy", "This crew member is already on another vehicle.")
	errCrewUsed    = apperr.Conflict("crew_in_use", "This crew member is on a vehicle; take them off it first.")
	errVehicleUsed = apperr.Conflict("vehicle_in_use", "Routes use this vehicle; retire it instead, or move the routes first.")
	errRouteName   = apperr.Conflict("duplicate_route", "A route with this name already exists this year.")
	errYearClosed  = apperr.Rule("year_closed", "This academic year is closed.")
	errNoPrevious  = apperr.Rule("no_previous_year", "There's no earlier academic year to copy routes from.")
	errHasRoutes   = apperr.Conflict("routes_exist", "This year already has routes.")
	errStopOrder   = apperr.Rule("stop_order", "List every stop of the route exactly once.")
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

// normalizeReg upper-cases a registration number and squeezes its spaces ("lea  1234" → "LEA 1234").
func normalizeReg(s string) string {
	return strings.ToUpper(strings.Join(strings.Fields(s), " "))
}

// validClock reports whether s is a 24-hour time "HH:MM".
func validClock(s string) bool {
	t, err := time.Parse("15:04", s)
	return err == nil && t.Format("15:04") == s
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

// expiryState is "expired", "due" (within the alert window) or "ok" for an expiry date seen from today.
func expiryState(d *Date, today time.Time, days int) string {
	switch {
	case d == nil:
		return ""
	case d.Before(today):
		return "expired"
	case !d.After(today.AddDate(0, 0, days)):
		return "due"
	}
	return "ok"
}

// Crew is a driver or conductor (an employee).
type Crew struct {
	ID            uuid.UUID `json:"id"`
	EmployeeID    uuid.UUID `json:"employee_id"`
	Name          string    `json:"name"`
	EmployeeCode  string    `json:"employee_code"`
	BranchID      uuid.UUID `json:"branch_id"`
	Role          string    `json:"role"`
	LicenseNo     *string   `json:"license_no"`
	LicenseExpiry *Date     `json:"license_expiry"`
	LicenseState  string    `json:"license_state,omitempty"`
	Phone         *string   `json:"phone"`
	Notes         *string   `json:"notes"`
	Vehicles      string    `json:"vehicles"`
	Active        bool      `json:"active"`
}

// Vehicle is a bus, van or car.
type Vehicle struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	BranchName      string     `json:"branch_name"`
	RegNo           string     `json:"reg_no"`
	Type            string     `json:"type"`
	MakeModel       *string    `json:"make_model"`
	Capacity        int        `json:"capacity"`
	DriverID        *uuid.UUID `json:"driver_id"`
	DriverName      string     `json:"driver_name"`
	ConductorID     *uuid.UUID `json:"conductor_id"`
	ConductorName   string     `json:"conductor_name"`
	InsuranceExpiry *Date      `json:"insurance_expiry"`
	FitnessExpiry   *Date      `json:"fitness_expiry"`
	PermitExpiry    *Date      `json:"permit_expiry"`
	GpsDeviceID     *string    `json:"gps_device_id"`
	Status          string     `json:"status"`
	Notes           *string    `json:"notes"`
	Routes          int        `json:"routes"`
	// Alerts names the documents that have expired or expire within the alert window.
	Alerts []Alert `json:"alerts"`
}

// Stop is a pick-up point on a route.
type Stop struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Landmark   *string   `json:"landmark"`
	Lat        *float64  `json:"lat"`
	Lng        *float64  `json:"lng"`
	PickupTime *string   `json:"pickup_time"`
	DropTime   *string   `json:"drop_time"`
	FeeMinor   int64     `json:"fee_minor"`
	Sort       int       `json:"sort"`
}

// Route is a route of an academic year.
type Route struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	YearName       string     `json:"year_name"`
	Name           string     `json:"name"`
	Code           *string    `json:"code"`
	VehicleID      *uuid.UUID `json:"vehicle_id"`
	VehicleReg     string     `json:"vehicle_reg"`
	Capacity       int        `json:"capacity"`
	DriverName     string     `json:"driver_name"`
	Status         string     `json:"status"`
	Notes          *string    `json:"notes"`
	StopCount      int        `json:"stop_count"`
	MinFeeMinor    int64      `json:"min_fee_minor"`
	MaxFeeMinor    int64      `json:"max_fee_minor"`
	Riders         int        `json:"riders"` // assigned and riding today
	Stops          []Stop     `json:"stops,omitempty"`
}

// Alert is a vehicle document or driving licence that has expired or expires soon.
type Alert struct {
	Kind      string    `json:"kind"` // vehicle | crew
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Document  string    `json:"document"` // insurance | fitness | permit | license
	ExpiresOn Date      `json:"expires_on"`
	Expired   bool      `json:"expired"`
	DaysLeft  int       `json:"days_left"`
}

type crewRequest struct {
	EmployeeID    string  `json:"employee_id" validate:"required,uuid"`
	Role          string  `json:"role" validate:"required,oneof=driver conductor"`
	LicenseNo     *string `json:"license_no" validate:"omitempty,max=50"`
	LicenseExpiry *string `json:"license_expiry" validate:"omitempty,datetime=2006-01-02"`
	Phone         *string `json:"phone" validate:"omitempty,max=30"`
	Notes         *string `json:"notes" validate:"omitempty,max=1000"`
}

type vehicleRequest struct {
	BranchID        string  `json:"branch_id" validate:"required,uuid"`
	RegNo           string  `json:"reg_no" validate:"required,max=30"`
	Type            string  `json:"type" validate:"required,oneof=bus van coaster car other"`
	MakeModel       *string `json:"make_model" validate:"omitempty,max=100"`
	Capacity        int     `json:"capacity" validate:"required,min=1,max=200"`
	DriverID        *string `json:"driver_id" validate:"omitempty,uuid"`
	ConductorID     *string `json:"conductor_id" validate:"omitempty,uuid"`
	InsuranceExpiry *string `json:"insurance_expiry" validate:"omitempty,datetime=2006-01-02"`
	FitnessExpiry   *string `json:"fitness_expiry" validate:"omitempty,datetime=2006-01-02"`
	PermitExpiry    *string `json:"permit_expiry" validate:"omitempty,datetime=2006-01-02"`
	GpsDeviceID     *string `json:"gps_device_id" validate:"omitempty,max=100"`
	Status          string  `json:"status" validate:"omitempty,oneof=active maintenance retired"`
	Notes           *string `json:"notes" validate:"omitempty,max=1000"`
}

type routeRequest struct {
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	Name           string  `json:"name" validate:"required,max=100"`
	Code           *string `json:"code" validate:"omitempty,max=20"`
	VehicleID      *string `json:"vehicle_id" validate:"omitempty,uuid"`
	Status         string  `json:"status" validate:"omitempty,oneof=active inactive"`
	Notes          *string `json:"notes" validate:"omitempty,max=1000"`
}

type stopRequest struct {
	Name       string   `json:"name" validate:"required,max=100"`
	Landmark   *string  `json:"landmark" validate:"omitempty,max=200"`
	Lat        *float64 `json:"lat" validate:"omitempty,min=-90,max=90"`
	Lng        *float64 `json:"lng" validate:"omitempty,min=-180,max=180"`
	PickupTime *string  `json:"pickup_time"`
	DropTime   *string  `json:"drop_time"`
	FeeMinor   int64    `json:"fee_minor" validate:"min=0"`
}

type orderRequest struct {
	StopIDs []string `json:"stop_ids" validate:"required,max=200,dive,uuid"`
}

type copyRequest struct {
	AcademicYearID string `json:"academic_year_id" validate:"required,uuid"`
}

// check validates what the tags can't: both coordinates or neither, and HH:MM times.
func (r stopRequest) check() error {
	if (r.Lat == nil) != (r.Lng == nil) {
		return fieldErr("lat", "pair", "Give both latitude and longitude, or neither.")
	}
	for f, v := range map[string]*string{"pickup_time": r.PickupTime, "drop_time": r.DropTime} {
		if v := trimPtr(v); v != nil && !validClock(*v) {
			return fieldErr(f, "time", "Use a 24-hour time like 07:15.")
		}
	}
	return nil
}

// normalizeName trims and squeezes spaces.
func normalizeName(s string) string { return strings.Join(strings.Fields(s), " ") }
