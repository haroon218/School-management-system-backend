//go:build integration

package app

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

type attCounts struct {
	Present, Absent, Late, Leave, Excused, Total int32
	HalfDay                                      int32 `json:"half_day"`
}

type sectionDayDTO struct {
	Date         string
	ClosedReason *string `json:"closed_reason"`
	Session      *struct {
		ID          uuid.UUID
		TakenByName string `json:"taken_by_name"`
	}
	EditBlock   *string `json:"edit_block"`
	Editable    bool
	CanOverride bool `json:"can_override"`
	Counts      attCounts
	Percentage  *float64
	Students    []struct {
		StudentID uuid.UUID `json:"student_id"`
		FullName  string    `json:"full_name"`
		Status    *string
		Remarks   *string
	}
}

func (d sectionDayDTO) status(id uuid.UUID) string {
	for _, s := range d.Students {
		if s.StudentID == id && s.Status != nil {
			return *s.Status
		}
	}
	return ""
}

func TestAttendance(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("att-school", "owner@att.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch, start := years[0].ID, years[0].BranchID, years[0].StartDate
	b := branch.String()
	// Every day open, so "today" can be marked whatever weekday the test runs on.
	expect(t, a.do("PUT", "/branches/"+b+"/weekly-offs", tok, map[string]any{"weekdays": []int{}}, nil), 200, "no weekly offs")

	var cls, secA, secB struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "section A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "section B")
	student := func(name string, section uuid.UUID) uuid.UUID {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": section},
		}, &s), 201, name)
		return s.ID
	}
	ali, sara, omar := student("Ali", secA.ID), student("Sara", secA.ID), student("Omar", secB.ID)

	// Daily overview: two sections, nothing taken. Its default date is the school's today.
	var daily struct {
		Date           string
		ClosedReason   *string `json:"closed_reason"`
		SectionsTotal  int     `json:"sections_total"`
		SectionsMarked int     `json:"sections_marked"`
		Totals         attCounts
		Sections       []struct {
			SectionID uuid.UUID `json:"section_id"`
			Students  int32
			Marked    bool
		}
	}
	expect(t, a.do("GET", "/attendance/daily?branch_id="+b, tok, nil, &daily), 200, "daily")
	if daily.SectionsTotal != 2 || daily.SectionsMarked != 0 || daily.ClosedReason != nil || daily.Sections[0].Students != 2 {
		t.Fatalf("daily before: %+v", daily)
	}
	today := daily.Date
	expect(t, a.do("GET", "/attendance/daily", tok, nil, nil), 400, "daily needs branch")

	secAPath := "/attendance/sections/" + secA.ID.String()
	var day sectionDayDTO
	expect(t, a.do("GET", secAPath+"?date="+today, tok, nil, &day), 200, "register")
	if len(day.Students) != 2 || day.Session != nil || !day.Editable || day.EditBlock != nil || day.Counts.Total != 0 {
		t.Fatalf("empty register: %+v", day)
	}

	// Everyone present by default; Sara absent with a remark.
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "absent", "remarks": "sick"}}}, &day), 200, "mark")
	if day.Session == nil || day.Counts.Present != 1 || day.Counts.Absent != 1 || day.status(ali) != "present" ||
		day.Percentage == nil || *day.Percentage != 50 {
		t.Fatalf("marked: %+v", day)
	}
	// Re-saving changes only what's listed (and resets the rest to the default).
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "late"}}}, &day), 200, "remark")
	if day.status(sara) != "late" || day.Counts.Late != 1 || *day.Percentage != 100 {
		t.Fatalf("re-marked: %+v", day)
	}
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": omar, "status": "absent"}}}, nil), 422, "student from another section")
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "late"}, {"student_id": sara, "status": "absent"}}}, nil), 422, "duplicate")
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "sleeping"}}}, nil), 422, "bad status")
	tomorrow := addDays(t, today, 1)
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": tomorrow}, nil), 422, "future")
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": addDays(t, start, -1)}, nil), 422, "before the year")
	expect(t, a.do("GET", secAPath+"?date="+tomorrow, tok, nil, &day), 200, "future view")
	if day.Editable || day.EditBlock == nil || *day.EditBlock != "future" {
		t.Fatalf("future view: %+v", day)
	}

	// A teacher marks the section they're class teacher of, not others.
	roles := a.roles(tok)
	teacherTok, mem := a.inviteAndAccept(tok, "t@att.test", roles["teacher"].ID)
	var desigs []struct {
		ID   uuid.UUID
		Code string
	}
	expect(t, a.do("GET", "/designations", tok, nil, &desigs), 200, "designations")
	var teacher employeeDTO
	for _, d := range desigs {
		if d.Code == "TEACHER" {
			expect(t, a.do("POST", "/employees", tok, map[string]any{
				"branch_id": branch, "first_name": "Ayesha", "designation_id": d.ID, "joining_date": "2024-08-01", "user_id": mem.UserID,
			}, &teacher), 201, "teacher")
		}
	}
	expect(t, a.do("PUT", "/sections/"+secA.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": teacher.ID}, nil), 200, "class teacher")
	expect(t, a.do("PUT", secAPath, teacherTok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "late"}}}, &day), 200, "teacher marks own section")
	secBPath := "/attendance/sections/" + secB.ID.String()
	expect(t, a.do("PUT", secBPath, teacherTok, map[string]any{"date": today}, nil), 403, "teacher, other section")
	expect(t, a.do("GET", secBPath, teacherTok, nil, &day), 200, "teacher views other section")
	if day.Editable || day.CanOverride {
		t.Fatalf("teacher on B: %+v", day)
	}

	// A holiday closes the day: teachers are refused, override holders may still save.
	var hol struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/calendar/events", tok, map[string]any{
		"branch_id": branch, "type": "holiday", "title": "Storm day", "start_date": today, "end_date": today}, &hol), 201, "holiday")
	expect(t, a.do("PUT", secAPath, teacherTok, map[string]any{"date": today}, nil), 409, "closed day, teacher")
	expect(t, a.do("GET", secAPath, tok, nil, &day), 200, "closed view")
	if day.ClosedReason == nil || *day.ClosedReason != "Storm day" || day.EditBlock == nil || *day.EditBlock != "closed_day" || !day.Editable {
		t.Fatalf("closed day: %+v", day)
	}
	expect(t, a.do("PUT", secAPath, tok, map[string]any{"date": today, "records": []map[string]any{
		{"student_id": sara, "status": "late"}}}, nil), 200, "override")
	expect(t, a.do("DELETE", "/calendar/events/"+hol.ID.String(), tok, nil, nil), 204, "remove holiday")

	// The edit window: with 0 days only today is open (checked when the year started before today).
	expect(t, a.do("PUT", "/settings/attendance.edit_window_days", tok, map[string]any{"value": 0}, nil), 200, "window 0")
	if yesterday := addDays(t, today, -1); yesterday >= start {
		expect(t, a.do("PUT", secAPath, teacherTok, map[string]any{"date": yesterday}, nil), 409, "past window")
		// Override gets past the window; the students were only enrolled today, so the register is empty.
		rec := a.do("PUT", secAPath, tok, map[string]any{"date": yesterday}, nil)
		expect(t, rec, 422, "override past window")
		if !strings.Contains(rec.Body.String(), "section_empty") {
			t.Fatalf("override past window: %s", rec.Body)
		}
	}

	// Monthly register.
	var reg struct {
		Month string
		Days  []struct {
			Date   string
			Marked bool
		}
		MarkedDays int `json:"marked_days"`
		Totals     attCounts
		Students   []struct {
			StudentID uuid.UUID `json:"student_id"`
			Statuses  []string
			Counts    attCounts
		}
	}
	expect(t, a.do("GET", secAPath+"/register?month="+today[:7], tok, nil, &reg), 200, "register month")
	col := -1
	for i, d := range reg.Days {
		if d.Date == today {
			col = i
			if !d.Marked {
				t.Fatal("today not marked in register")
			}
		}
	}
	if col < 0 || len(reg.Students) != 2 || reg.MarkedDays < 1 {
		t.Fatalf("register: %+v", reg)
	}
	for _, s := range reg.Students {
		if s.StudentID == sara && s.Statuses[col] != "late" {
			t.Fatalf("sara in register: %+v", s)
		}
	}
	expect(t, a.do("GET", secAPath+"/register?month=1999-01", tok, nil, nil), 422, "month outside year")
	expect(t, a.do("GET", secAPath+"/register?month=13", tok, nil, nil), 400, "bad month")

	// Student summary.
	var sum struct {
		AcademicYear *struct{ ID uuid.UUID } `json:"academic_year"`
		Counts       attCounts
		Percentage   *float64
		Months       []struct{ Month string }
		Recent       []struct{ Date, Status string }
	}
	expect(t, a.do("GET", "/attendance/students/"+sara.String(), tok, nil, &sum), 200, "student summary")
	if sum.AcademicYear == nil || sum.AcademicYear.ID != year || sum.Counts.Late < 1 || sum.Percentage == nil ||
		len(sum.Months) == 0 || len(sum.Recent) == 0 || sum.Recent[0].Status != "late" {
		t.Fatalf("summary: %+v", sum)
	}
	expect(t, a.do("GET", "/attendance/students/"+uuid.NewString(), tok, nil, nil), 404, "unknown student")

	// Daily overview after marking.
	expect(t, a.do("GET", "/attendance/daily?branch_id="+b+"&date="+today, tok, nil, &daily), 200, "daily after")
	if daily.SectionsMarked != 1 || daily.Totals.Total != 2 {
		t.Fatalf("daily after: %+v", daily)
	}

	// Staff attendance.
	var staff struct {
		Editable  bool
		Marked    bool
		Counts    attCounts
		Employees []struct {
			EmployeeID uuid.UUID `json:"employee_id"`
			Status     *string
		}
	}
	expect(t, a.do("GET", "/staff-attendance?branch_id="+b, tok, nil, &staff), 200, "staff day")
	if len(staff.Employees) != 1 || staff.Marked || !staff.Editable {
		t.Fatalf("staff before: %+v", staff)
	}
	expect(t, a.do("PUT", "/staff-attendance", tok, map[string]any{"branch_id": branch, "date": today, "records": []map[string]any{
		{"employee_id": teacher.ID, "status": "leave"}}}, &staff), 200, "mark staff")
	if !staff.Marked || staff.Counts.Leave != 1 || *staff.Employees[0].Status != "leave" {
		t.Fatalf("staff after: %+v", staff)
	}
	expect(t, a.do("PUT", "/staff-attendance", tok, map[string]any{"branch_id": branch, "date": today, "records": []map[string]any{
		{"employee_id": teacher.ID, "status": "excused"}}}, nil), 422, "excused is student-only")
	expect(t, a.do("PUT", "/staff-attendance", tok, map[string]any{"branch_id": branch, "date": today, "records": []map[string]any{
		{"employee_id": uuid.New(), "status": "absent"}}}, nil), 422, "unknown employee")
	expect(t, a.do("GET", "/staff-attendance?branch_id="+b, teacherTok, nil, nil), 403, "teacher can't see staff")

	// The admin dashboard reports today's attendance.
	var dash struct {
		Attendance struct {
			PresentPct     *float64 `json:"present_pct"`
			Marked         int32
			SectionsMarked int32 `json:"sections_marked"`
		}
	}
	expect(t, a.do("GET", "/dashboard/admin", tok, nil, &dash), 200, "dashboard")
	if dash.Attendance.Marked != 2 || dash.Attendance.SectionsMarked != 1 || dash.Attendance.PresentPct == nil || *dash.Attendance.PresentPct != 100 {
		t.Fatalf("dashboard attendance: %+v", dash.Attendance)
	}

	// Accountants don't take attendance.
	accTok, _ := a.inviteAndAccept(tok, "acc@att.test", roles["accountant"].ID)
	expect(t, a.do("GET", secAPath, accTok, nil, nil), 403, "accountant")
}
