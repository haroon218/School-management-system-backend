//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

type studentDTO struct {
	ID          uuid.UUID
	AdmissionNo string `json:"admission_no"`
	FullName    string `json:"full_name"`
	Status      string
	Guardians   []struct {
		GuardianID       uuid.UUID `json:"guardian_id"`
		FullName         string    `json:"full_name"`
		IsPrimaryContact bool      `json:"is_primary_contact"`
		IsFeePayer       bool      `json:"is_fee_payer"`
	}
	Enrollments []struct {
		ID        uuid.UUID
		ClassName string     `json:"class_name"`
		SectionID *uuid.UUID `json:"section_id"`
		RollNo    *string    `json:"roll_no"`
	}
	Siblings []struct{ ID uuid.UUID }
}

func TestStudentsAndGuardians(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("stu-school", "owner@stu.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	var cls, other, sec struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &other), 201, "class 2")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A", "capacity": 2}, &sec), 201, "section")

	// Admission: number from the sequence, a new guardian becomes primary contact + fee payer, enrolled in a section.
	var ali studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Ali", "last_name": "Raza", "dob": "2018-03-04", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID, "roll_no": "1"},
		"guardians":  []map[string]any{{"relationship": "father", "guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001234567"}}},
	}, &ali), 201, "admit ali")
	if ali.AdmissionNo != "ADM-00001" || ali.FullName != "Ali Raza" || len(ali.Guardians) != 1 || len(ali.Enrollments) != 1 {
		t.Fatalf("ali: %+v", ali)
	}
	if g := ali.Guardians[0]; !g.IsPrimaryContact || !g.IsFeePayer {
		t.Fatalf("guardian defaults: %+v", g)
	}
	father := ali.Guardians[0].GuardianID

	// Sibling: link the existing guardian; same roll number in the section is a conflict.
	sib := map[string]any{
		"branch_id": branch, "first_name": "Sara", "last_name": "Raza", "dob": "2019-05-06", "gender": "female",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID, "roll_no": "1"},
		"guardians":  []map[string]any{{"relationship": "father", "guardian_id": father}},
	}
	expect(t, a.do("POST", "/students", tok, sib, nil), 409, "duplicate roll")
	sib["enrollment"].(map[string]any)["roll_no"] = "2"
	var sara studentDTO
	expect(t, a.do("POST", "/students", tok, sib, &sara), 201, "admit sara")
	if sara.AdmissionNo != "ADM-00002" || len(sara.Siblings) != 1 || sara.Siblings[0].ID != ali.ID {
		t.Fatalf("sara: %+v", sara)
	}
	// Section capacity 2 is now full.
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zed", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": sec.ID},
	}, nil), 422, "section full")
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zed", "dob": "2018-01-01", "gender": "male",
		"enrollment": map[string]any{"academic_year_id": year, "class_id": other.ID, "section_id": sec.ID},
	}, nil), 422, "section of another class")
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zed", "dob": "2030-01-01", "gender": "male"}, nil), 422, "future dob")
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zed", "dob": "2018-01-01", "gender": "male", "admission_no": "adm-00001"}, nil), 409, "dup admission no")

	// Unplaced student, enrolled later; can't enroll twice in the same year.
	var zed studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{
		"branch_id": branch, "first_name": "Zed", "dob": "2018-01-01", "gender": "male"}, &zed), 201, "admit zed")
	expect(t, a.do("POST", "/students/"+zed.ID.String()+"/enrollments", tok, map[string]any{
		"academic_year_id": year, "class_id": other.ID}, &zed), 201, "enroll zed")
	expect(t, a.do("POST", "/students/"+zed.ID.String()+"/enrollments", tok, map[string]any{
		"academic_year_id": year, "class_id": cls.ID}, nil), 409, "enrolled twice")

	// Placement: move Sara out of the section, freeing a seat; roll without a section is rejected.
	enr := sara.Enrollments[0].ID.String()
	expect(t, a.do("PATCH", "/enrollments/"+enr, tok, map[string]any{"section_id": ""}, nil), 422, "roll needs section")
	expect(t, a.do("PATCH", "/enrollments/"+enr, tok, map[string]any{"section_id": "", "roll_no": ""}, &sara), 200, "unplace")
	if sara.Enrollments[0].SectionID != nil || sara.Enrollments[0].RollNo != nil {
		t.Fatalf("placement: %+v", sara.Enrollments[0])
	}
	expect(t, a.do("PATCH", "/enrollments/"+enr, tok, map[string]any{"section_id": sec.ID, "roll_no": "7"}, &sara), 200, "re-place")

	// List: search by name, admission no, guardian phone; filter by class.
	var list []studentDTO
	for q, n := range map[string]int{"raza": 2, "ADM-00003": 1, "3001234567": 2, "nobody": 0} {
		expect(t, a.do("GET", "/students?q="+q, tok, nil, &list), 200, "search "+q)
		if len(list) != n {
			t.Fatalf("search %q: got %d want %d", q, len(list), n)
		}
	}
	expect(t, a.do("GET", "/students?class_id="+other.ID.String(), tok, nil, &list), 200, "by class")
	if len(list) != 1 || list[0].ID != zed.ID {
		t.Fatalf("by class: %+v", list)
	}
	expect(t, a.do("GET", "/students?limit=2", tok, nil, &list), 200, "page")
	if len(list) != 2 {
		t.Fatalf("page: %d", len(list))
	}

	// Guardians: add mother, make her primary; the old primary can't be dropped silently.
	var mother struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/guardians", tok, map[string]any{"full_name": "Hina Raza", "phone": "+923009999999", "email": "Hina@X.test"}, &mother), 201, "mother")
	expect(t, a.do("PUT", "/students/"+ali.ID.String()+"/guardians/"+father.String(), tok, map[string]any{
		"relationship": "father", "is_primary_contact": false}, nil), 422, "primary required")
	expect(t, a.do("PUT", "/students/"+ali.ID.String()+"/guardians/"+mother.ID.String(), tok, map[string]any{
		"relationship": "mother", "is_primary_contact": true}, &ali), 200, "link mother")
	primaries := 0
	for _, g := range ali.Guardians {
		if g.IsPrimaryContact {
			primaries++
			if g.GuardianID != mother.ID {
				t.Fatal("mother should be primary")
			}
		}
	}
	if len(ali.Guardians) != 2 || primaries != 1 {
		t.Fatalf("guardians: %+v", ali.Guardians)
	}
	expect(t, a.do("DELETE", "/students/"+ali.ID.String()+"/guardians/"+mother.ID.String(), tok, nil, nil), 422, "can't unlink primary")
	expect(t, a.do("DELETE", "/students/"+ali.ID.String()+"/guardians/"+father.String(), tok, nil, nil), 204, "unlink father")
	var gs []struct {
		ID           uuid.UUID
		StudentCount int32 `json:"student_count"`
	}
	expect(t, a.do("GET", "/guardians?q=raza", tok, nil, &gs), 200, "guardian search")
	if len(gs) != 2 {
		t.Fatalf("guardian search: %+v", gs)
	}
	var g struct {
		Email    *string
		Students []struct{ ID uuid.UUID }
	}
	expect(t, a.do("PATCH", "/guardians/"+mother.ID.String(), tok, map[string]any{"occupation": "Doctor"}, &g), 200, "patch guardian")
	if g.Email == nil || *g.Email != "hina@x.test" || len(g.Students) != 1 {
		t.Fatalf("guardian: %+v", g)
	}

	// Patch + archive.
	expect(t, a.do("PATCH", "/students/"+zed.ID.String(), tok, map[string]any{"last_name": "Khan", "nationality": "pk"}, &zed), 200, "patch")
	if zed.FullName != "Zed Khan" {
		t.Fatalf("patched: %+v", zed)
	}
	expect(t, a.do("DELETE", "/students/"+zed.ID.String(), tok, nil, nil), 204, "archive")
	expect(t, a.do("GET", "/students/"+zed.ID.String(), tok, nil, nil), 404, "archived hidden")

	// Permissions: teacher views only; accountant can't edit guardians.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@stu.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/students/"+ali.ID.String(), teacherTok, nil, nil), 200, "teacher views")
	expect(t, a.do("GET", "/guardians?q=raza", teacherTok, nil, nil), 200, "teacher searches guardians")
	expect(t, a.do("POST", "/students", teacherTok, map[string]any{"branch_id": branch, "first_name": "X", "dob": "2018-01-01", "gender": "male"}, nil), 403, "teacher can't admit")
	expect(t, a.do("PATCH", "/guardians/"+mother.ID.String(), teacherTok, map[string]any{"occupation": "x"}, nil), 403, "teacher can't edit guardian")
}
