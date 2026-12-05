//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

func TestPromotion(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("promo-school", "owner@promo.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	cur, branch := years[0].ID, years[0].BranchID
	var next yearDTO
	expect(t, a.do("POST", "/academic-years", tok, map[string]any{"branch_id": branch, "name": "Next", "start_date": "2040-04-01", "end_date": "2041-03-31"}, &next), 201, "next year")
	var c1, c2, s1, s2a, s2b struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1", "sort": 1}, &c1), 201, "c1")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2", "sort": 2}, &c2), 201, "c2")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c1.ID, "academic_year_id": cur, "name": "A"}, &s1), 201, "s1")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c2.ID, "academic_year_id": next.ID, "name": "A", "capacity": 1}, &s2a), 201, "s2a")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c1.ID, "academic_year_id": next.ID, "name": "A"}, &s2b), 201, "s2b")
	student := func(name string, cls, sec uuid.UUID) uuid.UUID {
		var s studentDTO
		expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": cur, "class_id": cls, "section_id": sec}}, &s), 201, name)
		return s.ID
	}
	ali := student("Ali", c1.ID, s1.ID)
	sara := student("Sara", c1.ID, s1.ID)
	omar := student("Omar", c1.ID, s1.ID)
	zain := student("Zain", c1.ID, s1.ID)
	var g2 studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Hina", "dob": "2017-01-01", "gender": "female",
		"enrollment": map[string]any{"academic_year_id": cur, "class_id": c2.ID}}, &g2), 201, "grade 2 student")

	q := "?from_year_id=" + cur.String() + "&to_year_id=" + next.ID.String()
	expect(t, a.do("GET", "/promotions?from_year_id="+next.ID.String()+"&to_year_id="+cur.String(), tok, nil, nil), 422, "backwards")
	var ov struct {
		Classes []struct {
			ID          uuid.UUID
			NextClassID *uuid.UUID `json:"next_class_id"`
			Active      int32
		}
		Sections []struct{ ID uuid.UUID }
	}
	expect(t, a.do("GET", "/promotions"+q, tok, nil, &ov), 200, "overview")
	if len(ov.Classes) != 2 || ov.Classes[0].ID != c1.ID || *ov.Classes[0].NextClassID != c2.ID || ov.Classes[1].NextClassID != nil ||
		ov.Classes[0].Active != 4 || len(ov.Sections) != 2 {
		t.Fatalf("overview: %+v", ov)
	}
	var roster struct {
		Items []struct {
			EnrollmentID uuid.UUID `json:"enrollment_id"`
			StudentID    uuid.UUID `json:"student_id"`
		}
	}
	expect(t, a.do("GET", "/promotions/roster"+q+"&class_id="+c1.ID.String(), tok, nil, &roster), 200, "roster")
	if len(roster.Items) != 4 {
		t.Fatalf("roster: %+v", roster)
	}
	enr := map[uuid.UUID]uuid.UUID{}
	for _, r := range roster.Items {
		enr[r.StudentID] = r.EnrollmentID
	}

	body := func(items ...map[string]any) map[string]any {
		return map[string]any{"from_year_id": cur, "to_year_id": next.ID, "leave_reason": "Moved city", "items": items}
	}
	// Section capacity 1: two promotions into s2a fail together, nothing is applied.
	rec := a.do("POST", "/promotions", tok, body(
		map[string]any{"enrollment_id": enr[ali], "action": "promote", "class_id": c2.ID, "section_id": s2a.ID},
		map[string]any{"enrollment_id": enr[sara], "action": "promote", "class_id": c2.ID, "section_id": s2a.ID}), nil)
	expect(t, rec, 422, "section full")
	wantCode(t, rec.Body.String(), "row")
	expect(t, a.do("POST", "/promotions", tok, body(map[string]any{"enrollment_id": enr[ali], "action": "promote"}), nil), 422, "promote needs class")

	var res struct{ Promoted, Detained, Graduated, Left int }
	expect(t, a.do("POST", "/promotions", tok, body(
		map[string]any{"enrollment_id": enr[ali], "action": "promote", "class_id": c2.ID, "section_id": s2a.ID},
		map[string]any{"enrollment_id": enr[sara], "action": "promote", "class_id": c2.ID},
		map[string]any{"enrollment_id": enr[omar], "action": "detain", "section_id": s2b.ID},
		map[string]any{"enrollment_id": enr[zain], "action": "leave"},
	), &res), 200, "apply")
	if res.Promoted != 2 || res.Detained != 1 || res.Left != 1 {
		t.Fatalf("result: %+v", res)
	}
	expect(t, a.do("POST", "/promotions", tok, body(map[string]any{"enrollment_id": enr[ali], "action": "detain"}), nil), 422, "twice")

	var gr struct {
		Items []struct {
			EnrollmentID uuid.UUID `json:"enrollment_id"`
		}
	}
	expect(t, a.do("GET", "/promotions/roster"+q+"&class_id="+c2.ID.String(), tok, nil, &gr), 200, "grade 2 roster")
	expect(t, a.do("POST", "/promotions", tok, body(map[string]any{"enrollment_id": gr.Items[0].EnrollmentID, "action": "graduate"}), &res), 200, "graduate")

	var st struct {
		Status      string
		Enrollments []struct {
			AcademicYearID uuid.UUID `json:"academic_year_id"`
			ClassID        uuid.UUID `json:"class_id"`
			Status         string
		}
	}
	expect(t, a.do("GET", "/students/"+ali.String(), tok, nil, &st), 200, "ali")
	if st.Status != "active" || len(st.Enrollments) != 2 {
		t.Fatalf("ali: %+v", st)
	}
	for _, e := range st.Enrollments {
		if e.AcademicYearID == cur && e.Status != "promoted" || e.AcademicYearID == next.ID && (e.Status != "active" || e.ClassID != c2.ID) {
			t.Fatalf("ali enrollments: %+v", st.Enrollments)
		}
	}
	expect(t, a.do("GET", "/students/"+zain.String(), tok, nil, &st), 200, "zain")
	if st.Status != "left" {
		t.Fatalf("zain: %+v", st)
	}
	expect(t, a.do("GET", "/students/"+g2.ID.String(), tok, nil, &st), 200, "hina")
	if st.Status != "alumni" {
		t.Fatalf("hina: %+v", st)
	}
	expect(t, a.do("GET", "/promotions"+q, tok, nil, &ov), 200, "overview after")
	if ov.Classes[0].Active != 0 {
		t.Fatalf("after: %+v", ov.Classes)
	}

	// Teachers can't promote.
	tTok, _ := a.inviteAndAccept(tok, "t@promo.test", a.roles(tok)["teacher"].ID)
	expect(t, a.do("GET", "/promotions"+q, tTok, nil, nil), 403, "teacher")
}
