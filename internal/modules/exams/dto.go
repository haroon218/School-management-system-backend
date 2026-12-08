package exams

type bandRequest struct {
	Min        Score  `json:"min_percent"`
	Max        Score  `json:"max_percent"`
	Grade      string `json:"grade" validate:"required,max=8"`
	GradePoint *Score `json:"grade_point"`
	Remark     string `json:"remark" validate:"max=60"`
	IsFail     bool   `json:"is_fail"`
}

type scaleRequest struct {
	Name      string        `json:"name" validate:"required,max=60"`
	Type      string        `json:"type" validate:"required,oneof=grade gpa"`
	IsDefault bool          `json:"is_default"`
	Bands     []bandRequest `json:"bands" validate:"required,min=1,max=20,dive"`
}

type typeRequest struct {
	Name          string `json:"name" validate:"required,max=60"`
	Code          string `json:"code" validate:"required"`
	DefaultWeight *Score `json:"default_weight"`
}

// examRequest creates (branch and year required) or updates an exam.
type examRequest struct {
	BranchID         string    `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID   string    `json:"academic_year_id" validate:"omitempty,uuid"`
	TermID           *string   `json:"term_id" validate:"omitempty,uuid"`
	AssessmentTypeID string    `json:"assessment_type_id" validate:"required,uuid"`
	Name             string    `json:"name" validate:"required,max=80"`
	StartDate        *string   `json:"start_date" validate:"omitempty,datetime=2006-01-02"`
	EndDate          *string   `json:"end_date" validate:"omitempty,datetime=2006-01-02"`
	GradingScaleID   *string   `json:"grading_scale_id" validate:"omitempty,uuid"`
	BlockDefaulters  bool      `json:"block_defaulters"`
	MarksDueOn       *string   `json:"marks_due_on" validate:"omitempty,datetime=2006-01-02"`
	Sessions         []Session `json:"sessions" validate:"max=4"`
	ClassIDs         []string  `json:"class_ids" validate:"required,min=1,max=60,dive,uuid"`
	WithPapers       bool      `json:"with_papers"`
	// Kind and ParentExamID are set on create only (E5).
	Kind         string  `json:"kind" validate:"omitempty,oneof=regular supplementary improvement"`
	ParentExamID *string `json:"parent_exam_id" validate:"omitempty,uuid"`
}

type statusRequest struct {
	Status string `json:"status" validate:"required,oneof=draft scheduled ongoing marks_entry"`
}

type invigilatorRequest struct {
	EmployeeID string  `json:"employee_id" validate:"required,uuid"`
	RoomID     *string `json:"room_id" validate:"omitempty,uuid"`
}

type paperRequest struct {
	ClassID      string               `json:"class_id" validate:"required,uuid"`
	SubjectID    string               `json:"subject_id" validate:"required,uuid"`
	Date         *string              `json:"date" validate:"omitempty,datetime=2006-01-02"`
	StartTime    string               `json:"start_time"`
	EndTime      string               `json:"end_time"`
	RoomID       *string              `json:"room_id" validate:"omitempty,uuid"`
	MaxMarks     Score                `json:"max_marks"`
	PassMarks    Score                `json:"pass_marks"`
	Components   []Component          `json:"components" validate:"max=6"`
	Invigilators []invigilatorRequest `json:"invigilators" validate:"max=10,dive"`
}

type papersRequest struct {
	Papers []paperRequest `json:"papers" validate:"max=400,dive"`
}

type marksRequest struct {
	Records []MarkInput `json:"records" validate:"max=300"`
	Submit  bool        `json:"submit"`
}

type returnRequest struct {
	Reason string `json:"reason" validate:"required,max=300"`
}

type seatingRoomRequest struct {
	RoomID string `json:"room_id" validate:"required,uuid"`
	Rows   int    `json:"rows" validate:"min=1,max=50"`
	Cols   int    `json:"cols" validate:"min=1,max=30"`
}

type seatingRoomsRequest struct {
	Rooms []seatingRoomRequest `json:"rooms" validate:"max=40,dive"`
}

type seatingRequest struct {
	Mix   bool   `json:"mix"`
	Gap   bool   `json:"gap"`
	Order string `json:"order" validate:"omitempty,oneof=roll name admission"`
}

type autoInvigilateRequest struct {
	StaffIDs []string `json:"staff_ids" validate:"required,min=1,max=300,dive,uuid"`
	PerRoom  int      `json:"per_room" validate:"min=1,max=3"`
}

type admitInstructionsRequest struct {
	Instructions string `json:"instructions" validate:"max=2000"`
}

type admitReleaseRequest struct {
	EnrollmentIDs []string `json:"enrollment_ids" validate:"required,min=1,max=500,dive,uuid"`
	Reason        string   `json:"reason" validate:"max=300"`
}

type candidateRequest struct {
	EnrollmentID string   `json:"enrollment_id" validate:"required,uuid"`
	SubjectIDs   []string `json:"subject_ids" validate:"required,min=1,max=30,dive,uuid"`
}

type candidatesRequest struct {
	Candidates []candidateRequest `json:"candidates" validate:"max=2000,dive"`
}
