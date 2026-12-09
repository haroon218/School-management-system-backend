package hr

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// employeeRequest is used for create (all required fields) and, decoded into employeePatch, for update.
type employeeRequest struct {
	BranchID         string          `json:"branch_id" validate:"required,uuid"`
	EmployeeCode     *string         `json:"employee_code" validate:"omitempty,min=1,max=30"` // generated when omitted
	FirstName        string          `json:"first_name" validate:"required,min=1,max=80"`
	LastName         string          `json:"last_name" validate:"max=80"`
	Gender           *string         `json:"gender" validate:"omitempty,oneof=male female other"`
	DOB              *string         `json:"dob" validate:"omitempty,datetime=2006-01-02"`
	NationalID       *string         `json:"national_id" validate:"omitempty,max=40"`
	Phone            *string         `json:"phone" validate:"omitempty,max=30"`
	Email            *string         `json:"email" validate:"omitempty,email,max=254"`
	Address          json.RawMessage `json:"address"`
	DepartmentID     *string         `json:"department_id" validate:"omitempty,uuid"`
	DesignationID    *string         `json:"designation_id" validate:"omitempty,uuid"`
	EmploymentType   string          `json:"employment_type" validate:"omitempty,oneof=permanent contract visiting probation"`
	IsTeaching       *bool           `json:"is_teaching"` // defaults to the designation's flag
	JoiningDate      string          `json:"joining_date" validate:"required,datetime=2006-01-02"`
	UserID           *string         `json:"user_id" validate:"omitempty,uuid"`
	ReportsToID      *string         `json:"reports_to_id" validate:"omitempty,uuid"` // reporting manager (H1)
	Qualifications   json.RawMessage `json:"qualifications"`
	EmergencyContact json.RawMessage `json:"emergency_contact"`
	CustomFields     json.RawMessage `json:"custom_fields"`
}

// employeePatch: every field optional; "" clears nullable references.
type employeePatch struct {
	BranchID         *string         `json:"branch_id" validate:"omitempty,uuid"`
	FirstName        *string         `json:"first_name" validate:"omitempty,min=1,max=80"`
	LastName         *string         `json:"last_name" validate:"omitempty,max=80"`
	Gender           *string         `json:"gender" validate:"omitempty,max=10"` // "" clears; values checked in the service
	DOB              *string         `json:"dob" validate:"omitempty,datetime=2006-01-02"`
	NationalID       *string         `json:"national_id" validate:"omitempty,max=40"`
	Phone            *string         `json:"phone" validate:"omitempty,max=30"`
	Email            *string         `json:"email" validate:"omitempty,max=254"`
	Address          json.RawMessage `json:"address"`
	DepartmentID     *string         `json:"department_id" validate:"omitempty,max=36"`
	DesignationID    *string         `json:"designation_id" validate:"omitempty,max=36"`
	EmploymentType   *string         `json:"employment_type" validate:"omitempty,oneof=permanent contract visiting probation"`
	IsTeaching       *bool           `json:"is_teaching"`
	JoiningDate      *string         `json:"joining_date" validate:"omitempty,datetime=2006-01-02"`
	UserID           *string         `json:"user_id" validate:"omitempty,max=36"`
	ReportsToID      *string         `json:"reports_to_id" validate:"omitempty,max=36"` // "" clears
	Qualifications   json.RawMessage `json:"qualifications"`
	EmergencyContact json.RawMessage `json:"emergency_contact"`
	CustomFields     json.RawMessage `json:"custom_fields"`
}

type statusRequest struct {
	Status   string  `json:"status" validate:"required,oneof=active on_leave resigned terminated"`
	ExitDate *string `json:"exit_date" validate:"omitempty,datetime=2006-01-02"`
}

// EmployeeSummary is a row in the staff directory.
type EmployeeSummary struct {
	ID              uuid.UUID  `json:"id"`
	BranchID        uuid.UUID  `json:"branch_id"`
	EmployeeCode    string     `json:"employee_code"`
	FullName        string     `json:"full_name"`
	FirstName       string     `json:"first_name"`
	LastName        string     `json:"last_name"`
	Phone           *string    `json:"phone"`
	Email           *string    `json:"email"`
	DepartmentID    *uuid.UUID `json:"department_id"`
	DepartmentName  string     `json:"department_name,omitempty"`
	DesignationID   *uuid.UUID `json:"designation_id"`
	DesignationName string     `json:"designation_name,omitempty"`
	EmploymentType  string     `json:"employment_type"`
	IsTeaching      bool       `json:"is_teaching"`
	JoiningDate     Date       `json:"joining_date"`
	Status          string     `json:"status"`
	UserID          *uuid.UUID `json:"user_id"`
	PhotoFileID     *uuid.UUID `json:"photo_file_id"`
	CreatedAt       time.Time  `json:"created_at"`
}

// EmployeeResponse is the full profile.
type EmployeeResponse struct {
	ID               uuid.UUID       `json:"id"`
	BranchID         uuid.UUID       `json:"branch_id"`
	UserID           *uuid.UUID      `json:"user_id"`
	EmployeeCode     string          `json:"employee_code"`
	FirstName        string          `json:"first_name"`
	LastName         string          `json:"last_name"`
	FullName         string          `json:"full_name"`
	Gender           *string         `json:"gender"`
	DOB              Date            `json:"dob"`
	NationalID       *string         `json:"national_id"`
	Phone            *string         `json:"phone"`
	Email            *string         `json:"email"`
	Address          json.RawMessage `json:"address"`
	PhotoFileID      *uuid.UUID      `json:"photo_file_id"`
	DepartmentID     *uuid.UUID      `json:"department_id"`
	DepartmentName   string          `json:"department_name,omitempty"`
	DesignationID    *uuid.UUID      `json:"designation_id"`
	DesignationName  string          `json:"designation_name,omitempty"`
	EmploymentType   string          `json:"employment_type"`
	IsTeaching       bool            `json:"is_teaching"`
	JoiningDate      Date            `json:"joining_date"`
	ExitDate         Date            `json:"exit_date"`
	Status           string          `json:"status"`
	Qualifications   json.RawMessage `json:"qualifications"`
	EmergencyContact json.RawMessage `json:"emergency_contact"`
	CustomFields     json.RawMessage `json:"custom_fields"`
	ReportsToID      *uuid.UUID      `json:"reports_to_id"`
	ReportsToName    string          `json:"reports_to_name,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}
