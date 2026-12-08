package students

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// ── Requests ─────────────────────────────────────────────────────────────

type enrollmentRequest struct {
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	ClassID        string  `json:"class_id" validate:"required,uuid"`
	SectionID      *string `json:"section_id" validate:"omitempty,uuid"`
	RollNo         *string `json:"roll_no" validate:"omitempty,max=20"`
	EnrolledOn     *string `json:"enrolled_on" validate:"omitempty,datetime=2006-01-02"`
}

type placementRequest struct {
	SectionID *string `json:"section_id" validate:"omitempty,max=36"` // "" removes the section
	RollNo    *string `json:"roll_no" validate:"omitempty,max=20"`    // "" clears it
}

type guardianFields struct {
	FullName          string          `json:"full_name" validate:"required,min=2,max=120"`
	Phone             string          `json:"phone" validate:"required,min=5,max=30"`
	AltPhone          *string         `json:"alt_phone" validate:"omitempty,max=30"`
	Email             *string         `json:"email" validate:"omitempty,email,max=254"`
	NationalID        *string         `json:"national_id" validate:"omitempty,max=40"`
	Occupation        *string         `json:"occupation" validate:"omitempty,max=80"`
	Employer          *string         `json:"employer" validate:"omitempty,max=120"`
	AnnualIncomeMinor *int64          `json:"annual_income_minor" validate:"omitempty,min=0"`
	Address           json.RawMessage `json:"address"`
	CustomFields      json.RawMessage `json:"custom_fields"`
}

type guardianPatch struct {
	FullName          *string         `json:"full_name" validate:"omitempty,min=2,max=120"`
	Phone             *string         `json:"phone" validate:"omitempty,min=5,max=30"`
	AltPhone          *string         `json:"alt_phone" validate:"omitempty,max=30"`
	Email             *string         `json:"email" validate:"omitempty,max=254"`
	NationalID        *string         `json:"national_id" validate:"omitempty,max=40"`
	Occupation        *string         `json:"occupation" validate:"omitempty,max=80"`
	Employer          *string         `json:"employer" validate:"omitempty,max=120"`
	AnnualIncomeMinor *int64          `json:"annual_income_minor" validate:"omitempty,min=0"`
	Address           json.RawMessage `json:"address"`
	CustomFields      json.RawMessage `json:"custom_fields"`
}

type linkFlags struct {
	Relationship     string `json:"relationship" validate:"required,oneof=father mother guardian grandparent sibling uncle aunt other"`
	IsPrimaryContact *bool  `json:"is_primary_contact"`
	IsFeePayer       *bool  `json:"is_fee_payer"`
	CanPickup        *bool  `json:"can_pickup"`
	LivesWith        *bool  `json:"lives_with"`
}

// studentGuardianRequest links an existing guardian (guardian_id) or creates one (guardian).
type studentGuardianRequest struct {
	GuardianID *string         `json:"guardian_id" validate:"omitempty,uuid"`
	Guardian   *guardianFields `json:"guardian"`
	linkFlags
}

type studentRequest struct {
	BranchID       string                   `json:"branch_id" validate:"required,uuid"`
	AdmissionNo    *string                  `json:"admission_no" validate:"omitempty,min=1,max=30"` // generated when omitted
	FirstName      string                   `json:"first_name" validate:"required,min=1,max=80"`
	LastName       string                   `json:"last_name" validate:"max=80"`
	DOB            string                   `json:"dob" validate:"required,datetime=2006-01-02"`
	Gender         string                   `json:"gender" validate:"required,oneof=male female other"`
	BloodGroup     *string                  `json:"blood_group" validate:"omitempty,oneof=A+ A- B+ B- AB+ AB- O+ O-"`
	NationalID     *string                  `json:"national_id" validate:"omitempty,max=40"`
	Religion       *string                  `json:"religion" validate:"omitempty,max=40"`
	Nationality    *string                  `json:"nationality" validate:"omitempty,len=2,alpha"`
	Address        json.RawMessage          `json:"address"`
	PreviousSchool *string                  `json:"previous_school" validate:"omitempty,max=160"`
	MedicalNotes   *string                  `json:"medical_notes" validate:"omitempty,max=2000"`
	AdmissionDate  *string                  `json:"admission_date" validate:"omitempty,datetime=2006-01-02"`
	Category       *string                  `json:"category" validate:"omitempty,max=40"`
	HouseID        *string                  `json:"house_id" validate:"omitempty,uuid"`
	CustomFields   json.RawMessage          `json:"custom_fields"`
	Enrollment     *enrollmentRequest       `json:"enrollment"`
	Guardians      []studentGuardianRequest `json:"guardians" validate:"max=6,dive"`
	Documents      []documentRequest        `json:"documents" validate:"max=20,dive"` // uploaded files to attach (D045)
}

type studentPatch struct {
	FirstName      *string         `json:"first_name" validate:"omitempty,min=1,max=80"`
	LastName       *string         `json:"last_name" validate:"omitempty,max=80"`
	DOB            *string         `json:"dob" validate:"omitempty,datetime=2006-01-02"`
	Gender         *string         `json:"gender" validate:"omitempty,oneof=male female other"`
	BloodGroup     *string         `json:"blood_group" validate:"omitempty,oneof=A+ A- B+ B- AB+ AB- O+ O-"`
	NationalID     *string         `json:"national_id" validate:"omitempty,max=40"`
	Religion       *string         `json:"religion" validate:"omitempty,max=40"`
	Nationality    *string         `json:"nationality" validate:"omitempty,max=2"`
	Address        json.RawMessage `json:"address"`
	PreviousSchool *string         `json:"previous_school" validate:"omitempty,max=160"`
	MedicalNotes   *string         `json:"medical_notes" validate:"omitempty,max=2000"`
	AdmissionDate  *string         `json:"admission_date" validate:"omitempty,datetime=2006-01-02"`
	Category       *string         `json:"category" validate:"omitempty,max=40"`
	HouseID        *string         `json:"house_id" validate:"omitempty,max=36"`
	CustomFields   json.RawMessage `json:"custom_fields"`
}

// ── Responses ────────────────────────────────────────────────────────────

// EnrollmentRef is the enrollment shown with a student in lists.
type EnrollmentRef struct {
	ID             uuid.UUID  `json:"id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	ClassID        uuid.UUID  `json:"class_id"`
	ClassName      string     `json:"class_name"`
	SectionID      *uuid.UUID `json:"section_id"`
	SectionName    string     `json:"section_name,omitempty"`
	RollNo         *string    `json:"roll_no"`
	Status         string     `json:"status"`
}

// StudentSummary is a row in the student list.
type StudentSummary struct {
	ID          uuid.UUID      `json:"id"`
	BranchID    uuid.UUID      `json:"branch_id"`
	AdmissionNo string         `json:"admission_no"`
	FullName    string         `json:"full_name"`
	FirstName   string         `json:"first_name"`
	LastName    string         `json:"last_name"`
	Gender      string         `json:"gender"`
	DOB         Date           `json:"dob"`
	Status      string         `json:"status"`
	PhotoFileID *uuid.UUID     `json:"photo_file_id"`
	Enrollment  *EnrollmentRef `json:"enrollment"`
	CreatedAt   time.Time      `json:"created_at"`
	// CustomFields: the school's extra fields (D093); lists show the ones marked "show in list".
	CustomFields json.RawMessage `json:"custom_fields"`
}

// GuardianLink is a guardian as seen from a student.
type GuardianLink struct {
	GuardianID       uuid.UUID  `json:"guardian_id"`
	FullName         string     `json:"full_name"`
	Phone            string     `json:"phone"`
	Email            *string    `json:"email"`
	UserID           *uuid.UUID `json:"user_id"`
	Relationship     string     `json:"relationship"`
	IsPrimaryContact bool       `json:"is_primary_contact"`
	IsFeePayer       bool       `json:"is_fee_payer"`
	CanPickup        bool       `json:"can_pickup"`
	LivesWith        bool       `json:"lives_with"`
	PortalStatus     string     `json:"portal_status"` // "" (none) | invited | active | suspended
}

// EnrollmentResponse is one year of a student's history.
type EnrollmentResponse struct {
	ID               uuid.UUID  `json:"id"`
	AcademicYearID   uuid.UUID  `json:"academic_year_id"`
	AcademicYearName string     `json:"academic_year_name"`
	ClassID          uuid.UUID  `json:"class_id"`
	ClassName        string     `json:"class_name"`
	SectionID        *uuid.UUID `json:"section_id"`
	SectionName      string     `json:"section_name,omitempty"`
	RollNo           *string    `json:"roll_no"`
	Status           string     `json:"status"`
	EnrolledOn       Date       `json:"enrolled_on"`
	LeftOn           Date       `json:"left_on"`
	LeaveReason      *string    `json:"leave_reason"`
}

// Sibling is another student sharing a guardian.
type Sibling struct {
	ID          uuid.UUID `json:"id"`
	AdmissionNo string    `json:"admission_no"`
	FullName    string    `json:"full_name"`
	BranchID    uuid.UUID `json:"branch_id"`
	Status      string    `json:"status"`
}

// StudentResponse is the student 360° view (later modules add attendance, fees and results).
type StudentResponse struct {
	ID             uuid.UUID            `json:"id"`
	BranchID       uuid.UUID            `json:"branch_id"`
	AdmissionNo    string               `json:"admission_no"`
	FirstName      string               `json:"first_name"`
	LastName       string               `json:"last_name"`
	FullName       string               `json:"full_name"`
	DOB            Date                 `json:"dob"`
	Gender         string               `json:"gender"`
	BloodGroup     *string              `json:"blood_group"`
	NationalID     *string              `json:"national_id"`
	Religion       *string              `json:"religion"`
	Nationality    *string              `json:"nationality"`
	PhotoFileID    *uuid.UUID           `json:"photo_file_id"`
	Address        json.RawMessage      `json:"address"`
	PreviousSchool *string              `json:"previous_school"`
	MedicalNotes   *string              `json:"medical_notes"`
	AdmissionDate  Date                 `json:"admission_date"`
	Category       *string              `json:"category"`
	HouseID        *uuid.UUID           `json:"house_id"`
	Status         string               `json:"status"`
	CustomFields   json.RawMessage      `json:"custom_fields"`
	Guardians      []GuardianLink       `json:"guardians"`
	Enrollments    []EnrollmentResponse `json:"enrollments"`
	Siblings       []Sibling            `json:"siblings"`
	CreatedAt      time.Time            `json:"created_at"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

// GuardianSummary is a guardian search hit.
type GuardianSummary struct {
	ID           uuid.UUID  `json:"id"`
	FullName     string     `json:"full_name"`
	Phone        string     `json:"phone"`
	Email        *string    `json:"email"`
	UserID       *uuid.UUID `json:"user_id"`
	StudentCount int32      `json:"student_count"`
}

// GuardianStudent is a ward of a guardian.
type GuardianStudent struct {
	ID           uuid.UUID `json:"id"`
	AdmissionNo  string    `json:"admission_no"`
	FullName     string    `json:"full_name"`
	BranchID     uuid.UUID `json:"branch_id"`
	Status       string    `json:"status"`
	Relationship string    `json:"relationship"`
	IsFeePayer   bool      `json:"is_fee_payer"`
}

// GuardianResponse is a guardian profile with their (visible) wards.
type GuardianResponse struct {
	ID                uuid.UUID         `json:"id"`
	UserID            *uuid.UUID        `json:"user_id"`
	FullName          string            `json:"full_name"`
	Phone             string            `json:"phone"`
	AltPhone          *string           `json:"alt_phone"`
	Email             *string           `json:"email"`
	NationalID        *string           `json:"national_id"`
	Occupation        *string           `json:"occupation"`
	Employer          *string           `json:"employer"`
	AnnualIncomeMinor *int64            `json:"annual_income_minor"`
	Address           json.RawMessage   `json:"address"`
	PhotoFileID       *uuid.UUID        `json:"photo_file_id"`
	CustomFields      json.RawMessage   `json:"custom_fields"`
	Students          []GuardianStudent `json:"students"`
	// PortalStatus is the guardian's portal access: "" (none), invited, active or suspended.
	PortalStatus string    `json:"portal_status"`
	CreatedAt    time.Time `json:"created_at"`
}
