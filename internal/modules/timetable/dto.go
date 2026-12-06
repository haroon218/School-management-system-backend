package timetable

type periodRequest struct {
	ID        *string `json:"id" validate:"omitempty,uuid"`
	Name      string  `json:"name" validate:"required,max=40"`
	StartTime string  `json:"start_time" validate:"required"`
	EndTime   string  `json:"end_time" validate:"required"`
	IsBreak   bool    `json:"is_break"`
}

// scheduleRequest creates (branch and year required) or replaces a bell schedule.
type scheduleRequest struct {
	BranchID       string          `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID string          `json:"academic_year_id" validate:"omitempty,uuid"`
	Name           string          `json:"name" validate:"required,max=60"`
	Weekdays       []int           `json:"weekdays" validate:"required,min=1,max=7"`
	Periods        []periodRequest `json:"periods" validate:"required,min=1,max=20,dive"`
}

type slotRequest struct {
	Weekday    int     `json:"weekday" validate:"min=0,max=6"`
	PeriodID   string  `json:"period_id" validate:"required,uuid"`
	SubjectID  *string `json:"subject_id" validate:"omitempty,uuid"`
	EmployeeID *string `json:"employee_id" validate:"omitempty,uuid"`
	RoomID     *string `json:"room_id" validate:"omitempty,uuid"`
}

// draftRequest replaces a section's draft lessons.
type draftRequest struct {
	Slots []slotRequest `json:"slots" validate:"max=140,dive"`
}

type publishRequest struct {
	EffectiveFrom string `json:"effective_from" validate:"omitempty,datetime=2006-01-02"`
}

type substituteRequest struct {
	SlotID               string  `json:"slot_id" validate:"required,uuid"`
	Date                 string  `json:"date" validate:"required,datetime=2006-01-02"`
	SubstituteEmployeeID string  `json:"substitute_employee_id" validate:"required,uuid"`
	Reason               *string `json:"reason" validate:"omitempty,max=200"`
}

// constraintRequest is PUT /timetable/teacher-constraints/{id} (5.12, D088).
type constraintRequest struct {
	AcademicYearID   string  `json:"academic_year_id" validate:"required,uuid"`
	MaxPeriodsPerDay *int16  `json:"max_periods_per_day"`
	Note             *string `json:"note"`
	Unavailable      []struct {
		Weekday  int16  `json:"weekday" validate:"min=0,max=6"`
		PeriodID string `json:"period_id" validate:"required,uuid"`
	} `json:"unavailable" validate:"max=140,dive"`
}

// generateRequest is POST /timetable/sections/{id}/generate.
type generateRequest struct {
	Mode string `json:"mode" validate:"omitempty,oneof=fill replace"`
}
