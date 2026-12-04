package timetable

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestValidateSchedule(t *testing.T) {
	ok := ScheduleInput{Name: "Regular", Weekdays: []int{5, 1, 1, 2}, Periods: []PeriodInput{
		{Name: "P1", Start: "08:00", End: "08:40"},
		{Name: "Break", Start: "08:40", End: "09:00", IsBreak: true},
		{Name: "P2", Start: "09:00", End: "09:40"},
	}}
	days, errs := validateSchedule(ok)
	if len(errs) != 0 || len(days) != 3 || days[0] != 1 || days[2] != 5 {
		t.Fatalf("valid: %v %v", days, errs)
	}

	id := uuid.New()
	bad := ScheduleInput{Weekdays: []int{7}, Periods: []PeriodInput{
		{ID: &id, Name: "P1", Start: "08:00", End: "08:45"},
		{ID: &id, Name: "P2", Start: "08:30", End: "09:10"},
		{Name: "", Start: "9:00", End: "09:40"},
		{Name: "P4", Start: "10:00", End: "10:00"},
	}}
	_, errs = validateSchedule(bad)
	codes := map[string]string{}
	for _, e := range errs {
		codes[e.Field] = e.Code
	}
	want := map[string]string{
		"name": "required", "weekdays": "invalid", "periods.1.id": "duplicate", "periods.1.start_time": "overlap",
		"periods.2.name": "required", "periods.2.start_time": "invalid", "periods.3.end_time": "before_start",
	}
	for f, c := range want {
		if codes[f] != c {
			t.Errorf("%s: got %q want %q (all %v)", f, codes[f], c, codes)
		}
	}
}

func TestClockAndOverlap(t *testing.T) {
	for in, want := range map[string]int{"00:00": 0, "08:30": 510, "23:59": 1439} {
		if got, ok := hhmm(in); !ok || got != want {
			t.Errorf("hhmm(%s) = %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"24:00", "8:30", "08:60", "ab:cd", ""} {
		if _, ok := hhmm(in); ok {
			t.Errorf("hhmm(%q) should fail", in)
		}
	}
	if !overlaps("08:00", "08:40", "08:30", "09:00") || overlaps("08:00", "08:40", "08:40", "09:00") {
		t.Fatal("overlaps")
	}
}

func TestWeekStart(t *testing.T) {
	sun := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	mon := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	if !weekStart(sun).Equal(mon) || !weekStart(mon).Equal(mon) {
		t.Fatal(weekStart(sun), weekStart(mon))
	}
}

func TestRankCandidates(t *testing.T) {
	cs := []Candidate{
		{FullName: "busy", Free: false, TeachesSubject: true},
		{FullName: "free-heavy", Free: true, PeriodsToday: 5},
		{FullName: "free-light", Free: true, PeriodsToday: 1},
		{FullName: "free-subject", Free: true, TeachesSubject: true, PeriodsToday: 6},
	}
	rankCandidates(cs)
	got := []string{cs[0].FullName, cs[1].FullName, cs[2].FullName, cs[3].FullName}
	want := []string{"free-subject", "free-light", "free-heavy", "busy"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v", got)
		}
	}
}
