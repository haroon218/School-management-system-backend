//go:build integration

package app

import (
	"testing"

	"github.com/google/uuid"
)

func TestAcademicStructure(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("acad-school", "owner@acad.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	cur := years[0]
	branch := cur.BranchID

	type idDTO struct{ ID uuid.UUID }
	var lvl idDTO
	expect(t, a.do("POST", "/class-levels", tok, map[string]any{"name": "Primary", "sort": 1}, &lvl), 201, "level")
	var c5, c6 idDTO
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "class_level_id": lvl.ID, "name": "Grade 5", "code": "g5", "sort": 5}, &c5), 201, "class 5")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 6", "code": "G6", "sort": 6}, &c6), 201, "class 6")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Dup", "code": "G5"}, nil), 409, "dup class code")
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "X", "code": "X", "class_level_id": uuid.New()}, nil), 422, "unknown level")
	var classes []struct {
		Code      string
		LevelName string `json:"level_name"`
	}
	expect(t, a.do("GET", "/classes", tok, nil, &classes), 200, "classes")
	if len(classes) != 2 || classes[0].Code != "G5" || classes[0].LevelName != "Primary" {
		t.Fatalf("classes: %+v", classes)
	}

	var room idDTO
	expect(t, a.do("POST", "/rooms", tok, map[string]any{"branch_id": branch, "name": "R1", "code": "R1"}, &room), 201, "room")
	var secA struct {
		ID       uuid.UUID
		Name     string
		RoomCode string `json:"room_code"`
	}
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c5.ID, "academic_year_id": cur.ID, "name": "a", "capacity": 30, "room_id": room.ID}, &secA), 201, "section A")
	if secA.Name != "A" || secA.RoomCode != "R1" {
		t.Fatalf("section: %+v", secA)
	}
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c5.ID, "academic_year_id": cur.ID, "name": "A"}, nil), 409, "dup section")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c5.ID, "academic_year_id": cur.ID, "name": "B"}, nil), 201, "section B")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c6.ID, "academic_year_id": cur.ID, "name": "A"}, nil), 201, "6A")
	expect(t, a.do("DELETE", "/classes/"+c6.ID.String(), tok, nil, nil), 409, "class with sections")

	// Subjects + curriculum.
	var eng, math, bio, chem idDTO
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &math), 201, "math")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Biology", "code": "BIO", "type": "elective"}, &bio), 201, "bio")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Chemistry", "code": "CHEM", "type": "elective"}, &chem), 201, "chem")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English 2", "code": "eng"}, nil), 409, "dup subject")
	path := "/classes/" + c5.ID.String() + "/curriculum"
	var cur1 struct {
		ElectiveGroups []struct {
			ID   uuid.UUID
			Name string
		} `json:"elective_groups"`
		Subjects []struct {
			ID              uuid.UUID
			SubjectCode     string     `json:"subject_code"`
			MaxMarks        *float64   `json:"max_marks"`
			ElectiveGroupID *uuid.UUID `json:"elective_group_id"`
			IsOptional      bool       `json:"is_optional"`
		}
	}
	body := map[string]any{
		"academic_year_id": cur.ID,
		"elective_groups":  []map[string]any{{"name": "Science", "min_choices": 1, "max_choices": 1}},
		"subjects": []map[string]any{
			{"subject_id": eng.ID, "max_marks": 100, "pass_marks": 33, "periods_per_week": 6},
			{"subject_id": math.ID, "max_marks": 100, "pass_marks": 33.5},
			{"subject_id": bio.ID, "elective_group": "Science", "max_marks": 75},
			{"subject_id": chem.ID, "elective_group": "science", "max_marks": 75},
		},
	}
	expect(t, a.do("PUT", path, tok, body, &cur1), 200, "set curriculum")
	if len(cur1.Subjects) != 4 || len(cur1.ElectiveGroups) != 1 || cur1.Subjects[0].SubjectCode != "ENG" ||
		*cur1.Subjects[0].MaxMarks != 100 || cur1.Subjects[2].ElectiveGroupID == nil || !cur1.Subjects[3].IsOptional {
		t.Fatalf("curriculum: %+v", cur1)
	}
	engRow := cur1.Subjects[0].ID
	// Re-save without chemistry: English keeps its row ID, chemistry is removed.
	body["subjects"] = body["subjects"].([]map[string]any)[:3]
	expect(t, a.do("PUT", path, tok, body, &cur1), 200, "edit curriculum")
	if len(cur1.Subjects) != 3 || cur1.Subjects[0].ID != engRow {
		t.Fatalf("edit kept IDs? %+v", cur1.Subjects)
	}
	body["subjects"] = []map[string]any{{"subject_id": eng.ID, "max_marks": 50, "pass_marks": 60}}
	expect(t, a.do("PUT", path, tok, body, nil), 422, "pass > max")
	expect(t, a.do("DELETE", "/subjects/"+eng.ID.String(), tok, nil, nil), 409, "subject in use")
	expect(t, a.do("DELETE", "/subjects/"+chem.ID.String(), tok, nil, nil), 204, "unused subject")

	// Clone into next year.
	var next yearDTO
	expect(t, a.do("POST", "/academic-years", tok, map[string]any{
		"branch_id": branch, "name": "Next", "start_date": "2040-04-01", "end_date": "2041-03-31"}, &next), 201, "next year")
	var res struct {
		Sections       int
		ElectiveGroups int `json:"elective_groups"`
		ClassSubjects  int `json:"class_subjects"`
	}
	clone := map[string]any{"from_academic_year_id": cur.ID, "to_academic_year_id": next.ID}
	expect(t, a.do("POST", "/academics/clone-structure", tok, clone, &res), 200, "clone")
	if res.Sections != 3 || res.ElectiveGroups != 1 || res.ClassSubjects != 3 {
		t.Fatalf("clone: %+v", res)
	}
	expect(t, a.do("POST", "/academics/clone-structure", tok, clone, nil), 409, "clone twice")
	var nextCur struct {
		Subjects []struct {
			ElectiveGroupID *uuid.UUID `json:"elective_group_id"`
		}
		ElectiveGroups []struct{ ID uuid.UUID } `json:"elective_groups"`
	}
	expect(t, a.do("GET", path+"?academic_year_id="+next.ID.String(), tok, nil, &nextCur), 200, "next curriculum")
	if len(nextCur.Subjects) != 3 || *nextCur.Subjects[2].ElectiveGroupID != nextCur.ElectiveGroups[0].ID {
		t.Fatalf("cloned curriculum remaps groups: %+v", nextCur)
	}
	var secs []any
	expect(t, a.do("GET", "/sections?academic_year_id="+next.ID.String(), tok, nil, &secs), 200, "next sections")
	if len(secs) != 3 {
		t.Fatalf("next sections: %d", len(secs))
	}

	// Closed year is read-only.
	expect(t, a.do("POST", "/academic-years/"+next.ID.String()+"/close", tok, nil, nil), 200, "close next")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": c5.ID, "academic_year_id": next.ID, "name": "Z"}, nil), 422, "closed year")

	// Houses.
	expect(t, a.do("POST", "/houses", tok, map[string]any{"branch_id": branch, "name": "Red", "color": "red"}, nil), 201, "house")
	expect(t, a.do("POST", "/houses", tok, map[string]any{"branch_id": branch, "name": "red"}, nil), 409, "dup house")

	// Teachers can view but not manage.
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@acad.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/sections", teacherTok, nil, nil), 200, "teacher views")
	expect(t, a.do("POST", "/subjects", teacherTok, map[string]any{"name": "Art", "code": "ART"}, nil), 403, "teacher can't manage")
}
