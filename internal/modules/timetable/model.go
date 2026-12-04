package timetable

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

// Date is a calendar date written as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

const maxPeriods = 20

// PeriodInput is one row of a bell schedule. ID is set for an existing period (keeps slots pointing at it).
type PeriodInput struct {
	ID      *uuid.UUID
	Name    string
	Start   string // HH:MM
	End     string // HH:MM
	IsBreak bool
}

// ScheduleInput creates or replaces a bell schedule.
type ScheduleInput struct {
	BranchID       uuid.UUID
	AcademicYearID uuid.UUID
	Name           string
	Weekdays       []int
	Periods        []PeriodInput
}

func fe(field, code, msg string) apperr.FieldError {
	return apperr.FieldError{Field: field, Code: code, Message: msg}
}

// hhmm parses HH:MM (00:00–23:59) to minutes.
func hhmm(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	h, err1 := strconv.Atoi(s[:2])
	m, err2 := strconv.Atoi(s[3:])
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

// validateSchedule checks a schedule's weekdays and periods: valid, sorted-able, non-overlapping times.
// It returns the weekdays de-duplicated and sorted.
func validateSchedule(in ScheduleInput) ([]int, []apperr.FieldError) {
	var errs []apperr.FieldError
	if in.Name == "" {
		errs = append(errs, fe("name", "required", "Name the schedule."))
	}
	days := slices.Clone(in.Weekdays)
	slices.Sort(days)
	days = slices.Compact(days)
	if len(days) == 0 {
		errs = append(errs, fe("weekdays", "required", "Pick at least one day."))
	}
	for _, d := range days {
		if d < 0 || d > 6 {
			errs = append(errs, fe("weekdays", "invalid", "Weekdays are 0 (Sunday) to 6 (Saturday)."))
			break
		}
	}
	if len(in.Periods) == 0 {
		errs = append(errs, fe("periods", "required", "Add at least one period."))
	}
	if len(in.Periods) > maxPeriods {
		errs = append(errs, fe("periods", "max", fmt.Sprintf("A schedule has at most %d periods.", maxPeriods)))
	}
	type span struct{ i, from, to int }
	var spans []span
	ids := map[uuid.UUID]bool{}
	for i, p := range in.Periods {
		f := "periods." + strconv.Itoa(i)
		if p.Name == "" {
			errs = append(errs, fe(f+".name", "required", "Name the period."))
		}
		if p.ID != nil {
			if ids[*p.ID] {
				errs = append(errs, fe(f+".id", "duplicate", "This period is listed twice."))
			}
			ids[*p.ID] = true
		}
		from, ok1 := hhmm(p.Start)
		to, ok2 := hhmm(p.End)
		switch {
		case !ok1:
			errs = append(errs, fe(f+".start_time", "invalid", "Use HH:MM."))
		case !ok2:
			errs = append(errs, fe(f+".end_time", "invalid", "Use HH:MM."))
		case to <= from:
			errs = append(errs, fe(f+".end_time", "before_start", "The period must end after it starts."))
		default:
			spans = append(spans, span{i, from, to})
		}
	}
	slices.SortFunc(spans, func(a, b span) int { return a.from - b.from })
	for k := 1; k < len(spans); k++ {
		if spans[k].from < spans[k-1].to {
			errs = append(errs, fe("periods."+strconv.Itoa(spans[k].i)+".start_time", "overlap",
				"This period overlaps "+in.Periods[spans[k-1].i].Name+"."))
		}
	}
	return days, errs
}

// overlaps reports whether two HH:MM ranges overlap.
func overlaps(aStart, aEnd, bStart, bEnd string) bool { return aStart < bEnd && bStart < aEnd }

// weekStart is the Monday on or before d.
func weekStart(d time.Time) time.Time { return d.AddDate(0, 0, -((int(d.Weekday()) + 6) % 7)) }

// Candidate is a possible substitute for a lesson.
type Candidate struct {
	EmployeeID     uuid.UUID `json:"employee_id"`
	FullName       string    `json:"full_name"`
	Free           bool      `json:"free"`
	TeachesSubject bool      `json:"teaches_subject"`
	PeriodsToday   int       `json:"periods_today"`
}

// rankCandidates orders free teachers first, then those who teach the subject, then the lightest day.
func rankCandidates(cs []Candidate) {
	slices.SortStableFunc(cs, func(a, b Candidate) int {
		switch {
		case a.Free != b.Free:
			return boolOrder(a.Free)
		case a.TeachesSubject != b.TeachesSubject:
			return boolOrder(a.TeachesSubject)
		case a.PeriodsToday != b.PeriodsToday:
			return a.PeriodsToday - b.PeriodsToday
		}
		return 0
	})
}

func boolOrder(first bool) int {
	if first {
		return -1
	}
	return 1
}
