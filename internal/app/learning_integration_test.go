//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type homeworkDTO struct {
	ID          uuid.UUID
	Status      string
	SectionID   uuid.UUID `json:"section_id"`
	Attachments []struct {
		ID       uuid.UUID
		FileName string `json:"file_name"`
	}
	SubmittedCount int  `json:"submitted_count"`
	CanEdit        bool `json:"can_edit"`
}

type rosterDTO struct {
	StudentID   uuid.UUID `json:"student_id"`
	FullName    string    `json:"full_name"`
	Status      string
	Late        bool
	Marks       *int
	Feedback    *string
	Attachments []struct{ ID uuid.UUID }
}

type myHomeworkDTO struct {
	ID          uuid.UUID
	CanSubmit   bool `json:"can_submit"`
	Attachments []struct{ ID uuid.UUID }
	Submission  rosterDTO
}

func TestHomework(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("hw-school", "owner@hw.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID

	var cls, secA, secB, maths, eng, urdu struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Urdu", "code": "URD"}, &urdu), 201, "urdu")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID}, {"subject_id": eng.ID}}}, nil), 200, "curriculum")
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
	ali := student("Ali", secA.ID, "raza@hw.test")
	sara := student("Sara", secA.ID, "")
	omar := student("Omar", secB.ID, "")

	// A maths teacher of section A, a parent with a portal account, and a parent of nobody.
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
	teacherTok, mem := a.inviteAndAccept(tok, "t1@hw.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha",
		"designation_id": teacherDesig, "joining_date": "2024-08-01", "user_id": mem.UserID}, &emp), 201, "teacher")
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": secA.ID, "subject_id": maths.ID,
		"employee_id": emp.ID}, nil), 201, "assign")
	strangerTok, _ := a.inviteAndAccept(tok, "other@hw.test", roles["parent"].ID)
	gpath := "/guardians/" + ali.Guardians[0].GuardianID.String()
	expect(t, a.do("POST", gpath+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@hw.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	parentTok := sess.AccessToken

	// Teachers set homework only for what they teach; the subject must be in the class.
	due := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	hw := func(section, subject uuid.UUID, extra map[string]any) map[string]any {
		m := map[string]any{"section_id": section, "subject_id": subject, "title": "Fractions worksheet",
			"description": "Exercises 1-10", "due_at": due, "max_marks": 10}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/homework", teacherTok, hw(secA.ID, eng.ID, nil), nil), 403, "not my subject")
	expect(t, a.do("POST", "/homework", teacherTok, hw(secB.ID, maths.ID, nil), nil), 403, "not my section")
	expect(t, a.do("POST", "/homework", tok, hw(secA.ID, urdu.ID, nil), nil), 422, "subject not in class")
	expect(t, a.do("POST", "/homework", tok, hw(secA.ID, maths.ID, map[string]any{"assigned_on": "2030-01-01"}), nil), 422, "due before set")
	expect(t, a.do("POST", "/homework", strangerTok, hw(secA.ID, maths.ID, nil), nil), 403, "parent can't set homework")

	var targets []struct {
		SectionID uuid.UUID `json:"section_id"`
		SubjectID uuid.UUID `json:"subject_id"`
	}
	expect(t, a.do("GET", "/homework/lookups", teacherTok, nil, &targets), 200, "teacher targets")
	if len(targets) != 1 || targets[0].SectionID != secA.ID || targets[0].SubjectID != maths.ID {
		t.Fatalf("teacher targets: %+v", targets)
	}
	expect(t, a.do("GET", "/homework/lookups", tok, nil, &targets), 200, "owner targets")
	if len(targets) != 4 { // 2 sections × 2 curriculum subjects
		t.Fatalf("owner targets: %+v", targets)
	}
	expect(t, a.do("GET", "/homework/lookups", strangerTok, nil, nil), 403, "parent targets")

	handout := a.uploadReady(t, teacherTok, "homework", "worksheet.pdf")
	var h homeworkDTO
	expect(t, a.do("POST", "/homework", teacherTok, hw(secA.ID, maths.ID, map[string]any{"attachments": []uuid.UUID{handout}}), &h), 201, "create")
	if h.Status != "draft" || len(h.Attachments) != 1 || !h.CanEdit {
		t.Fatalf("created: %+v", h)
	}
	path := "/homework/" + h.ID.String()
	my := "/my/homework/" + h.ID.String()
	q := "?student_id=" + ali.ID.String()

	// Families see published homework of their child's section only.
	var children []struct {
		StudentID uuid.UUID  `json:"student_id"`
		SectionID *uuid.UUID `json:"section_id"`
	}
	expect(t, a.do("GET", "/my/homework/children", parentTok, nil, &children), 200, "children")
	if len(children) != 1 || children[0].StudentID != ali.ID || *children[0].SectionID != secA.ID {
		t.Fatalf("children: %+v", children)
	}
	var mine []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/my/homework"+q, parentTok, nil, &mine), 200, "my list (draft)")
	if len(mine) != 0 {
		t.Fatalf("draft shown: %+v", mine)
	}
	expect(t, a.do("GET", my+q, parentTok, nil, nil), 404, "draft hidden")
	expect(t, a.do("POST", path+"/publish", teacherTok, nil, &h), 200, "publish")
	expect(t, a.do("POST", path+"/publish", teacherTok, nil, nil), 409, "publish twice")
	expect(t, a.do("GET", "/my/homework"+q, parentTok, nil, &mine), 200, "my list")
	if len(mine) != 1 {
		t.Fatalf("my list: %+v", mine)
	}
	expect(t, a.do("GET", "/my/homework"+q, strangerTok, nil, nil), 404, "not their child")
	expect(t, a.do("GET", "/my/homework?student_id="+omar.ID.String(), parentTok, nil, nil), 404, "someone else's child")
	var mh myHomeworkDTO
	expect(t, a.do("GET", my+q, parentTok, nil, &mh), 200, "my homework")
	if !mh.CanSubmit || len(mh.Attachments) != 1 || mh.Submission.Status != "pending" {
		t.Fatalf("my homework: %+v", mh)
	}
	var link struct{ URL string }
	expect(t, a.do("GET", my+"/files/"+handout.String()+q, parentTok, nil, &link), 200, "download handout")
	if link.URL == "" {
		t.Fatal("no handout link")
	}

	// The parent hands in a file and a note.
	expect(t, a.do("POST", my+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "  "}, nil), 422, "empty")
	var up struct {
		FileID uuid.UUID `json:"file_id"`
		URL    string
	}
	expect(t, a.do("POST", my+"/uploads", parentTok, map[string]any{"student_id": ali.ID, "file_name": "answers.pdf",
		"mime": "application/pdf", "size_bytes": 300}, &up), 201, "upload")
	expect(t, a.do("POST", my+"/uploads", strangerTok, map[string]any{"student_id": ali.ID, "file_name": "x.pdf",
		"mime": "application/pdf", "size_bytes": 300}, nil), 404, "stranger upload")
	a.store.Put(strings.TrimPrefix(up.URL, "memory://put/"), 300)
	expect(t, a.do("POST", my+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "Done, page 2 attached.",
		"attachments": []uuid.UUID{up.FileID}}, &mh), 200, "submit")
	if mh.Submission.Status != "submitted" || len(mh.Submission.Attachments) != 1 {
		t.Fatalf("submitted: %+v", mh.Submission)
	}
	expect(t, a.do("POST", my+"/submission", strangerTok, map[string]any{"student_id": ali.ID, "content": "x"}, nil), 404, "stranger submit")

	// The teacher sees the roster, records Sara's paper copy and grades Ali.
	var roster []rosterDTO
	expect(t, a.do("GET", path+"/submissions", teacherTok, nil, &roster), 200, "roster")
	byName := map[string]rosterDTO{}
	for _, r := range roster {
		byName[r.FullName] = r
	}
	if len(roster) != 2 || byName["Ali"].Status != "submitted" || byName["Sara"].Status != "pending" || len(byName["Ali"].Attachments) != 1 {
		t.Fatalf("roster: %+v", roster)
	}
	expect(t, a.do("GET", path+"/files/"+up.FileID.String(), teacherTok, nil, &link), 200, "teacher downloads work")
	sub := func(s studentDTO) string { return path + "/submissions/" + s.ID.String() }
	expect(t, a.do("PUT", sub(sara), teacherTok, map[string]any{"action": "return", "feedback": "x"}, nil), 422, "nothing to return")
	expect(t, a.do("PUT", sub(omar), teacherTok, map[string]any{"action": "receive"}, nil), 404, "not in section")
	var entry rosterDTO
	expect(t, a.do("PUT", sub(sara), teacherTok, map[string]any{"action": "receive"}, &entry), 200, "receive paper copy")
	if entry.Status != "submitted" {
		t.Fatalf("received: %+v", entry)
	}
	expect(t, a.do("PUT", sub(sara), teacherTok, map[string]any{"action": "receive"}, nil), 409, "already received")
	expect(t, a.do("PUT", sub(sara), teacherTok, map[string]any{"action": "return"}, nil), 422, "return needs feedback")
	expect(t, a.do("PUT", sub(sara), teacherTok, map[string]any{"action": "return", "feedback": "Show your working."}, &entry), 200, "return")
	if entry.Status != "returned" {
		t.Fatalf("returned: %+v", entry)
	}
	expect(t, a.do("PUT", sub(ali), teacherTok, map[string]any{"action": "grade", "marks": 11}, nil), 422, "over max")
	expect(t, a.do("PUT", sub(ali), teacherTok, map[string]any{"action": "grade"}, nil), 422, "marks required")
	expect(t, a.do("PUT", sub(ali), teacherTok, map[string]any{"action": "grade", "marks": 8, "feedback": "Good work"}, &entry), 200, "grade")
	if entry.Status != "graded" || entry.Marks == nil || *entry.Marks != 8 {
		t.Fatalf("graded: %+v", entry)
	}
	expect(t, a.do("POST", my+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "again"}, nil), 409, "graded is final")
	expect(t, a.do("GET", my+q, parentTok, nil, &mh), 200, "parent sees grade")
	if mh.CanSubmit || mh.Submission.Status != "graded" || mh.Submission.Feedback == nil || *mh.Submission.Feedback != "Good work" {
		t.Fatalf("parent graded view: %+v", mh)
	}

	// Published homework keeps its class; work handed in blocks deleting it. Viewers can't edit.
	expect(t, a.do("PUT", path, tok, hw(secB.ID, maths.ID, nil), nil), 409, "can't move published")
	expect(t, a.do("DELETE", path, teacherTok, nil, nil), 409, "has submissions")
	expect(t, a.do("GET", "/homework", tok, nil, &mine), 200, "owner list")
	var tl []struct{ ID uuid.UUID }
	expect(t, a.do("GET", "/homework", teacherTok, nil, &tl), 200, "teacher list")
	if len(mine) != 1 || len(tl) != 1 {
		t.Fatalf("lists: owner %d teacher %d", len(mine), len(tl))
	}

	// Past due: closed unless late work is allowed, which is then marked late.
	past := map[string]any{"title": "Yesterday's reading", "assigned_on": time.Now().AddDate(0, 0, -3).Format(time.DateOnly),
		"due_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), "publish": true}
	var late homeworkDTO
	expect(t, a.do("POST", "/homework", teacherTok, hw(secA.ID, maths.ID, past), &late), 201, "past due")
	lmy := "/my/homework/" + late.ID.String()
	expect(t, a.do("POST", lmy+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "late"}, nil), 422, "closed")
	past["allow_late"] = true
	expect(t, a.do("PUT", "/homework/"+late.ID.String(), teacherTok, hw(secA.ID, maths.ID, past), nil), 200, "allow late")
	expect(t, a.do("POST", lmy+"/submission", parentTok, map[string]any{"student_id": ali.ID, "content": "late"}, &mh), 200, "late submit")
	if mh.Submission.Status != "late" || !mh.Submission.Late {
		t.Fatalf("late: %+v", mh.Submission)
	}
	expect(t, a.do("GET", "/homework/"+late.ID.String()+"/submissions", teacherTok, nil, &roster), 200, "late roster")
	for _, r := range roster {
		if r.FullName == "Sara" && r.Status != "missing" {
			t.Fatalf("sara should be missing: %+v", r)
		}
	}

	// A draft with no work can be deleted.
	var draft homeworkDTO
	expect(t, a.do("POST", "/homework", teacherTok, hw(secA.ID, maths.ID, nil), &draft), 201, "draft")
	expect(t, a.do("DELETE", "/homework/"+draft.ID.String(), teacherTok, nil, nil), 204, "delete draft")
	expect(t, a.do("GET", "/homework/"+draft.ID.String(), teacherTok, nil, nil), 404, "gone")
}
