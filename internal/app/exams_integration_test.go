//go:build integration

package app

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

type exPaperDTO struct {
	ID           uuid.UUID
	ClassID      uuid.UUID `json:"class_id"`
	SubjectID    uuid.UUID `json:"subject_id"`
	SubjectName  string    `json:"subject_name"`
	Date         *string
	MaxMarks     json.Number `json:"max_marks"`
	PassMarks    json.Number `json:"pass_marks"`
	HasMarks     bool        `json:"has_marks"`
	Invigilators []struct {
		EmployeeID uuid.UUID `json:"employee_id"`
	}
}

type exDetailDTO struct {
	ID          uuid.UUID
	Status      string
	Classes     int
	Papers      int
	PaperList   []exPaperDTO `json:"paper_list"`
	Transitions []string
	Sheets      []struct {
		PaperID   uuid.UUID `json:"paper_id"`
		SectionID uuid.UUID `json:"section_id"`
		Status    string
		Students  int
		Entered   int
	}
}

type exSheetDTO struct {
	Status         string
	Editable       bool
	EditBlock      string `json:"edit_block"`
	CanSubmit      bool   `json:"can_submit"`
	ReturnedReason string `json:"returned_reason"`
	Students       []struct {
		EnrollmentID uuid.UUID    `json:"enrollment_id"`
		FullName     string       `json:"full_name"`
		Marks        *json.Number `json:"marks_obtained"`
		Percentage   *json.Number
		Grade        string
		Passed       *bool
		IsAbsent     bool `json:"is_absent"`
		Version      int
	}
	Summary struct {
		Students, Entered, Absent, Passed, Failed int
		Average                                   *json.Number
	}
}

func TestExams(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("ex-school", "owner@ex.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	b, y := branch.String(), year.String()
	start, _ := time.Parse(time.DateOnly, years[0].StartDate)
	day := func(n int) string { return start.AddDate(0, 0, n).Format(time.DateOnly) }

	// Structure: Grade 1 (A, B) learns Maths (75 + 25 practical later), English, Art (graded) and optional French.
	var cls, secA, secB, maths, eng, art, french, room1, room2 struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Art", "code": "ART", "assessment_mode": "grade"}, &art), 201, "art")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "French", "code": "FR"}, &french), 201, "french")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID, "max_marks": 100, "pass_marks": 40}, {"subject_id": eng.ID},
			{"subject_id": art.ID}, {"subject_id": french.ID, "is_optional": true}}}, nil), 200, "curriculum")
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Hall", "code": "H1"}, &room1), 201, "room1")
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "Room 2", "code": "R2"}, &room2), 201, "room2")
	student := func(name string, section uuid.UUID) {
		expect(t, a.do("POST", "/students", tok, map[string]any{
			"branch_id": branch, "first_name": name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": section},
		}, nil), 201, name)
	}
	student("Ali", secA.ID)
	student("Sara", secA.ID)
	student("Omar", secB.ID)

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
	teacherTok, mem := a.inviteAndAccept(tok, "t1@ex.test", roles["teacher"].ID)
	emp := func(name string, user *uuid.UUID) uuid.UUID {
		var e employeeDTO
		body := map[string]any{"branch_id": branch, "first_name": name, "designation_id": teacherDesig, "joining_date": "2024-08-01"}
		if user != nil {
			body["user_id"] = user
		}
		expect(t, a.do("POST", "/employees", tok, body, &e), 201, name)
		return e.ID
	}
	t1, t2 := emp("Ayesha", &mem.UserID), emp("Bilal", nil)
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": secA.ID, "subject_id": maths.ID, "employee_id": t1}, nil), 201, "t1 maths A")

	// Setup is seeded on first use: a default scale and the standard assessment types.
	var look struct {
		Classes []struct {
			ID       uuid.UUID
			Sections []struct{ ID uuid.UUID }
			Subjects []struct {
				SubjectID uuid.UUID   `json:"subject_id"`
				MaxMarks  json.Number `json:"max_marks"`
				PassMarks json.Number `json:"pass_marks"`
			}
		}
		Staff         []struct{ ID uuid.UUID }
		GradingScales []struct {
			ID        uuid.UUID
			IsDefault bool `json:"is_default"`
			Bands     []struct{ Grade string }
		} `json:"grading_scales"`
		AssessmentTypes []struct {
			ID   uuid.UUID
			Code string
		} `json:"assessment_types"`
	}
	expect(t, a.do("GET", "/exams/lookups?branch_id="+b+"&academic_year_id="+y, teacherTok, nil, &look), 200, "lookups")
	if len(look.Classes) != 1 || len(look.Classes[0].Subjects) != 4 || len(look.Staff) != 2 || len(look.GradingScales) != 1 ||
		!look.GradingScales[0].IsDefault || len(look.GradingScales[0].Bands) != 7 || len(look.AssessmentTypes) != 8 {
		t.Fatalf("lookups: %+v", look)
	}
	if look.Classes[0].Subjects[0].MaxMarks != "100" || look.Classes[0].Subjects[0].PassMarks != "40" || look.Classes[0].Subjects[1].PassMarks != "33" {
		t.Fatalf("subject marks: %+v", look.Classes[0].Subjects)
	}
	var midterm uuid.UUID
	for _, at := range look.AssessmentTypes {
		if at.Code == "midterm" {
			midterm = at.ID
		}
	}

	// Grading scales: validated, unique, the default can't be deleted.
	expect(t, a.do("POST", "/exams/grading-scales", tok, map[string]any{"name": "Gappy", "type": "grade",
		"bands": []map[string]any{{"min_percent": 0, "max_percent": 49.99, "grade": "F", "is_fail": true}, {"min_percent": 60, "max_percent": 100, "grade": "P"}}}, nil), 422, "gap")
	var pf struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/exams/grading-scales", tok, map[string]any{"name": "Pass/Fail", "type": "grade",
		"bands": []map[string]any{{"min_percent": 0, "max_percent": 39.99, "grade": "F", "is_fail": true}, {"min_percent": 40, "max_percent": 100, "grade": "P"}}}, &pf), 201, "pass/fail")
	expect(t, a.do("POST", "/exams/grading-scales", teacherTok, map[string]any{"name": "X", "type": "grade",
		"bands": []map[string]any{{"min_percent": 0, "max_percent": 100, "grade": "P"}}}, nil), 403, "teacher can't set up")
	expect(t, a.do("DELETE", "/exams/grading-scales/"+look.GradingScales[0].ID.String(), tok, nil, nil), 409, "default scale")
	expect(t, a.do("DELETE", "/exams/grading-scales/"+pf.ID.String(), tok, nil, nil), 204, "delete pass/fail")

	// An exam with papers for every subject; teachers can't create exams.
	examBody := map[string]any{"branch_id": branch, "academic_year_id": year, "name": "Mid-term 2026", "assessment_type_id": midterm,
		"start_date": day(10), "end_date": day(14), "class_ids": []uuid.UUID{cls.ID}, "with_papers": true}
	expect(t, a.do("POST", "/exams", teacherTok, examBody, nil), 403, "teacher create")
	var ex exDetailDTO
	expect(t, a.do("POST", "/exams", tok, examBody, &ex), 201, "create exam")
	if ex.Status != "draft" || ex.Classes != 1 || ex.Papers != 4 || len(ex.Sheets) != 8 {
		t.Fatalf("exam: %+v", ex)
	}
	expect(t, a.do("POST", "/exams", tok, examBody, nil), 409, "name taken")
	eid := ex.ID.String()
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "scheduled"}, nil), 409, "undated papers")

	// Date sheet: Maths split 75 theory + 25 practical; clashes are refused.
	paper := func(subject uuid.UUID, date, from, to string, max float64, extra map[string]any) map[string]any {
		p := map[string]any{"class_id": cls.ID, "subject_id": subject, "date": date, "start_time": from, "end_time": to,
			"room_id": room1.ID, "max_marks": max, "pass_marks": max * 0.4}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	comps := []map[string]any{{"code": "theory", "name": "Theory", "max": 75}, {"code": "practical", "name": "Practical", "max": 25}}
	inv := func(e uuid.UUID, r uuid.UUID) []map[string]any {
		return []map[string]any{{"employee_id": e, "room_id": r}}
	}
	sheet := func(mathsExtra map[string]any, engDate, engFrom string) []map[string]any {
		return []map[string]any{
			paper(maths.ID, day(10), "09:00", "11:00", 100, mathsExtra),
			paper(eng.ID, engDate, engFrom, "12:00", 100, map[string]any{"invigilators": inv(t2, room1.ID)}),
			paper(art.ID, day(12), "09:00", "10:00", 50, nil),
			paper(french.ID, day(13), "09:00", "10:00", 50, nil),
		}
	}
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(nil, day(10), "10:00")}, nil), 422, "class clash")
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{"components": comps[:1]}, day(11), "10:00")}, nil), 422, "components don't sum")
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{"date": day(20)}, day(11), "10:00")}, nil), 422, "outside the exam")
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{
		"components": comps, "invigilators": inv(t2, room2.ID)}, day(10), "11:00")}, nil), 200, "adjacent is fine")
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{
		"components": comps, "invigilators": inv(t2, room2.ID)}, day(10), "10:30")}, nil), 422, "invigilator in two rooms")
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{
		"components": comps, "invigilators": inv(t2, room2.ID)}, day(11), "10:00")}, &ex), 200, "date sheet")
	var mathsPaper, artPaper, frPaper uuid.UUID
	for _, p := range ex.PaperList {
		switch p.SubjectID {
		case maths.ID:
			mathsPaper = p.ID
			if len(p.Invigilators) != 1 || p.MaxMarks != "100" || p.PassMarks != "40" {
				t.Fatalf("maths paper: %+v", p)
			}
		case art.ID:
			artPaper = p.ID
		case french.ID:
			frPaper = p.ID
		}
	}

	// Another exam can't borrow Bilal at the same time.
	var ex2 exDetailDTO
	body2 := map[string]any{"branch_id": branch, "academic_year_id": year, "name": "Quiz 1", "assessment_type_id": midterm, "class_ids": []uuid.UUID{cls.ID}}
	expect(t, a.do("POST", "/exams", tok, body2, &ex2), 201, "exam 2")
	expect(t, a.do("PUT", "/exams/"+ex2.ID.String()+"/papers", tok, map[string]any{"papers": []map[string]any{
		paper(eng.ID, day(11), "11:00", "11:30", 20, map[string]any{"invigilators": inv(t2, room2.ID)})}}, nil), 422, "invigilating elsewhere")
	expect(t, a.do("DELETE", "/exams/"+ex2.ID.String(), tok, nil, nil), 204, "delete exam 2")

	// Marks open once the exam is being sat.
	mPath := "/exams/papers/" + mathsPaper.String() + "/sections/"
	var sh exSheetDTO
	expect(t, a.do("GET", mPath+secA.ID.String(), teacherTok, nil, &sh), 200, "sheet before")
	if sh.Editable || sh.EditBlock != "marks_closed" || len(sh.Students) != 2 {
		t.Fatalf("closed sheet: %+v", sh)
	}
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "marks_entry"}, nil), 409, "skip scheduling")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "scheduled"}, &ex), 200, "scheduled")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "ongoing"}, &ex), 200, "ongoing")

	// The teacher marks their own section only.
	expect(t, a.do("GET", mPath+secB.ID.String(), teacherTok, nil, nil), 403, "not their section")
	expect(t, a.do("GET", "/exams/papers/"+artPaper.String()+"/sections/"+secA.ID.String(), teacherTok, nil, nil), 403, "not their subject")
	var mine []struct {
		PaperID uuid.UUID `json:"paper_id"`
	}
	expect(t, a.do("GET", "/exams/mark-sheets?branch_id="+b+"&academic_year_id="+y, teacherTok, nil, &mine), 200, "my sheets")
	if len(mine) != 1 || mine[0].PaperID != mathsPaper {
		t.Fatalf("my sheets: %+v", mine)
	}
	ali, sara := sh.Students[0].EnrollmentID, sh.Students[1].EnrollmentID
	rec := func(e uuid.UUID, th, pr float64) map[string]any {
		return map[string]any{"enrollment_id": e, "component_marks": map[string]float64{"theory": th, "practical": pr}}
	}
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{rec(ali, 80, 20)}}, nil), 422, "theory over 75")
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{
		map[string]any{"enrollment_id": ali, "marks_obtained": 90}}}, nil), 422, "total without components")
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{rec(ali, 61.5, 20)}}, &sh), 200, "save Ali")
	if sh.Students[0].Marks == nil || *sh.Students[0].Marks != "81.5" || sh.Students[0].Grade != "A" || sh.Summary.Entered != 1 {
		t.Fatalf("Ali: %+v", sh.Students[0])
	}
	expect(t, a.do("POST", mPath+secA.ID.String()+"/submit", teacherTok, nil, nil), 409, "incomplete")
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{
		map[string]any{"enrollment_id": sara, "is_absent": true}}, "submit": true}, &sh), 200, "save and submit")
	if sh.Status != "submitted" || sh.Editable || sh.Summary.Absent != 1 || sh.Summary.Passed != 1 {
		t.Fatalf("submitted: %+v", sh)
	}
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{rec(ali, 60, 20)}}, nil), 409, "teacher edits submitted")
	expect(t, a.do("POST", mPath+secA.ID.String()+"/approve", teacherTok, nil, nil), 403, "teacher approves")

	// The approver returns it with a reason; the teacher fixes and resubmits; then it's approved.
	expect(t, a.do("POST", mPath+secA.ID.String()+"/return", tok, map[string]any{"reason": "Check Ali's practical"}, &sh), 200, "return")
	if sh.Status != "draft" || sh.ReturnedReason != "Check Ali's practical" {
		t.Fatalf("returned: %+v", sh)
	}
	expect(t, a.do("PUT", mPath+secA.ID.String(), teacherTok, map[string]any{"records": []any{rec(ali, 61.5, 22)}, "submit": true}, &sh), 200, "resubmit")
	if sh.Students[0].Version != 2 || sh.Status != "submitted" {
		t.Fatalf("resubmitted: %+v", sh)
	}
	expect(t, a.do("POST", "/exams/"+eid+"/approve-all", tok, nil, &ex), 200, "approve all")
	approved := 0
	for _, s := range ex.Sheets {
		if s.Status == "approved" {
			approved++
		}
	}
	if approved != 1 {
		t.Fatalf("approve all: %+v", ex.Sheets)
	}
	expect(t, a.do("PUT", mPath+secA.ID.String(), tok, map[string]any{"records": []any{rec(ali, 60, 20)}}, nil), 409, "approved is locked")

	// Graded subjects take a grade from the exam's scale; optional subjects list only students who chose them.
	artPath := "/exams/papers/" + artPaper.String() + "/sections/" + secB.ID.String()
	expect(t, a.do("GET", artPath, tok, nil, &sh), 200, "art sheet")
	omar := sh.Students[0].EnrollmentID
	expect(t, a.do("PUT", artPath, tok, map[string]any{"records": []any{map[string]any{"enrollment_id": omar, "grade": "Z"}}}, nil), 422, "unknown grade")
	expect(t, a.do("PUT", artPath, tok, map[string]any{"records": []any{map[string]any{"enrollment_id": omar, "grade": "A+"}}}, &sh), 200, "grade")
	if sh.Students[0].Grade != "A+" || sh.Summary.Entered != 1 || sh.Students[0].Passed == nil || !*sh.Students[0].Passed {
		t.Fatalf("art: %+v", sh)
	}
	expect(t, a.do("GET", "/exams/papers/"+frPaper.String()+"/sections/"+secA.ID.String(), tok, nil, &sh), 200, "french")
	if len(sh.Students) != 0 {
		t.Fatalf("optional subject roster: %+v", sh.Students)
	}

	// Papers with marks keep their maximum; exams with marks can't go back to draft or be deleted.
	expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": sheet(map[string]any{
		"max_marks": 80, "pass_marks": 30}, day(11), "10:00")}, nil), 422, "max of a marked paper")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "scheduled"}, nil), 200, "back to scheduled")
	expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "draft"}, nil), 409, "draft with marks")
	expect(t, a.do("DELETE", "/exams/"+eid, tok, nil, nil), 409, "delete with marks")
	var list []struct {
		ID     uuid.UUID
		Papers int
	}
	expect(t, a.do("GET", "/exams?branch_id="+b+"&academic_year_id="+y, teacherTok, nil, &list), 200, "list")
	if len(list) != 1 || list[0].Papers != 4 {
		t.Fatalf("list: %+v", list)
	}
}
