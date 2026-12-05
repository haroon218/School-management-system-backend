package learning

import (
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Syllabus and lesson plans (3.12, D058).

const (
	permPlanView   = "learning.plan.view"
	permPlanAssign = "learning.plan.assign"
	permPlanManage = "learning.plan.manage"

	PlanPlanned = "planned"
	PlanDone    = "done"
	PlanSkipped = "skipped"

	// Coverage of a unit or topic in one section.
	UnitNotStarted = "not_started"
	UnitPlanned    = "planned"
	UnitInProgress = "in_progress"
	UnitCovered    = "covered"

	maxPlanRangeDays = 186
)

var (
	errUnit            = apperr.NotFound("Syllabus unit")
	errPlan            = apperr.NotFound("Lesson plan")
	errNotYourPlan     = apperr.ForbiddenCode("not_your_class", "You can only plan lessons for the classes and subjects you teach.")
	errUnitDepth       = apperr.Rule("too_deep", "Topics can't have topics of their own.")
	errUnitInUse       = apperr.Conflict("unit_in_use", "Lesson plans point at this unit or its topics; move them first.")
	errPlanDone        = apperr.Conflict("plan_done", "This lesson is marked done; mark it planned again before deleting it.")
	errFutureLesson    = apperr.Rule("future_lesson", "A lesson can't be marked done before its date.")
	errSyllabusExists  = apperr.Conflict("syllabus_not_empty", "This class subject already has a syllabus this year.")
	errNothingToCopy   = apperr.Rule("nothing_to_copy", "No earlier year has a syllabus for this class subject.")
	errPlanRangeTooBig = apperr.BadRequest("range_too_long", "Ask for at most 186 days at a time.")
)

// SyllabusUnit is a unit, or a topic under a unit. Coverage fields are filled when a section is given.
type SyllabusUnit struct {
	ID             uuid.UUID      `json:"id"`
	ParentID       *uuid.UUID     `json:"parent_id"`
	Title          string         `json:"title"`
	Sort           int            `json:"sort"`
	PlannedPeriods *int           `json:"planned_periods"`
	PlanCount      int            `json:"plan_count"`
	DonePeriods    int            `json:"done_periods"`
	LastDone       *string        `json:"last_done"`
	Status         string         `json:"status,omitempty"`
	Topics         []SyllabusUnit `json:"topics"`
}

// Syllabus is a class subject's units in a year, with one section's coverage when asked for.
type Syllabus struct {
	ClassID        uuid.UUID      `json:"class_id"`
	ClassName      string         `json:"class_name"`
	SubjectID      uuid.UUID      `json:"subject_id"`
	SubjectName    string         `json:"subject_name"`
	AcademicYearID uuid.UUID      `json:"academic_year_id"`
	SectionID      *uuid.UUID     `json:"section_id"`
	Editable       bool           `json:"editable"`
	Units          []SyllabusUnit `json:"units"`
	TopicCount     int            `json:"topic_count"`
	CoveredCount   int            `json:"covered_count"`
	PlannedPeriods int            `json:"planned_periods"`
	DonePeriods    int            `json:"done_periods"`
	Percent        int            `json:"percent"`
}

// unitRow is what buildSyllabus needs from a query row.
type unitRow struct {
	ID             uuid.UUID
	ParentID       *uuid.UUID
	Title          string
	Sort           int16
	PlannedPeriods *int16
	PlanCount      int32
	DonePeriods    int32
	PlannedCount   int32
	LastDone       string
}

// buildSyllabus nests topics under their units (rows come sorted) and works out coverage when withSection:
// a topic (a unit without topics) is covered once a lesson on it is done; a unit with topics is covered when all
// of them are. Planned periods of a unit default to the sum of its topics'.
func buildSyllabus(rows []unitRow, withSection bool) (units []SyllabusUnit, topics, covered, planned, done int) {
	units = []SyllabusUnit{}
	index := map[uuid.UUID]int{}
	planning := map[uuid.UUID]int32{}
	for _, r := range rows {
		u := SyllabusUnit{ID: r.ID, ParentID: r.ParentID, Title: r.Title, Sort: int(r.Sort), PlanCount: int(r.PlanCount),
			DonePeriods: int(r.DonePeriods), Topics: []SyllabusUnit{}}
		if r.PlannedPeriods != nil {
			v := int(*r.PlannedPeriods)
			u.PlannedPeriods = &v
		}
		if r.LastDone != "" {
			v := r.LastDone
			u.LastDone = &v
		}
		planning[r.ID] = r.PlannedCount
		if r.ParentID == nil {
			index[r.ID] = len(units)
			units = append(units, u)
		} else if i, ok := index[*r.ParentID]; ok {
			units[i].Topics = append(units[i].Topics, u)
		}
	}
	leaf := func(u *SyllabusUnit) {
		topics++
		done += u.DonePeriods
		if !withSection {
			return
		}
		switch {
		case u.DonePeriods > 0:
			u.Status = UnitCovered
			covered++
		case planning[u.ID] > 0:
			u.Status = UnitPlanned
		default:
			u.Status = UnitNotStarted
		}
	}
	for i := range units {
		u := &units[i]
		if len(u.Topics) == 0 {
			leaf(u)
			if u.PlannedPeriods != nil {
				planned += *u.PlannedPeriods
			}
			continue
		}
		done += u.DonePeriods
		sum, nCovered, started, anyPlanned := 0, 0, u.DonePeriods > 0, planning[u.ID] > 0
		for j := range u.Topics {
			t := &u.Topics[j]
			leaf(t)
			if t.PlannedPeriods != nil {
				sum += *t.PlannedPeriods
			}
			switch t.Status {
			case UnitCovered:
				nCovered++
			case UnitPlanned:
				anyPlanned = true
			}
		}
		if u.PlannedPeriods != nil {
			planned += *u.PlannedPeriods
		} else {
			planned += sum
		}
		if !withSection {
			continue
		}
		switch {
		case nCovered == len(u.Topics):
			u.Status = UnitCovered
		case nCovered > 0 || started:
			u.Status = UnitInProgress
		case anyPlanned:
			u.Status = UnitPlanned
		default:
			u.Status = UnitNotStarted
		}
	}
	return units, topics, covered, planned, done
}

func percent(part, whole int) int {
	if whole <= 0 {
		return 0
	}
	return part * 100 / whole
}

// LessonPlanSummary is a row of the planner.
type LessonPlanSummary struct {
	ID             uuid.UUID  `json:"id"`
	BranchID       uuid.UUID  `json:"branch_id"`
	SectionID      uuid.UUID  `json:"section_id"`
	SectionName    string     `json:"section_name"`
	ClassName      string     `json:"class_name"`
	SubjectID      uuid.UUID  `json:"subject_id"`
	SubjectName    string     `json:"subject_name"`
	SyllabusUnitID *uuid.UUID `json:"syllabus_unit_id"`
	UnitTitle      string     `json:"unit_title"`
	PlannedDate    Date       `json:"planned_date"`
	Periods        int        `json:"periods"`
	Title          string     `json:"title"`
	Status         string     `json:"status"`
	CompletedAt    *time.Time `json:"completed_at"`
	Overdue        bool       `json:"overdue"`
}

// LessonPlan is one lesson plan in full.
type LessonPlan struct {
	LessonPlanSummary
	ClassID         uuid.UUID `json:"class_id"`
	ParentUnitTitle string    `json:"parent_unit_title"`
	Objectives      *string   `json:"objectives"`
	Content         *string   `json:"content"`
	Resources       *string   `json:"resources"`
	Reflection      *string   `json:"reflection"`
	CreatedByName   string    `json:"created_by_name"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	Editable        bool      `json:"editable"`
}

// Coverage is one section subject's progress through its syllabus.
type Coverage struct {
	SectionID      uuid.UUID `json:"section_id"`
	SectionName    string    `json:"section_name"`
	ClassID        uuid.UUID `json:"class_id"`
	ClassName      string    `json:"class_name"`
	BranchID       uuid.UUID `json:"branch_id"`
	SubjectID      uuid.UUID `json:"subject_id"`
	SubjectName    string    `json:"subject_name"`
	Topics         int       `json:"topics"`
	Covered        int       `json:"covered"`
	Percent        int       `json:"percent"`
	PlannedPeriods int       `json:"planned_periods"`
	DonePeriods    int       `json:"done_periods"`
	Overdue        int       `json:"overdue"`
	Upcoming       int       `json:"upcoming"`
	LastDone       *string   `json:"last_done"`
}

type unitRequest struct {
	ClassID        string  `json:"class_id" validate:"required,uuid"`
	SubjectID      string  `json:"subject_id" validate:"required,uuid"`
	ParentID       *string `json:"parent_id" validate:"omitempty,uuid"`
	Title          string  `json:"title" validate:"required,max=200"`
	PlannedPeriods *int    `json:"planned_periods" validate:"omitempty,min=0,max=500"`
}

type unitUpdateRequest struct {
	Title          string `json:"title" validate:"required,max=200"`
	PlannedPeriods *int   `json:"planned_periods" validate:"omitempty,min=0,max=500"`
}

type orderRequest struct {
	ClassID   string   `json:"class_id" validate:"required,uuid"`
	SubjectID string   `json:"subject_id" validate:"required,uuid"`
	ParentID  *string  `json:"parent_id" validate:"omitempty,uuid"`
	IDs       []string `json:"ids" validate:"required,min=1,max=200,dive,uuid"`
}

type copyRequest struct {
	ClassID   string `json:"class_id" validate:"required,uuid"`
	SubjectID string `json:"subject_id" validate:"required,uuid"`
}

type planRequest struct {
	SectionID      string  `json:"section_id" validate:"required,uuid"`
	SubjectID      string  `json:"subject_id" validate:"required,uuid"`
	SyllabusUnitID *string `json:"syllabus_unit_id" validate:"omitempty,uuid"`
	PlannedDate    string  `json:"planned_date" validate:"required,datetime=2006-01-02"`
	Periods        int     `json:"periods" validate:"omitempty,min=1,max=10"`
	Title          string  `json:"title" validate:"required,max=200"`
	Objectives     *string `json:"objectives" validate:"omitempty,max=4000"`
	Content        *string `json:"content" validate:"omitempty,max=10000"`
	Resources      *string `json:"resources" validate:"omitempty,max=2000"`
}

type planStatusRequest struct {
	Status     string  `json:"status" validate:"required,oneof=planned done skipped"`
	Reflection *string `json:"reflection" validate:"omitempty,max=4000"`
}

// sameIDs reports whether got is a reordering of want (no repeats, nothing missing or extra).
func sameIDs(want []uuid.UUID, got []uuid.UUID) bool {
	if len(want) != len(got) {
		return false
	}
	seen := make(map[uuid.UUID]bool, len(want))
	for _, id := range want {
		seen[id] = true
	}
	for _, id := range got {
		if !seen[id] {
			return false
		}
		delete(seen, id)
	}
	return true
}
