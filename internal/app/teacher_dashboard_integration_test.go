//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type teacherDashDTO struct {
	AsOf     string `json:"as_of"`
	Employee *struct {
		ID       uuid.UUID
		FullName string `json:"full_name"`
	}
	SchoolOpen bool `json:"school_open"`
	Lessons    []struct {
		PeriodName  string  `json:"period_name"`
		SectionName string  `json:"section_name"`
		SubjectName string  `json:"subject_name"`
		Covering    bool    `json:"covering"`
		CoveredBy   *string `json:"covered_by"`
	}
	Registers []struct {
		SectionID uuid.UUID `json:"section_id"`
		Students  int32
		Taken     bool
		Absent    int32
	}
	MarkSheets []struct {
		SectionName string `json:"section_name"`
		SubjectName string `json:"subject_name"`
		Students    int32
		Entered     int32
	} `json:"mark_sheets"`
	Homework []struct {
		Title   string
		Waiting int32
	}
	ToCheck int32 `json:"homework_to_check"`
	Pending int32 `json:"pending"`
}

func TestTeacherDashboard(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("td-school", "owner@td.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	b, y := branch.String(), year.String()
	expect(t, a.do("PUT", "/branches/"+b+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")
	var daily struct{ Date string }
	expect(t, a.do("GET", "/attendance/daily?branch_id="+b, tok, nil, &daily), 200, "today")
	today := daily.Date

	var sched struct{ Periods []struct{ ID uuid.UUID } }
	expect(t, a.do("POST", "/timetable/bell-schedules", tok, map[string]any{
		"branch_id": branch, "academic_year_id": year, "name": "Regular", "weekdays": []int{0, 1, 2, 3, 4, 5, 6},
		"periods": []map[string]any{
			{"name": "P1", "start_time": "08:00", "end_time": "08:40"},
			{"name": "P2", "start_time": "08:40", "end_time": "09:20"},
		}}, &sched), 201, "schedule")
	p1, p2 := sched.Periods[0].ID, sched.Periods[1].ID

	var cls, secA, secB, maths, eng struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID}, {"subject_id": eng.ID}}}, nil), 200, "curriculum")

	// Ayesha (signed in, class teacher of A, maths in A and B), Bilal (English) and Chand (cover).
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
	teacherTok, mem := a.inviteAndAccept(tok, "ayesha@td.test", roles["class_teacher"].ID)
	emp := func(name string, user *uuid.UUID) uuid.UUID {
		body := map[string]any{"branch_id": branch, "first_name": name, "designation_id": teacherDesig, "joining_date": "2024-08-01"}
		if user != nil {
			body["user_id"] = *user
		}
		var e employeeDTO
		expect(t, a.do("POST", "/employees", tok, body, &e), 201, name)
		return e.ID
	}
	t1, t2, t3 := emp("Ayesha", &mem.UserID), emp("Bilal", nil), emp("Chand", nil)
	for _, as := range []struct{ sec, sub, e uuid.UUID }{{secA.ID, maths.ID, t1}, {secB.ID, maths.ID, t1}, {secA.ID, eng.ID, t2}, {secB.ID, eng.ID, t3}} {
		expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": as.sec, "subject_id": as.sub, "employee_id": as.e}, nil), 201, "assign")
	}
	expect(t, a.do("PUT", "/sections/"+secA.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": t1}, nil), 200, "class teacher")

	student := func(name string, section uuid.UUID, guardianEmail string) studentDTO {
		body := map[string]any{"branch_id": branch, "first_name": name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": section}}
		if guardianEmail != "" {
			body["guardians"] = []map[string]any{{"relationship": "father", "is_primary_contact": true,
				"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": guardianEmail}}}
		}
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, body, &s), 201, name)
		return s
	}
	ali := student("Ali", secA.ID, "raza@td.test")
	sara := student("Sara", secA.ID, "")
	student("Omar", secB.ID, "")

	// Before anything is set up the dashboard is just the register to take.
	var d teacherDashDTO
	expect(t, a.do("GET", "/dashboard/teacher", teacherTok, nil, &d), 200, "empty day")
	if d.Employee == nil || d.Employee.ID != t1 || !d.SchoolOpen || d.AsOf != today || len(d.Lessons) != 0 ||
		len(d.Registers) != 1 || d.Registers[0].Taken || d.Registers[0].Students != 2 || d.Pending != 1 {
		t.Fatalf("empty day: %+v", d)
	}

	// Timetable: A has maths (Ayesha) then English (Bilal); B has English (Bilal) at P1.
	slot := func(p, sub, e uuid.UUID) map[string]any {
		return map[string]any{"weekday": weekdayOf(t, today), "period_id": p, "subject_id": sub, "employee_id": e}
	}
	var tt struct {
		Published *struct {
			Slots []struct {
				ID       uuid.UUID
				PeriodID uuid.UUID `json:"period_id"`
			}
		}
	}
	aPath, bPath := "/timetable/sections/"+secA.ID.String(), "/timetable/sections/"+secB.ID.String()
	expect(t, a.do("PUT", aPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, maths.ID, t1), slot(p2, eng.ID, t2)}}, nil), 200, "A draft")
	expect(t, a.do("POST", aPath+"/publish", tok, map[string]any{}, &tt), 200, "publish A")
	var aP1, aP2 uuid.UUID
	for _, s := range tt.Published.Slots {
		if s.PeriodID == p1 {
			aP1 = s.ID
		} else {
			aP2 = s.ID
		}
	}
	expect(t, a.do("PUT", bPath+"/draft", tok, map[string]any{"slots": []any{slot(p1, eng.ID, t2)}}, nil), 200, "B draft")
	expect(t, a.do("POST", bPath+"/publish", tok, map[string]any{}, nil), 200, "publish B")
	// Chand covers Ayesha's maths; Ayesha covers Bilal's English.
	expect(t, a.do("POST", "/timetable/substitutions", tok, map[string]any{"slot_id": aP1, "date": today, "substitute_employee_id": t3, "reason": "Training"}, nil), 200, "cover maths")
	expect(t, a.do("POST", "/timetable/substitutions", tok, map[string]any{"slot_id": aP2, "date": today, "substitute_employee_id": t1, "reason": "Sick"}, nil), 200, "cover English")

	// Homework handed in by a parent.
	gpath := "/guardians/" + ali.Guardians[0].GuardianID.String()
	expect(t, a.do("POST", gpath+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@td.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	parentTok := sess.AccessToken
	var hw struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/homework", teacherTok, map[string]any{"section_id": secA.ID, "subject_id": maths.ID,
		"title": "Fractions", "due_at": today + "T23:00:00Z"}, &hw), 201, "homework")
	expect(t, a.do("POST", "/homework/"+hw.ID.String()+"/publish", teacherTok, nil, nil), 200, "publish homework")
	expect(t, a.do("POST", "/my/homework/"+hw.ID.String()+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "1/2"}, nil), 200, "hand in")

	// An exam sat today: maths sheets for A and B are Ayesha's to fill; English is Bilal's.
	var look struct {
		AssessmentTypes []struct {
			ID   uuid.UUID
			Code string
		} `json:"assessment_types"`
	}
	expect(t, a.do("GET", "/exams/lookups?branch_id="+b+"&academic_year_id="+y, tok, nil, &look), 200, "exam lookups")
	var midterm uuid.UUID
	for _, at := range look.AssessmentTypes {
		if at.Code == "midterm" {
			midterm = at.ID
		}
	}
	var ex struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/exams", tok, map[string]any{"branch_id": branch, "academic_year_id": year, "name": "Mid-term",
		"assessment_type_id": midterm, "start_date": today, "end_date": today, "class_ids": []uuid.UUID{cls.ID}}, &ex), 201, "exam")
	eid := ex.ID.String()
	paper := func(sub uuid.UUID, from, to string) map[string]any {
		return map[string]any{"class_id": cls.ID, "subject_id": sub, "date": today, "start_time": from, "end_time": to, "max_marks": 50, "pass_marks": 20}
	}
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": []any{paper(maths.ID, "10:00", "11:00"), paper(eng.ID, "11:00", "12:00")}}, nil), 200, "papers")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "scheduled"}, nil), 200, "scheduled")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "ongoing"}, nil), 200, "ongoing")

	expect(t, a.do("GET", "/dashboard/teacher", teacherTok, nil, &d), 200, "busy day")
	if len(d.Lessons) != 2 || d.Lessons[0].PeriodName != "P1" || d.Lessons[0].CoveredBy == nil || *d.Lessons[0].CoveredBy != "Chand" ||
		d.Lessons[0].Covering || !d.Lessons[1].Covering || d.Lessons[1].SubjectName != "English" || d.Lessons[1].CoveredBy != nil {
		t.Fatalf("lessons: %+v", d.Lessons)
	}
	if len(d.MarkSheets) != 2 || d.MarkSheets[0].SubjectName != "Maths" || d.MarkSheets[0].SectionName != "A" ||
		d.MarkSheets[0].Students != 2 || d.MarkSheets[1].Students != 1 || d.MarkSheets[0].Entered != 0 {
		t.Fatalf("mark sheets: %+v", d.MarkSheets)
	}
	if len(d.Homework) != 1 || d.Homework[0].Waiting != 1 || d.ToCheck != 1 {
		t.Fatalf("homework: %+v", d.Homework)
	}
	if d.Pending != 4 { // register + 2 mark sheets + 1 homework
		t.Fatalf("pending: %d", d.Pending)
	}

	// Taking the register clears it from the to-do list.
	expect(t, a.do("PUT", "/attendance/sections/"+secA.ID.String(), teacherTok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara.ID, "status": "absent"}}}, nil), 200, "register")
	expect(t, a.do("GET", "/dashboard/teacher", teacherTok, nil, &d), 200, "after register")
	if !d.Registers[0].Taken || d.Registers[0].Absent != 1 || d.Pending != 3 {
		t.Fatalf("after register: %+v", d.Registers)
	}

	// A closed day lists no lessons and doesn't chase the register.
	expect(t, a.do("PUT", "/branches/"+b+"/weekly-offs", tok, map[string]any{"weekdays": []int{weekdayOf(t, today)}}, nil), 200, "today off")
	expect(t, a.do("GET", "/dashboard/teacher", teacherTok, nil, &d), 200, "day off")
	if d.SchoolOpen || len(d.Lessons) != 0 || d.Pending != 3 {
		t.Fatalf("day off: %+v", d)
	}

	// The owner has no staff record; parents can't see it.
	expect(t, a.do("GET", "/dashboard/teacher", tok, nil, &d), 200, "owner")
	if d.Employee != nil || len(d.Registers) != 0 || d.Pending != 0 {
		t.Fatalf("owner: %+v", d)
	}
	expect(t, a.do("GET", "/dashboard/teacher", parentTok, nil, nil), 403, "parent")
}

// weekdayOf is a YYYY-MM-DD date's weekday (0 = Sunday).
func weekdayOf(t *testing.T, date string) int {
	t.Helper()
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		t.Fatal(err)
	}
	return int(d.Weekday())
}
