//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

type unitDTO struct {
	ID          uuid.UUID
	Title       string
	Status      string
	DonePeriods int `json:"done_periods"`
	Topics      []unitDTO
}

type syllabusDTO struct {
	Editable       bool
	Units          []unitDTO
	TopicCount     int `json:"topic_count"`
	CoveredCount   int `json:"covered_count"`
	PlannedPeriods int `json:"planned_periods"`
	Percent        int
}

type planDTO struct {
	ID       uuid.UUID
	Status   string
	Overdue  bool
	Editable bool
	Periods  int
}

func TestSyllabusAndLessonPlans(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("lp-school", "owner@lp.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID

	var cls, secA, secB, maths, eng struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID}, {"subject_id": eng.ID}}}, nil), 200, "curriculum")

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
	teacherTok, mem := a.inviteAndAccept(tok, "t1@lp.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha",
		"designation_id": teacherDesig, "joining_date": "2024-08-01", "user_id": mem.UserID}, &emp), 201, "teacher")
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": secA.ID, "subject_id": maths.ID,
		"employee_id": emp.ID}, nil), 201, "assign")
	parentTok, _ := a.inviteAndAccept(tok, "p@lp.test", roles["parent"].ID)

	var targets []struct {
		SectionID uuid.UUID `json:"section_id"`
	}
	expect(t, a.do("GET", "/lesson-plans/lookups", teacherTok, nil, &targets), 200, "lookups")
	if len(targets) != 1 || targets[0].SectionID != secA.ID {
		t.Fatalf("teacher targets: %+v", targets)
	}
	expect(t, a.do("GET", "/lesson-plans", parentTok, nil, nil), 403, "parent")

	// ── Syllabus ──
	unit := func(tk string, subject uuid.UUID, parent *uuid.UUID, title string, periods any) (unitDTO, int) {
		var u unitDTO
		body := map[string]any{"class_id": cls.ID, "subject_id": subject, "title": title, "planned_periods": periods}
		if parent != nil {
			body["parent_id"] = parent
		}
		rec := a.do("POST", "/syllabus/units", tk, body, &u)
		return u, rec.Code
	}
	if _, code := unit(teacherTok, eng.ID, nil, "Grammar", nil); code != 403 {
		t.Fatalf("not my subject: %d", code)
	}
	u1, code := unit(teacherTok, maths.ID, nil, "Numbers", nil)
	expectCode(t, code, 201, "unit 1")
	u2, code := unit(teacherTok, maths.ID, nil, "Shapes", 6)
	expectCode(t, code, 201, "unit 2")
	t1, code := unit(teacherTok, maths.ID, &u1.ID, "Counting to 100", 4)
	expectCode(t, code, 201, "topic 1")
	t2, code := unit(teacherTok, maths.ID, &u1.ID, "Place value", 3)
	expectCode(t, code, 201, "topic 2")
	if _, code := unit(teacherTok, maths.ID, &t1.ID, "Too deep", nil); code != 422 {
		t.Fatalf("depth: %d", code)
	}
	expect(t, a.do("PUT", "/syllabus/order", teacherTok, map[string]any{"class_id": cls.ID, "subject_id": maths.ID,
		"parent_id": u1.ID, "ids": []uuid.UUID{t2.ID}}, nil), 422, "order mismatch")
	expect(t, a.do("PUT", "/syllabus/order", teacherTok, map[string]any{"class_id": cls.ID, "subject_id": maths.ID,
		"parent_id": u1.ID, "ids": []uuid.UUID{t2.ID, t1.ID}}, nil), 200, "order")
	expect(t, a.do("PUT", "/syllabus/units/"+u2.ID.String(), teacherTok, map[string]any{"title": "Shapes and space",
		"planned_periods": 5}, nil), 200, "rename")

	var syl syllabusDTO
	q := "/syllabus?class_id=" + cls.ID.String() + "&subject_id=" + maths.ID.String()
	expect(t, a.do("GET", q, teacherTok, nil, &syl), 200, "syllabus")
	if !syl.Editable || len(syl.Units) != 2 || syl.Units[0].Topics[0].ID != t2.ID || syl.TopicCount != 3 ||
		syl.PlannedPeriods != 12 || syl.Units[1].Title != "Shapes and space" {
		t.Fatalf("syllabus: %+v", syl)
	}
	expect(t, a.do("POST", "/syllabus/copy", tok, map[string]any{"class_id": cls.ID, "subject_id": maths.ID}, nil), 409, "copy over")
	expect(t, a.do("POST", "/syllabus/copy", tok, map[string]any{"class_id": cls.ID, "subject_id": eng.ID}, nil), 422, "nothing to copy")

	// ── Lesson plans ──
	day := func(d int) string { return time.Now().AddDate(0, 0, d).Format(time.DateOnly) }
	plan := func(tk string, section, subject uuid.UUID, unitID *uuid.UUID, date string, periods int) (planDTO, int) {
		var p planDTO
		body := map[string]any{"section_id": section, "subject_id": subject, "planned_date": date, "periods": periods,
			"title": "Lesson", "objectives": "Count in tens."}
		if unitID != nil {
			body["syllabus_unit_id"] = unitID
		}
		rec := a.do("POST", "/lesson-plans", tk, body, &p)
		return p, rec.Code
	}
	if _, code := plan(teacherTok, secB.ID, maths.ID, nil, day(1), 1); code != 403 {
		t.Fatalf("other section: %d", code)
	}
	if _, code := plan(teacherTok, secA.ID, maths.ID, &u1.ID, day(1), 1); code != 201 {
		t.Fatalf("plan on a unit: %d", code)
	}
	var engUnit unitDTO
	expect(t, a.do("POST", "/syllabus/units", tok, map[string]any{"class_id": cls.ID, "subject_id": eng.ID, "title": "Phonics"},
		&engUnit), 201, "eng unit")
	if _, code := plan(teacherTok, secA.ID, maths.ID, &engUnit.ID, day(1), 1); code != 422 {
		t.Fatalf("unit of another subject: %d", code)
	}
	past, code := plan(teacherTok, secA.ID, maths.ID, &t1.ID, day(-2), 2)
	expectCode(t, code, 201, "past plan")
	future, code := plan(teacherTok, secA.ID, maths.ID, &t2.ID, day(3), 1)
	expectCode(t, code, 201, "future plan")
	overdue, code := plan(teacherTok, secA.ID, maths.ID, nil, day(-3), 1)
	expectCode(t, code, 201, "overdue plan")
	if !past.Editable || !past.Overdue || past.Periods != 2 {
		t.Fatalf("past plan: %+v", past)
	}
	expect(t, a.do("PUT", "/lesson-plans/"+future.ID.String()+"/status", teacherTok, map[string]any{"status": "done"}, nil), 422, "future done")
	var done planDTO
	expect(t, a.do("PUT", "/lesson-plans/"+past.ID.String()+"/status", teacherTok, map[string]any{"status": "done",
		"reflection": "Went well."}, &done), 200, "done")
	if done.Status != "done" || done.Overdue {
		t.Fatalf("done: %+v", done)
	}
	expect(t, a.do("DELETE", "/lesson-plans/"+past.ID.String(), teacherTok, nil, nil), 409, "delete done")
	expect(t, a.do("DELETE", "/syllabus/units/"+u1.ID.String(), teacherTok, nil, nil), 409, "unit in use")

	expect(t, a.do("GET", q+"&section_id="+secA.ID.String(), teacherTok, nil, &syl), 200, "coverage syllabus")
	if syl.CoveredCount != 1 || syl.Percent != 33 || syl.Units[0].Status != "in_progress" ||
		syl.Units[0].Topics[1].Status != "covered" || syl.Units[0].Topics[0].Status != "planned" || syl.Units[1].Status != "not_started" {
		t.Fatalf("coverage syllabus: %+v", syl)
	}

	var cov []struct {
		SectionID   uuid.UUID `json:"section_id"`
		SubjectID   uuid.UUID `json:"subject_id"`
		Topics      int
		Covered     int
		Percent     int
		DonePeriods int `json:"done_periods"`
		Overdue     int
		Upcoming    int
	}
	expect(t, a.do("GET", "/syllabus/coverage", teacherTok, nil, &cov), 200, "teacher coverage")
	if len(cov) != 1 || cov[0].Covered != 1 || cov[0].Topics != 3 || cov[0].DonePeriods != 2 || cov[0].Overdue != 1 || cov[0].Upcoming != 2 {
		t.Fatalf("teacher coverage: %+v", cov)
	}
	expect(t, a.do("GET", "/syllabus/coverage", tok, nil, &cov), 200, "owner coverage")
	if len(cov) != 4 {
		t.Fatalf("owner coverage rows: %d", len(cov))
	}

	var list []planDTO
	expect(t, a.do("GET", "/lesson-plans?section_id="+secA.ID.String(), teacherTok, nil, &list), 200, "plans")
	if len(list) != 4 {
		t.Fatalf("plans: %d", len(list))
	}
	expect(t, a.do("GET", "/lesson-plans?from="+day(0)+"&to="+day(400), teacherTok, nil, nil), 400, "range")
	expect(t, a.do("GET", "/lesson-plans?status=done", teacherTok, nil, &list), 200, "done plans")
	if len(list) != 1 {
		t.Fatalf("done plans: %d", len(list))
	}

	// Skipping, re-planning and deleting.
	expect(t, a.do("PUT", "/lesson-plans/"+overdue.ID.String()+"/status", teacherTok, map[string]any{"status": "skipped"}, &done), 200, "skip")
	if done.Overdue {
		t.Fatalf("skipped is not overdue")
	}
	expect(t, a.do("PUT", "/lesson-plans/"+past.ID.String()+"/status", teacherTok, map[string]any{"status": "planned"}, nil), 200, "replan")
	expect(t, a.do("DELETE", "/lesson-plans/"+past.ID.String(), teacherTok, nil, nil), 204, "delete")
	expect(t, a.do("PUT", "/lesson-plans/"+future.ID.String(), teacherTok, map[string]any{"section_id": secA.ID,
		"subject_id": maths.ID, "planned_date": day(4), "title": "Place value with blocks"}, nil), 200, "edit")
	expect(t, a.do("GET", "/lesson-plans/"+future.ID.String(), parentTok, nil, nil), 403, "parent plan")
	expect(t, a.do("DELETE", "/syllabus/units/"+u2.ID.String(), teacherTok, nil, nil), 204, "delete unused unit")
}

func expectCode(t *testing.T, got, want int, what string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %d want %d", what, got, want)
	}
}
