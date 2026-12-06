//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type ttSlotDTO struct {
	ID           uuid.UUID
	Weekday      int
	PeriodID     uuid.UUID  `json:"period_id"`
	SubjectID    *uuid.UUID `json:"subject_id"`
	EmployeeID   *uuid.UUID `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	SectionName  string     `json:"section_name"`
}

type ttVersionDTO struct {
	ID            uuid.UUID
	Version       int
	Status        string
	EffectiveFrom *string `json:"effective_from"`
	Slots         []ttSlotDTO
}

type ttSectionDTO struct {
	Published *ttVersionDTO
	Draft     *ttVersionDTO
	History   []ttVersionDTO
	Conflicts []struct {
		Kind             string
		OtherSectionName string `json:"other_section_name"`
	}
	SubjectLoad []struct {
		SubjectID uuid.UUID `json:"subject_id"`
		Scheduled int
	} `json:"subject_load"`
}

type ttDayDTO struct {
	Absent []struct {
		EmployeeID uuid.UUID `json:"employee_id"`
		Lessons    int
		Covered    int
	}
	Lessons []struct {
		Slot          ttSlotDTO
		TeacherAbsent bool `json:"teacher_absent"`
		Substitution  *struct {
			ID                     uuid.UUID
			SubstituteEmployeeName string `json:"substitute_employee_name"`
		}
	}
}

func TestTimetable(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("tt-school", "owner@tt.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	b := branch.String()
	expect(t, a.do("PUT", "/branches/"+b+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")
	var daily struct{ Date string }
	expect(t, a.do("GET", "/attendance/daily?branch_id="+b, tok, nil, &daily), 200, "today")
	today := daily.Date
	td, _ := time.Parse(time.DateOnly, today)
	wd := int(td.Weekday())

	// Bell schedule: every day, two periods around a break.
	type period struct {
		ID        uuid.UUID
		Name      string
		StartTime string `json:"start_time"`
		EndTime   string `json:"end_time"`
		IsBreak   bool   `json:"is_break"`
	}
	var sched struct {
		ID       uuid.UUID
		Weekdays []int
		Periods  []period
	}
	periods := []map[string]any{
		{"name": "P1", "start_time": "08:00", "end_time": "08:40"},
		{"name": "Break", "start_time": "08:40", "end_time": "09:00", "is_break": true},
		{"name": "P2", "start_time": "09:00", "end_time": "09:40"},
	}
	expect(t, a.do("POST", "/timetable/bell-schedules", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "name": "Regular", "weekdays": []int{0, 1, 2, 3, 4, 5, 6}, "periods": periods,
	}, &sched), 201, "schedule")
	if len(sched.Periods) != 3 || len(sched.Weekdays) != 7 || !sched.Periods[1].IsBreak {
		t.Fatalf("schedule: %+v", sched)
	}
	p1, brk, p2 := sched.Periods[0].ID, sched.Periods[1].ID, sched.Periods[2].ID
	expect(t, a.do("POST", "/timetable/bell-schedules", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "name": "Friday", "weekdays": []int{5}, "periods": periods,
	}, nil), 409, "weekday taken")
	expect(t, a.do("POST", "/timetable/bell-schedules", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "name": "Bad", "weekdays": []int{5},
		"periods": []map[string]any{{"name": "P1", "start_time": "08:00", "end_time": "09:00"}, {"name": "P2", "start_time": "08:30", "end_time": "09:30"}},
	}, nil), 422, "overlapping periods")

	// Structure: two sections, three subjects (two in the curriculum), three teachers, a room.
	var cls, secA, secB, maths, eng, art, room struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Art", "code": "ART"}, &art), 201, "art")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID, "periods_per_week": 5}, {"subject_id": eng.ID}}}, nil), 200, "curriculum")
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Room 1", "code": "R1"}, &room), 201, "room")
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
	roles := a.roles(tok)
	teacherTok, mem := a.inviteAndAccept(tok, "t1@tt.test", roles["teacher"].ID)
	emp := func(name string, user *uuid.UUID) uuid.UUID {
		var e employeeDTO
		body := map[string]any{"branch_id": branch, "first_name": name, "designation_id": teacherDesig, "joining_date": "2024-08-01"}
		if user != nil {
			body["user_id"] = user
		}
		expect(t, a.do("POST", "/employees", tok, body, &e), 201, name)
		return e.ID
	}
	t1, t2, t3 := emp("Ayesha", &mem.UserID), emp("Bilal", nil), emp("Chand", nil)
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": secB.ID, "subject_id": maths.ID, "employee_id": t3}, nil), 201, "t3 teaches maths")

	var look struct {
		Sections    []struct{ ID uuid.UUID }
		Staff       []struct{ Teaches bool }
		Rooms       []struct{ Code string }
		Assignments []struct {
			EmployeeID uuid.UUID `json:"employee_id"`
		}
	}
	expect(t, a.do("GET", "/timetable/lookups?branch_id="+b+"&academic_year_id="+year.String(), teacherTok, nil, &look), 200, "lookups")
	if len(look.Sections) != 2 || len(look.Staff) != 3 || len(look.Rooms) != 1 || len(look.Assignments) != 1 || look.Assignments[0].EmployeeID != t3 {
		t.Fatalf("lookups: %+v", look)
	}

	// Section A draft: P1 maths (T1, room 1), P2 English (T2).
	aPath := "/timetable/sections/" + secA.ID.String()
	bPath := "/timetable/sections/" + secB.ID.String()
	slot := func(p uuid.UUID, sub, emp any, rm any) map[string]any {
		return map[string]any{"weekday": wd, "period_id": p, "subject_id": sub, "employee_id": emp, "room_id": rm}
	}
	var tt ttSectionDTO
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(brk, maths.ID, t1, nil)}}, nil), 422, "lesson in a break")
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, art.ID, t1, nil)}}, nil), 422, "subject not in class")
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, maths.ID, t1, nil), slot(p1, eng.ID, t2, nil)}}, nil), 422, "two in a period")
	expect(t, a.do("POST", aPath+"/publish", tok, map[string]any{}, nil), 409, "nothing to publish")
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, maths.ID, t1, room.ID), slot(p2, eng.ID, t2, nil)}}, &tt), 200, "A draft")
	if tt.Draft == nil || len(tt.Draft.Slots) != 2 || tt.Published != nil || len(tt.Conflicts) != 0 || tt.SubjectLoad[0].Scheduled != 1 {
		t.Fatalf("A draft: %+v", tt)
	}
	expect(t, a.do("POST", aPath+"/publish", tok, map[string]any{}, &tt), 200, "publish A")
	if tt.Draft != nil || tt.Published == nil || tt.Published.Version != 1 || *tt.Published.EffectiveFrom != today {
		t.Fatalf("A published: %+v", tt)
	}
	var aP1 uuid.UUID
	for _, s := range tt.Published.Slots {
		if s.PeriodID == p1 {
			aP1 = s.ID
		}
	}

	// Section B clashes with A on teacher and room at P1; publishing is refused until fixed.
	expect(t, a.do("PUT", bPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, eng.ID, t1, room.ID)}}, &tt), 200, "B clashing draft")
	if len(tt.Conflicts) != 2 || tt.Conflicts[0].OtherSectionName != "A" {
		t.Fatalf("conflicts: %+v", tt.Conflicts)
	}
	expect(t, a.do("POST", bPath+"/publish", tok, map[string]any{}, nil), 409, "publish with clashes")
	expect(t, a.do("PUT", bPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, eng.ID, t2, nil), slot(p2, maths.ID, t3, room.ID)}}, &tt), 200, "B draft")
	if len(tt.Conflicts) != 0 {
		t.Fatalf("still clashing: %+v", tt.Conflicts)
	}
	expect(t, a.do("POST", bPath+"/publish", tok, map[string]any{"effective_from": today}, nil), 200, "publish B")

	// Teacher and room weeks.
	var week struct {
		Slots         []ttSlotDTO
		Substitutions []struct {
			SubstituteEmployeeName string `json:"substitute_employee_name"`
		}
	}
	expect(t, a.do("GET", "/timetable/teachers/"+t2.String()+"?date="+today, tok, nil, &week), 200, "t2 week")
	if len(week.Slots) != 2 {
		t.Fatalf("t2 week: %+v", week)
	}
	expect(t, a.do("GET", "/timetable/rooms/"+room.ID.String(), tok, nil, &week), 200, "room week")
	if len(week.Slots) != 2 {
		t.Fatalf("room week: %+v", week)
	}

	// T1 is absent: their P1 lesson needs cover. T2 is busy then (B P1); T3 is free and teaches maths.
	expect(t, a.do("PUT", "/staff-attendance", tok, map[string]any{"branch_id": branch, "date": today, "records": []map[string]any{
		{"employee_id": t1, "status": "absent"}}}, nil), 200, "t1 absent")
	var day ttDayDTO
	expect(t, a.do("GET", "/timetable/substitutions?branch_id="+b+"&date="+today, tok, nil, &day), 200, "cover board")
	if len(day.Absent) != 1 || day.Absent[0].Lessons != 1 || len(day.Lessons) != 1 || !day.Lessons[0].TeacherAbsent || day.Lessons[0].Substitution != nil {
		t.Fatalf("cover board: %+v", day)
	}
	var cands []struct {
		EmployeeID     uuid.UUID `json:"employee_id"`
		Free           bool
		TeachesSubject bool `json:"teaches_subject"`
	}
	expect(t, a.do("GET", "/timetable/substitutions/candidates?slot_id="+aP1.String()+"&date="+today, tok, nil, &cands), 200, "candidates")
	if len(cands) != 2 || cands[0].EmployeeID != t3 || !cands[0].Free || !cands[0].TeachesSubject || cands[1].Free {
		t.Fatalf("candidates: %+v", cands)
	}
	sub := func(emp uuid.UUID) map[string]any {
		return map[string]any{"slot_id": aP1, "date": today, "substitute_employee_id": emp, "reason": "Sick"}
	}
	expect(t, a.do("POST", "/timetable/substitutions", tok, sub(t2), nil), 409, "substitute busy")
	expect(t, a.do("POST", "/timetable/substitutions", tok, sub(t1), nil), 422, "same teacher")
	expect(t, a.do("POST", "/timetable/substitutions", tok, map[string]any{"slot_id": aP1, "date": addDays(t, today, 1),
		"substitute_employee_id": t3}, nil), 422, "not held that day")
	expect(t, a.do("POST", "/timetable/substitutions", tok, sub(t3), &day), 200, "substitute")
	if day.Absent[0].Covered != 1 || day.Lessons[0].Substitution == nil || day.Lessons[0].Substitution.SubstituteEmployeeName != "Chand" {
		t.Fatalf("covered: %+v", day)
	}
	expect(t, a.do("GET", "/timetable/teachers/"+t3.String(), tok, nil, &week), 200, "t3 week")
	if len(week.Slots) != 1 || len(week.Substitutions) != 1 {
		t.Fatalf("t3 week: %+v", week)
	}
	expect(t, a.do("DELETE", "/timetable/substitutions/"+day.Lessons[0].Substitution.ID.String(), tok, nil, &day), 200, "remove cover")
	if day.Lessons[0].Substitution != nil {
		t.Fatalf("uncovered: %+v", day)
	}

	// Per-period attendance: a lesson's register; its teacher may take it without teaching the section otherwise.
	var st studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zara", "dob": "2018-01-01", "gender": "female",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": secA.ID},
	}, &st), 201, "student")
	expect(t, a.do("PUT", "/settings/attendance.mode", tok, map[string]any{"value": "period"}, nil), 200, "period mode")
	attPath := "/attendance/sections/" + secA.ID.String()
	var reg struct {
		Mode    string
		Lessons []struct {
			PeriodID    uuid.UUID `json:"period_id"`
			TeacherName string    `json:"teacher_name"`
			Marked      bool
		}
		Period *struct {
			PeriodID uuid.UUID `json:"period_id"`
		}
		Session  *struct{ ID uuid.UUID }
		Editable bool
	}
	expect(t, a.do("GET", attPath+"?date="+today, teacherTok, nil, &reg), 200, "day with lessons")
	if reg.Mode != "period" || len(reg.Lessons) != 2 || reg.Lessons[0].TeacherName != "Ayesha" || reg.Period != nil || reg.Editable {
		t.Fatalf("lessons: %+v", reg)
	}
	expect(t, a.do("GET", attPath+"?date="+today+"&period_id="+brk.String(), tok, nil, nil), 422, "break isn't a lesson")
	expect(t, a.do("GET", attPath+"?date="+today+"&period_id="+p1.String(), teacherTok, nil, &reg), 200, "P1 register")
	if reg.Period == nil || reg.Period.PeriodID != p1 || !reg.Editable || reg.Session != nil {
		t.Fatalf("P1 register: %+v", reg)
	}
	expect(t, a.do("PUT", attPath, teacherTok, map[string]any{"date": today, "period_id": p2}, nil), 403, "not their lesson")
	expect(t, a.do("PUT", attPath, teacherTok, map[string]any{"date": today, "period_id": p1, "records": []map[string]any{
		{"student_id": st.ID, "status": "late"}}}, &reg), 200, "mark P1")
	if reg.Session == nil || !reg.Lessons[0].Marked || reg.Lessons[1].Marked {
		t.Fatalf("P1 marked: %+v", reg)
	}
	var overview struct {
		SectionsMarked int `json:"sections_marked"`
		Totals         struct{ Late int }
	}
	expect(t, a.do("GET", "/attendance/daily?branch_id="+b+"&date="+today, tok, nil, &overview), 200, "overview")
	if overview.SectionsMarked != 1 || overview.Totals.Late != 1 {
		t.Fatalf("overview counts the first period: %+v", overview)
	}

	// Schedule edits can't strand lessons.
	sPath := "/timetable/bell-schedules/" + sched.ID.String()
	keep := func(ps ...period) []map[string]any {
		out := []map[string]any{}
		for _, p := range ps {
			out = append(out, map[string]any{"id": p.ID, "name": p.Name, "start_time": p.StartTime, "end_time": p.EndTime, "is_break": p.IsBreak})
		}
		return out
	}
	all := []int{0, 1, 2, 3, 4, 5, 6}
	expect(t, a.do("PUT", sPath, tok, map[string]any{"name": "Regular", "weekdays": all, "periods": keep(sched.Periods[1], sched.Periods[2])}, nil), 409, "period in use")
	others := []int{}
	for _, d := range all {
		if d != wd {
			others = append(others, d)
		}
	}
	expect(t, a.do("PUT", sPath, tok, map[string]any{"name": "Regular", "weekdays": others, "periods": keep(sched.Periods...)}, nil), 409, "weekday in use")
	expect(t, a.do("PUT", sPath, tok, map[string]any{"name": "Main", "weekdays": all,
		"periods": append(keep(sched.Periods...), map[string]any{"name": "P3", "start_time": "09:40", "end_time": "10:20"})}, &sched), 200, "edit schedule")
	if len(sched.Periods) != 4 || sched.Periods[0].ID != p1 {
		t.Fatalf("edited schedule: %+v", sched)
	}
	expect(t, a.do("DELETE", sPath, tok, nil, nil), 409, "schedule in use")

	// Teachers can look, not edit.
	expect(t, a.do("GET", aPath, teacherTok, nil, nil), 200, "teacher views")
	expect(t, a.do("PUT", aPath+"/draft", teacherTok, map[string]any{"slots": []any{}}, nil), 403, "teacher can't edit")
	expect(t, a.do("POST", "/timetable/substitutions", teacherTok, sub(t3), nil), 403, "teacher can't arrange cover")

	// Version 2 of A from tomorrow; today still follows version 1.
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, maths.ID, t3, nil)}}, nil), 200, "A v2 draft")
	expect(t, a.do("POST", aPath+"/publish", tok, map[string]any{"effective_from": addDays(t, today, -1)}, nil), 422, "before current")
	tomorrow := addDays(t, today, 1)
	expect(t, a.do("POST", aPath+"/publish", tok, map[string]any{"effective_from": tomorrow}, &tt), 200, "publish v2")
	if tt.Published.Version != 2 || len(tt.History) != 2 || tt.History[1].Status != "archived" {
		t.Fatalf("v2: %+v", tt)
	}
	expect(t, a.do("GET", "/timetable/teachers/"+t1.String()+"?date="+today, tok, nil, &week), 200, "t1 today")
	if len(week.Slots) != 1 {
		t.Fatalf("t1 today should still have v1: %+v", week)
	}
	expect(t, a.do("GET", "/timetable/teachers/"+t1.String()+"?date="+tomorrow, tok, nil, &week), 200, "t1 tomorrow")
	if len(week.Slots) != 0 {
		t.Fatalf("t1 tomorrow follows v2: %+v", week)
	}
	expect(t, a.do("DELETE", aPath+"/draft", tok, nil, &tt), 200, "discard (none)")

	// A family sees their child's section timetable for the week, with today's cover.
	expect(t, a.do("POST", "/timetable/substitutions", tok, sub(t3), nil), 200, "cover again")
	var bilal studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Bilal", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": secA.ID},
		"guardians": []map[string]any{{"relationship": "mother", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Hina", "phone": "+923001110001", "email": "hina@tt.test"}}},
	}, &bilal), 201, "bilal")
	expect(t, a.do("POST", "/guardians/"+bilal.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "hina@tt.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	var mine struct {
		Section *struct {
			ID        uuid.UUID
			ClassName string `json:"class_name"`
		}
		Slots []struct {
			SectionID   uuid.UUID `json:"section_id"`
			SubjectName string    `json:"subject_name"`
		}
		Substitutions []struct {
			SubstituteEmployeeName string `json:"substitute_employee_name"`
		}
	}
	my := "/my/timetable?student_id=" + bilal.ID.String()
	expect(t, a.do("GET", my+"&date="+today, sess.AccessToken, nil, &mine), 200, "my timetable")
	if mine.Section == nil || mine.Section.ID != secA.ID || len(mine.Slots) == 0 || len(mine.Substitutions) != 1 ||
		mine.Substitutions[0].SubstituteEmployeeName != "Chand" {
		t.Fatalf("my timetable: %+v", mine)
	}
	for _, sl := range mine.Slots {
		if sl.SectionID != secA.ID {
			t.Fatalf("other section's slot: %+v", sl)
		}
	}
	expect(t, a.do("GET", my+"&date="+tomorrow, sess.AccessToken, nil, &mine), 200, "my timetable v2")
	if len(mine.Slots) != 1 || mine.Slots[0].SubjectName != "Maths" {
		t.Fatalf("my timetable v2: %+v", mine)
	}
	expect(t, a.do("GET", "/my/timetable?student_id="+st.ID.String(), sess.AccessToken, nil, nil), 404, "not my child")
	expect(t, a.do("GET", "/my/timetable", sess.AccessToken, nil, nil), 400, "student required")
}
