package academics

import (
	"encoding/json"

	"github.com/google/uuid"
)

// ── Requests ─────────────────────────────────────────────────────────────

type levelRequest struct {
	Name string `json:"name" validate:"required,min=2,max=60"`
	Sort int32  `json:"sort" validate:"min=0,max=10000"`
}

type classRequest struct {
	BranchID     string  `json:"branch_id" validate:"required,uuid"`
	ClassLevelID *string `json:"class_level_id" validate:"omitempty,uuid"`
	Name         string  `json:"name" validate:"required,min=1,max=60"`
	Code         string  `json:"code" validate:"required,min=1,max=20"`
	Sort         int32   `json:"sort" validate:"min=0,max=10000"`
}

type classUpdateRequest struct {
	ClassLevelID *string `json:"class_level_id" validate:"omitempty,max=36"` // "" clears it
	Name         *string `json:"name" validate:"omitempty,min=1,max=60"`
	Code         *string `json:"code" validate:"omitempty,min=1,max=20"`
	Sort         *int32  `json:"sort" validate:"omitempty,min=0,max=10000"`
}

type sectionRequest struct {
	ClassID        string  `json:"class_id" validate:"required,uuid"`
	AcademicYearID string  `json:"academic_year_id" validate:"required,uuid"`
	Name           string  `json:"name" validate:"required,min=1,max=30"`
	Capacity       *int32  `json:"capacity" validate:"omitempty,min=1,max=1000"`
	RoomID         *string `json:"room_id" validate:"omitempty,uuid"`
}

type sectionUpdateRequest struct {
	Name     *string `json:"name" validate:"omitempty,min=1,max=30"`
	Capacity *int32  `json:"capacity" validate:"omitempty,min=1,max=1000"`
	RoomID   *string `json:"room_id" validate:"omitempty,max=36"` // "" clears it
}

type subjectRequest struct {
	Name           string  `json:"name" validate:"required,min=2,max=80"`
	Code           string  `json:"code" validate:"required,min=1,max=20"`
	Type           string  `json:"type" validate:"omitempty,oneof=core elective co_scholastic"`
	AssessmentMode string  `json:"assessment_mode" validate:"omitempty,oneof=marks grade"`
	Color          *string `json:"color" validate:"omitempty,max=20"`
}

type subjectUpdateRequest struct {
	Name           *string `json:"name" validate:"omitempty,min=2,max=80"`
	Code           *string `json:"code" validate:"omitempty,min=1,max=20"`
	Type           *string `json:"type" validate:"omitempty,oneof=core elective co_scholastic"`
	AssessmentMode *string `json:"assessment_mode" validate:"omitempty,oneof=marks grade"`
	Color          *string `json:"color" validate:"omitempty,max=20"`
}

type electiveGroupRequest struct {
	Name       string `json:"name" validate:"required,min=1,max=60"`
	MinChoices int16  `json:"min_choices" validate:"min=0,max=20"`
	MaxChoices int16  `json:"max_choices" validate:"required,min=1,max=20"`
}

type classSubjectRequest struct {
	SubjectID      string       `json:"subject_id" validate:"required,uuid"`
	PeriodsPerWeek *int16       `json:"periods_per_week" validate:"omitempty,min=0,max=60"`
	MaxMarks       *json.Number `json:"max_marks"`
	PassMarks      *json.Number `json:"pass_marks"`
	IsOptional     bool         `json:"is_optional"`
	ElectiveGroup  *string      `json:"elective_group" validate:"omitempty,max=60"` // name of a group in this payload
}

type curriculumRequest struct {
	AcademicYearID string                 `json:"academic_year_id" validate:"required,uuid"`
	ElectiveGroups []electiveGroupRequest `json:"elective_groups" validate:"max=20,dive"`
	Subjects       []classSubjectRequest  `json:"subjects" validate:"max=60,dive"`
}

type cloneRequest struct {
	FromAcademicYearID string `json:"from_academic_year_id" validate:"required,uuid"`
	ToAcademicYearID   string `json:"to_academic_year_id" validate:"required,uuid"`
}

type houseRequest struct {
	BranchID string `json:"branch_id" validate:"required,uuid"`
	Name     string `json:"name" validate:"required,min=1,max=40"`
	Color    string `json:"color" validate:"max=20"`
}

type houseUpdateRequest struct {
	Name  *string `json:"name" validate:"omitempty,min=1,max=40"`
	Color *string `json:"color" validate:"omitempty,max=20"`
}

// ── Responses ────────────────────────────────────────────────────────────

// LevelResponse is a class level.
type LevelResponse struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Sort int32     `json:"sort"`
}

// ClassResponse is a class (grade).
type ClassResponse struct {
	ID           uuid.UUID  `json:"id"`
	BranchID     uuid.UUID  `json:"branch_id"`
	ClassLevelID *uuid.UUID `json:"class_level_id"`
	LevelName    string     `json:"level_name,omitempty"`
	Name         string     `json:"name"`
	Code         string     `json:"code"`
	Sort         int32      `json:"sort"`
}

// SectionResponse is a section of a class in a year.
type SectionResponse struct {
	ID             uuid.UUID  `json:"id"`
	ClassID        uuid.UUID  `json:"class_id"`
	ClassName      string     `json:"class_name"`
	BranchID       uuid.UUID  `json:"branch_id"`
	AcademicYearID uuid.UUID  `json:"academic_year_id"`
	Name           string     `json:"name"`
	Capacity       *int32     `json:"capacity"`
	ClassTeacherID *uuid.UUID `json:"class_teacher_id"`
	RoomID         *uuid.UUID `json:"room_id"`
	RoomCode       string     `json:"room_code,omitempty"`
}

// SubjectResponse is a subject.
type SubjectResponse struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Code           string    `json:"code"`
	Type           string    `json:"type"`
	AssessmentMode string    `json:"assessment_mode"`
	Color          *string   `json:"color"`
}

// ElectiveGroupResponse is a choose-N-of-M group.
type ElectiveGroupResponse struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	MinChoices int16     `json:"min_choices"`
	MaxChoices int16     `json:"max_choices"`
}

// ClassSubjectResponse is a subject offered in a class in a year.
type ClassSubjectResponse struct {
	ID              uuid.UUID    `json:"id"`
	SubjectID       uuid.UUID    `json:"subject_id"`
	SubjectName     string       `json:"subject_name"`
	SubjectCode     string       `json:"subject_code"`
	SubjectType     string       `json:"subject_type"`
	PeriodsPerWeek  *int16       `json:"periods_per_week"`
	MaxMarks        *json.Number `json:"max_marks"`
	PassMarks       *json.Number `json:"pass_marks"`
	IsOptional      bool         `json:"is_optional"`
	ElectiveGroupID *uuid.UUID   `json:"elective_group_id"`
	Sort            int32        `json:"sort"`
}

// CurriculumResponse is a class's subjects and elective groups for one year.
type CurriculumResponse struct {
	ClassID        uuid.UUID               `json:"class_id"`
	AcademicYearID uuid.UUID               `json:"academic_year_id"`
	ElectiveGroups []ElectiveGroupResponse `json:"elective_groups"`
	Subjects       []ClassSubjectResponse  `json:"subjects"`
}

// CloneResult counts what "clone from last year" copied.
type CloneResult struct {
	Sections       int `json:"sections"`
	ElectiveGroups int `json:"elective_groups"`
	ClassSubjects  int `json:"class_subjects"`
}

// HouseResponse is a house.
type HouseResponse struct {
	ID               uuid.UUID  `json:"id"`
	BranchID         uuid.UUID  `json:"branch_id"`
	Name             string     `json:"name"`
	Color            string     `json:"color"`
	MasterEmployeeID *uuid.UUID `json:"master_employee_id"`
}
