//go:build integration

package app

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type genResultDTO struct {
	Timetable ttSectionDTO
	Placed    int
	Unplaced  []struct {
		SubjectName string `json:"subject_name"`
		Missing     int
	}
	NoTeacher []string `json:"no_teacher"`
}

func TestTimetableGenerate(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("gen-school", "owner@gen.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID

	var sched struct {
		Periods []struct {
			ID      uuid.UUID
			Name    string
			IsBreak bool `json:"is_break"`
		}
	}
	expect(t, a.do("POST", "/timetable/bell-schedules", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "name": "Week", "weekdays": []int{1, 2, 3, 4, 5},
		"periods": []map[string]any{
			{"name": "P1", "start_time": "08:00", "end_time": "08:40"},
			{"name": "P2", "start_time": "08:40", "end_time": "09:20"},
			{"name": "Break", "start_time": "09:20", "end_time": "09:40", "is_break": true},
			{"name": "P3", "start_time": "09:40", "end_time": "10:20"},
			{"name": "P4", "start_time": "10:20", "end_time": "11:00"},
		},
	}, &sched), 201, "schedule")
	p1, brk := sched.Periods[0].ID, sched.Periods[2].ID

	var cls, secA, secB, maths, eng, urdu, room struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Room 1", "code": "R1"}, &room), 201, "room")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A", "room_id": room.ID}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Urdu", "code": "URDU"}, &urdu), 201, "urdu")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{
			{"subject_id": maths.ID, "periods_per_week": 6},
			{"subject_id": eng.ID, "periods_per_week": 5},
			{"subject_id": urdu.ID, "periods_per_week": 4},
		}}, nil), 200, "curriculum")
	var desigs []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var teacherDesig uuid.UUID
	for _, d := range desigs {
		if d.Code == "TEACHER" {
			teacherDesig = d.ID
		}
	}
	emp := func(name string) uuid.UUID {
		var e employeeDTO
		expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": name,
			"designation_id": teacherDesig, "joining_date": "2024-08-01"}, &e), 201, name)
		return e.ID
	}
	t1, t2, t3 := emp("Ayesha"), emp("Bilal"), emp("Chand")
	assign := func(sec, sub, e uuid.UUID) {
		expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": sec, "subject_id": sub, "employee_id": e}, nil), 201, "assign")
	}
	assign(secA.ID, maths.ID, t1)
	assign(secA.ID, eng.ID, t2)
	assign(secA.ID, urdu.ID, t3)
	assign(secB.ID, maths.ID, t1)

	// Ayesha: at most two periods a day, never Monday P1. Breaks and days off can't be marked.
	cpath := "/timetable/teacher-constraints/" + t1.String()
	expect(t, a.do("PUT", cpath, tok, map[string]any{"academic_year_id": year, "unavailable": []map[string]any{{"weekday": 1, "period_id": brk}}}, nil),
		http.StatusUnprocessableEntity, "break")
	expect(t, a.do("PUT", cpath, tok, map[string]any{"academic_year_id": year, "unavailable": []map[string]any{{"weekday": 0, "period_id": p1}}}, nil),
		http.StatusUnprocessableEntity, "sunday")
	expect(t, a.do("PUT", cpath, tok, map[string]any{"academic_year_id": year, "max_periods_per_day": 0}, nil), http.StatusUnprocessableEntity, "zero")
	expect(t, a.do("PUT", cpath, tok, map[string]any{"academic_year_id": year, "max_periods_per_day": 2, "note": " Part-time ",
		"unavailable": []map[string]any{{"weekday": 1, "period_id": p1}}}, nil), 200, "constraint")

	// Section A from scratch: everything fits, within the rules.
	gpath := "/timetable/sections/" + secA.ID.String() + "/generate"
	var res genResultDTO
	expect(t, a.do("POST", gpath, tok, map[string]any{"mode": "bogus"}, nil), http.StatusUnprocessableEntity, "mode")
	expect(t, a.do("POST", gpath, tok, map[string]any{"mode": "replace"}, &res), 200, "generate A")
	if res.Placed != 15 || len(res.Unplaced) != 0 || len(res.NoTeacher) != 0 || res.Timetable.Draft == nil ||
		len(res.Timetable.Draft.Slots) != 15 || len(res.Timetable.Conflicts) != 0 {
		t.Fatalf("generate A: %+v", res)
	}
	perDay := map[int]int{}
	for _, s := range res.Timetable.Draft.Slots {
		if s.SubjectID != nil && *s.SubjectID == maths.ID {
			perDay[s.Weekday]++
			if s.Weekday == 1 && s.PeriodID == p1 {
				t.Fatal("Ayesha placed in her unavailable period")
			}
		}
	}
	for d, n := range perDay {
		if n > 2 {
			t.Fatalf("maths %d on day %d", n, d)
		}
	}
	expect(t, a.do("POST", "/timetable/sections/"+secA.ID.String()+"/publish", tok, map[string]any{}, nil), 200, "publish A")

	// Fill on a complete timetable adds nothing.
	expect(t, a.do("POST", gpath, tok, map[string]any{}, &res), 200, "fill A")
	if res.Placed != 0 || len(res.Timetable.Draft.Slots) != 15 {
		t.Fatalf("fill A: %+v", res.Placed)
	}
	expect(t, a.do("DELETE", "/timetable/sections/"+secA.ID.String()+"/draft", tok, nil, nil), 200, "discard")

	// Section B: Ayesha has 10 periods a week across both, 6 used in A, so 2 maths lessons can't fit.
	// English and Urdu have no teacher in B: placed anyway and reported.
	expect(t, a.do("POST", "/timetable/sections/"+secB.ID.String()+"/generate", tok, map[string]any{"mode": "replace"}, &res), 200, "generate B")
	if len(res.Unplaced) != 1 || res.Unplaced[0].SubjectName != "Maths" || res.Unplaced[0].Missing != 2 || res.Placed != 13 {
		t.Fatalf("generate B: %+v", res)
	}
	if !slices.Equal(res.NoTeacher, []string{"English", "Urdu"}) && !slices.Equal(res.NoTeacher, []string{"Urdu", "English"}) {
		t.Fatalf("no teacher: %v", res.NoTeacher)
	}
	if len(res.Timetable.Conflicts) != 0 {
		t.Fatalf("B conflicts: %+v", res.Timetable.Conflicts)
	}

	// Tightening Ayesha's limit makes A's published lessons break it.
	expect(t, a.do("PUT", cpath, tok, map[string]any{"academic_year_id": year, "max_periods_per_day": 1}, nil), 200, "tighten")
	var sec ttSectionDTO
	expect(t, a.do("GET", "/timetable/sections/"+secA.ID.String(), tok, nil, &sec), 200, "A")
	found := false
	for _, c := range sec.Conflicts {
		found = found || c.Kind == "max_periods"
	}
	if !found {
		t.Fatalf("expected a max_periods clash: %+v", sec.Conflicts)
	}

	var list []struct {
		EmployeeID       uuid.UUID `json:"employee_id"`
		MaxPeriodsPerDay *int      `json:"max_periods_per_day"`
		Note             *string
		Unavailable      []struct{ Weekday int }
		Load             [7]int
	}
	expect(t, a.do("GET", "/timetable/teacher-constraints?branch_id="+branch.String()+"&academic_year_id="+year.String(), tok, nil, &list), 200, "list")
	for _, c := range list {
		if c.EmployeeID != t1 {
			continue
		}
		total := 0
		for _, n := range c.Load {
			total += n
		}
		// The second PUT cleared the note and unavailable periods.
		if c.MaxPeriodsPerDay == nil || *c.MaxPeriodsPerDay != 1 || c.Note != nil || len(c.Unavailable) != 0 || total != 6 {
			t.Fatalf("ayesha: %+v", c)
		}
		found = true
	}
	if !strings.Contains(a.do("GET", "/timetable/teacher-constraints?branch_id="+branch.String(), tok, nil, nil).Body.String(), "academic_year_id") {
		t.Fatal("year is required")
	}
}
