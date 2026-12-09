package attendance

// markRecordRequest is one explicit mark; ID is the student (or employee) id.
type markRecordRequest struct {
	StudentID  string  `json:"student_id" validate:"required_without=EmployeeID,omitempty,uuid"`
	EmployeeID string  `json:"employee_id" validate:"omitempty,uuid"`
	Status     string  `json:"status" validate:"required,oneof=present absent late half_day leave excused"`
	Remarks    *string `json:"remarks" validate:"omitempty,max=200"`
	// Staff only (D106): left before the end of the day, and overtime worked in minutes.
	EarlyLeave      bool `json:"early_leave"`
	OvertimeMinutes int  `json:"overtime_minutes" validate:"min=0,max=960"`
}

// markRequest saves a section register: everyone gets default_status (default present) unless listed.
type markRequest struct {
	Date          string              `json:"date" validate:"required,datetime=2006-01-02"`
	PeriodID      string              `json:"period_id" validate:"omitempty,uuid"`
	DefaultStatus string              `json:"default_status" validate:"omitempty,oneof=present absent late half_day leave excused"`
	Records       []markRecordRequest `json:"records" validate:"max=1000,dive"`
}

// staffMarkRequest saves a branch's staff attendance for a date.
type staffMarkRequest struct {
	BranchID      string              `json:"branch_id" validate:"required,uuid"`
	Date          string              `json:"date" validate:"required,datetime=2006-01-02"`
	DefaultStatus string              `json:"default_status" validate:"omitempty,oneof=present absent late half_day leave"`
	Records       []markRecordRequest `json:"records" validate:"max=1000,dive"`
}
