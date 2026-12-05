package school

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ── Requests ─────────────────────────────────────────────────────────────

type addressRequest struct {
	Line1      string `json:"line1,omitempty" validate:"max=200"`
	Line2      string `json:"line2,omitempty" validate:"max=200"`
	City       string `json:"city,omitempty" validate:"max=100"`
	State      string `json:"state,omitempty" validate:"max=100"`
	PostalCode string `json:"postal_code,omitempty" validate:"max=20"`
}

type contactRequest struct {
	Phone   string          `json:"phone,omitempty" validate:"omitempty,max=30"`
	Email   string          `json:"email,omitempty" validate:"omitempty,email,max=254"`
	Website string          `json:"website,omitempty" validate:"omitempty,url,max=200"`
	Address *addressRequest `json:"address,omitempty"`
}

type profileUpdateRequest struct {
	Name           *string         `json:"name" validate:"omitempty,min=2,max=120"`
	LegalName      *string         `json:"legal_name" validate:"omitempty,max=200"`
	Timezone       *string         `json:"timezone" validate:"omitempty,max=64"`
	Locale         *string         `json:"locale" validate:"omitempty,min=2,max=10"`
	BrandHue       *int16          `json:"brand_hue" validate:"omitempty,min=0,max=359"`
	RegistrationNo *string         `json:"registration_no" validate:"omitempty,max=60"`
	Affiliation    *string         `json:"affiliation" validate:"omitempty,max=120"`
	Motto          *string         `json:"motto" validate:"omitempty,max=200"`
	Contact        *contactRequest `json:"contact"`
	// LogoFileID points at an uploaded school_logo file ("" removes the logo).
	LogoFileID *string `json:"logo_file_id" validate:"omitempty,max=36"`
}

type branchRequest struct {
	Name    string          `json:"name" validate:"required,min=2,max=120"`
	Code    string          `json:"code" validate:"required,min=1,max=20,alphanum"`
	Address *addressRequest `json:"address"`
	Phone   *string         `json:"phone" validate:"omitempty,max=30"`
	Email   *string         `json:"email" validate:"omitempty,email,max=254"`
}

type branchUpdateRequest struct {
	Name    *string         `json:"name" validate:"omitempty,min=2,max=120"`
	Code    *string         `json:"code" validate:"omitempty,min=1,max=20,alphanum"`
	Address *addressRequest `json:"address"`
	Phone   *string         `json:"phone" validate:"omitempty,max=30"`
	Email   *string         `json:"email" validate:"omitempty,email,max=254"`
	Status  *string         `json:"status" validate:"omitempty,oneof=active inactive"`
}

type yearRequest struct {
	BranchID  string `json:"branch_id" validate:"required,uuid"`
	Name      string `json:"name" validate:"required,min=2,max=40"`
	StartDate string `json:"start_date" validate:"required,datetime=2006-01-02"`
	EndDate   string `json:"end_date" validate:"required,datetime=2006-01-02"`
}

type yearUpdateRequest struct {
	Name      *string `json:"name" validate:"omitempty,min=2,max=40"`
	StartDate *string `json:"start_date" validate:"omitempty,datetime=2006-01-02"`
	EndDate   *string `json:"end_date" validate:"omitempty,datetime=2006-01-02"`
}

type activateRequest struct {
	// CloseCurrent closes the branch's currently active year in the same step (year-end rollover).
	CloseCurrent bool `json:"close_current"`
}

type termRequest struct {
	Name      string `json:"name" validate:"required,min=1,max=40"`
	StartDate string `json:"start_date" validate:"required,datetime=2006-01-02"`
	EndDate   string `json:"end_date" validate:"required,datetime=2006-01-02"`
}

type termsRequest struct {
	Terms []termRequest `json:"terms" validate:"max=12,dive"`
}

type settingRequest struct {
	BranchID *string         `json:"branch_id" validate:"omitempty,uuid"`
	Value    json.RawMessage `json:"value" validate:"required"`
}

type sequenceUpdateRequest struct {
	Prefix    *string `json:"prefix" validate:"omitempty,max=20"`
	Padding   *int16  `json:"padding" validate:"omitempty,min=1,max=12"`
	NextValue *int64  `json:"next_value" validate:"omitempty,min=1"`
}

// ── Responses ────────────────────────────────────────────────────────────

// PlanInfo is the school's current plan.
type PlanInfo struct {
	Code   string          `json:"code"`
	Name   string          `json:"name"`
	Limits json.RawMessage `json:"limits"`
}

// ProfileResponse is the school profile.
type ProfileResponse struct {
	ID             uuid.UUID       `json:"id"`
	Slug           string          `json:"slug"`
	Name           string          `json:"name"`
	LegalName      *string         `json:"legal_name"`
	Status         string          `json:"status"`
	Country        string          `json:"country"`
	Currency       string          `json:"currency"`
	Timezone       string          `json:"timezone"`
	Locale         string          `json:"locale"`
	BrandHue       *int16          `json:"brand_hue"`
	LogoFileID     *uuid.UUID      `json:"logo_file_id"`
	RegistrationNo *string         `json:"registration_no"`
	Affiliation    *string         `json:"affiliation"`
	Motto          *string         `json:"motto"`
	Contact        json.RawMessage `json:"contact"`
	TrialEndsAt    *time.Time      `json:"trial_ends_at"`
	Plan           PlanInfo        `json:"plan"`
}

// BranchResponse is a campus.
type BranchResponse struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	Code      string          `json:"code"`
	Address   json.RawMessage `json:"address"`
	Phone     *string         `json:"phone"`
	Email     *string         `json:"email"`
	IsMain    bool            `json:"is_main"`
	Status    string          `json:"status"`
	CreatedAt time.Time       `json:"created_at"`
}

// TermResponse is a term inside an academic year.
type TermResponse struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Sequence  int16     `json:"sequence"`
	StartDate Date      `json:"start_date"`
	EndDate   Date      `json:"end_date"`
}

// YearResponse is an academic year with its terms.
type YearResponse struct {
	ID        uuid.UUID      `json:"id"`
	BranchID  uuid.UUID      `json:"branch_id"`
	Name      string         `json:"name"`
	StartDate Date           `json:"start_date"`
	EndDate   Date           `json:"end_date"`
	Status    string         `json:"status"`
	Terms     []TermResponse `json:"terms"`
	CreatedAt time.Time      `json:"created_at"`
}

// SettingResponse is the effective value of one setting for a scope.
type SettingResponse struct {
	Key         string          `json:"key"`
	Description string          `json:"description"`
	Value       json.RawMessage `json:"value"`
	Source      string          `json:"source"` // default | school | branch
	BranchLevel bool            `json:"branch_level"`
}

// SequenceResponse is a number sequence; Preview is what the next number will look like.
type SequenceResponse struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       *uuid.UUID `json:"branch_id"`
	AcademicYearID *uuid.UUID `json:"academic_year_id"`
	Kind           string     `json:"kind"`
	Prefix         string     `json:"prefix"`
	NextValue      int64      `json:"next_value"`
	Padding        int16      `json:"padding"`
	Preview        string     `json:"preview"`
}

// ── Calendar & infrastructure ────────────────────────────────────────────

type eventRequest struct {
	BranchID       *string         `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID *string         `json:"academic_year_id" validate:"omitempty,uuid"`
	Type           string          `json:"type" validate:"required,oneof=holiday event exam ptm vacation other"`
	Title          string          `json:"title" validate:"required,min=2,max=160"`
	Description    *string         `json:"description" validate:"omitempty,max=2000"`
	StartDate      string          `json:"start_date" validate:"required,datetime=2006-01-02"`
	EndDate        string          `json:"end_date" validate:"required,datetime=2006-01-02"`
	AllDay         *bool           `json:"all_day"`
	Audience       json.RawMessage `json:"audience"`
	// IsWorkingDay defaults to false for holidays and vacations, true otherwise.
	IsWorkingDay *bool `json:"is_working_day"`
}

type weeklyOffsRequest struct {
	Weekdays []int16 `json:"weekdays" validate:"max=6,dive,min=0,max=6"`
}

type buildingRequest struct {
	BranchID string `json:"branch_id" validate:"required,uuid"`
	Name     string `json:"name" validate:"required,min=1,max=80"`
	Floors   *int16 `json:"floors" validate:"omitempty,min=1,max=200"`
}

type buildingUpdateRequest struct {
	Name   *string `json:"name" validate:"omitempty,min=1,max=80"`
	Floors *int16  `json:"floors" validate:"omitempty,min=1,max=200"`
}

type roomRequest struct {
	BranchID   string  `json:"branch_id" validate:"required,uuid"`
	BuildingID *string `json:"building_id" validate:"omitempty,uuid"`
	Name       string  `json:"name" validate:"required,min=1,max=80"`
	Code       string  `json:"code" validate:"required,min=1,max=20"`
	Type       string  `json:"type" validate:"omitempty,oneof=classroom lab hall library office other"`
	Capacity   *int32  `json:"capacity" validate:"omitempty,min=1,max=100000"`
}

type roomUpdateRequest struct {
	// BuildingID: "" clears the building.
	BuildingID *string `json:"building_id" validate:"omitempty,max=36"`
	Name       *string `json:"name" validate:"omitempty,min=1,max=80"`
	Code       *string `json:"code" validate:"omitempty,min=1,max=20"`
	Type       *string `json:"type" validate:"omitempty,oneof=classroom lab hall library office other"`
	Capacity   *int32  `json:"capacity" validate:"omitempty,min=1,max=100000"`
}

type lookupRequest struct {
	Name       string `json:"name" validate:"required,min=2,max=80"`
	Code       string `json:"code" validate:"required,min=1,max=20"`
	IsTeaching *bool  `json:"is_teaching"`
}

type lookupUpdateRequest struct {
	Name       *string `json:"name" validate:"omitempty,min=2,max=80"`
	Code       *string `json:"code" validate:"omitempty,min=1,max=20"`
	IsTeaching *bool   `json:"is_teaching"`
}

// EventResponse is a calendar entry.
type EventResponse struct {
	ID             uuid.UUID       `json:"id"`
	BranchID       *uuid.UUID      `json:"branch_id"`
	AcademicYearID *uuid.UUID      `json:"academic_year_id"`
	Type           string          `json:"type"`
	Title          string          `json:"title"`
	Description    *string         `json:"description"`
	StartDate      Date            `json:"start_date"`
	EndDate        Date            `json:"end_date"`
	AllDay         bool            `json:"all_day"`
	Audience       json.RawMessage `json:"audience"`
	IsWorkingDay   bool            `json:"is_working_day"`
	CreatedAt      time.Time       `json:"created_at"`
	// Source is "calendar" for calendar entries and "event" for school events shown read-only (D069).
	Source string `json:"source"`
	// Link opens the source record (school events only).
	Link *string `json:"link,omitempty"`
}

// WeeklyOffsResponse lists a branch's weekly days off (0 = Sunday).
type WeeklyOffsResponse struct {
	BranchID uuid.UUID `json:"branch_id"`
	Weekdays []int16   `json:"weekdays"`
}

// ClosedDay is a non-working date and why.
type ClosedDay struct {
	Date   Date   `json:"date"`
	Reason string `json:"reason"` // weekly_off | event title
}

// WorkingDaysResponse summarises a date range for a branch.
type WorkingDaysResponse struct {
	BranchID    uuid.UUID   `json:"branch_id"`
	From        Date        `json:"from"`
	To          Date        `json:"to"`
	WorkingDays int         `json:"working_days"`
	Closed      []ClosedDay `json:"closed"`
}

// BuildingResponse is a building.
type BuildingResponse struct {
	ID        uuid.UUID `json:"id"`
	BranchID  uuid.UUID `json:"branch_id"`
	Name      string    `json:"name"`
	Floors    *int16    `json:"floors"`
	RoomCount int32     `json:"room_count"`
}

// RoomResponse is a room.
type RoomResponse struct {
	ID           uuid.UUID  `json:"id"`
	BranchID     uuid.UUID  `json:"branch_id"`
	BuildingID   *uuid.UUID `json:"building_id"`
	BuildingName string     `json:"building_name,omitempty"`
	Name         string     `json:"name"`
	Code         string     `json:"code"`
	Type         string     `json:"type"`
	Capacity     *int32     `json:"capacity"`
}

// DepartmentResponse is a department.
type DepartmentResponse struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Code           string     `json:"code"`
	HeadEmployeeID *uuid.UUID `json:"head_employee_id"`
}

// DesignationResponse is a job title.
type DesignationResponse struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Code       string    `json:"code"`
	IsTeaching bool      `json:"is_teaching"`
}
