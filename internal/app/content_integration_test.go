//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
)

type materialDTO struct {
	ID        uuid.UUID
	Kind      string
	Published bool
	File      *struct{ ID uuid.UUID }
	CanEdit   bool `json:"can_edit"`
}

type quizDTO struct {
	ID           uuid.UUID
	Status       string
	TotalMarks   int `json:"total_marks"`
	AttemptCount int `json:"attempt_count"`
	Questions    []struct {
		ID     uuid.UUID
		Answer any
	}
}

type attemptDTO struct {
	ID        uuid.UUID
	AttemptNo int  `json:"attempt_no"`
	Score     *int `json:"score"`
	Questions []struct {
		ID      uuid.UUID
		Kind    string
		Answer  any
		Correct *bool
	}
}

type myQuizDTO struct {
	State    string
	CanStart bool `json:"can_start"`
	Review   bool
	Attempts []attemptDTO
	Current  *attemptDTO
}

func TestMaterialsAndQuizzes(t *testing.T) {
	a := newTestAPI(t)
	tok, tenantID := a.signup("lc-school", "owner@lc.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID

	var cls, secA, secB, maths, eng struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 1", "code": "G1"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID}, {"subject_id": eng.ID}}}, nil), 200, "curriculum")
	var ali, sara studentDTO
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Ali", "dob": "2018-01-01",
		"gender": "male", "enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": secA.ID},
		"guardians": []map[string]any{{"relationship": "father", "is_primary_contact": true,
			"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": "raza@lc.test"}}}}, &ali), 201, "ali")
	expect(t, a.do("POST", "/students", tok, map[string]any{"branch_id": branch, "first_name": "Sara", "dob": "2018-01-01",
		"gender": "female", "enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": secA.ID}}, &sara), 201, "sara")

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
	teacherTok, mem := a.inviteAndAccept(tok, "t1@lc.test", roles["teacher"].ID)
	var emp employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha",
		"designation_id": teacherDesig, "joining_date": "2024-08-01", "user_id": mem.UserID}, &emp), 201, "teacher")
	expect(t, a.do("POST", "/teacher-assignments", tok, map[string]any{"section_id": secA.ID, "subject_id": maths.ID,
		"employee_id": emp.ID}, nil), 201, "assign")
	strangerTok, _ := a.inviteAndAccept(tok, "other@lc.test", roles["parent"].ID)
	expect(t, a.do("POST", "/guardians/"+ali.Guardians[0].GuardianID.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@lc.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	parentTok := sess.AccessToken

	var targets []struct {
		SectionID uuid.UUID `json:"section_id"`
	}
	expect(t, a.do("GET", "/learning/lookups", teacherTok, nil, &targets), 200, "lookups")
	if len(targets) != 1 || targets[0].SectionID != secA.ID {
		t.Fatalf("teacher targets: %+v", targets)
	}
	expect(t, a.do("GET", "/learning/lookups", parentTok, nil, nil), 403, "parent lookups")

	// ── Study materials ──
	mat := func(subject uuid.UUID, extra map[string]any) map[string]any {
		m := map[string]any{"class_id": cls.ID, "subject_id": subject, "title": "Chapter 3 notes", "kind": "note",
			"body": "Fractions are parts of a whole.", "published": true}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/materials", teacherTok, mat(eng.ID, nil), nil), 403, "not my subject")
	expect(t, a.do("POST", "/materials", teacherTok, mat(maths.ID, map[string]any{"kind": "link", "url": "javascript:x"}), nil), 422, "bad link")
	expect(t, a.do("POST", "/materials", teacherTok, mat(maths.ID, map[string]any{"kind": "file"}), nil), 422, "file needed")
	var note, link, file materialDTO
	expect(t, a.do("POST", "/materials", teacherTok, mat(maths.ID, nil), &note), 201, "note")
	expect(t, a.do("POST", "/materials", teacherTok, mat(maths.ID, map[string]any{"kind": "link", "title": "Video",
		"url": "https://example.com/fractions", "published": false}), &link), 201, "link draft")
	fileID := a.uploadReady(t, tok, "study_material", "fractions.pdf")
	expect(t, a.do("POST", "/materials", tok, mat(eng.ID, map[string]any{"kind": "file", "title": "Reading list",
		"file_id": fileID}), &file), 201, "file")
	if !note.CanEdit || file.File == nil || file.File.ID != fileID {
		t.Fatalf("materials: %+v %+v", note, file)
	}
	var mats []materialDTO
	expect(t, a.do("GET", "/materials", teacherTok, nil, &mats), 200, "teacher materials")
	if len(mats) != 2 {
		t.Fatalf("teacher sees %d materials", len(mats))
	}
	expect(t, a.do("GET", "/materials/"+file.ID.String(), teacherTok, nil, nil), 404, "not my material")
	expect(t, a.do("PUT", "/materials/"+note.ID.String(), teacherTok, mat(eng.ID, nil), nil), 422, "class/subject locked")
	expect(t, a.do("GET", "/materials/"+file.ID.String()+"/file", tok, nil, nil), 200, "staff download")

	aliQ := "?student_id=" + ali.ID.String()
	expect(t, a.do("GET", "/my/materials"+aliQ, parentTok, nil, &mats), 200, "family materials")
	if len(mats) != 2 { // the link is a draft
		t.Fatalf("family sees %d materials", len(mats))
	}
	expect(t, a.do("GET", "/my/materials"+aliQ+"&subject_id="+eng.ID.String(), parentTok, nil, &mats), 200, "by subject")
	if len(mats) != 1 {
		t.Fatalf("english materials: %d", len(mats))
	}
	expect(t, a.do("GET", "/my/materials/"+file.ID.String()+"/file"+aliQ, parentTok, nil, nil), 200, "family download")
	expect(t, a.do("GET", "/my/materials/"+link.ID.String()+"/file"+aliQ, parentTok, nil, nil), 404, "draft hidden")
	expect(t, a.do("GET", "/my/materials"+aliQ, strangerTok, nil, nil), 404, "not their child")
	expect(t, a.do("DELETE", "/materials/"+link.ID.String(), teacherTok, nil, nil), 204, "delete")

	// ── Quizzes ──
	now := time.Now().UTC()
	questions := []map[string]any{
		{"kind": "mcq", "prompt": "1/2 + 1/4 = ?", "options": []string{"3/4", "2/6"}, "answer": 0, "marks": 2},
		{"kind": "multi", "prompt": "Which equal 1/2?", "options": []string{"2/4", "3/6", "2/3"}, "answer": []int{1, 0}, "marks": 3},
		{"kind": "true_false", "prompt": "1/3 > 1/2", "answer": false, "marks": 1},
		{"kind": "short", "prompt": "Name the top number", "answer": []string{"numerator"}, "marks": 4},
	}
	quiz := func(section uuid.UUID, extra map[string]any) map[string]any {
		m := map[string]any{"section_id": section, "subject_id": maths.ID, "title": "Fractions quiz",
			"opens_at": now.Add(-time.Minute).Format(time.RFC3339), "closes_at": now.Add(time.Hour).Format(time.RFC3339),
			"duration_min": 10, "max_attempts": 2, "questions": questions}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	expect(t, a.do("POST", "/quizzes", teacherTok, quiz(secB.ID, nil), nil), 403, "not my section")
	expect(t, a.do("POST", "/quizzes", teacherTok, quiz(secA.ID, map[string]any{"questions": []any{}, "publish": true}), nil), 422, "no questions")
	bad := []map[string]any{{"kind": "mcq", "prompt": "x", "options": []string{"a", "b"}, "answer": 5, "marks": 1}}
	expect(t, a.do("POST", "/quizzes", teacherTok, quiz(secA.ID, map[string]any{"questions": bad}), nil), 422, "bad answer")
	expect(t, a.do("POST", "/quizzes", teacherTok, quiz(secA.ID, map[string]any{"closes_at": now.Add(-2 * time.Minute).Format(time.RFC3339)}), nil), 422, "closes before opens")
	var qz quizDTO
	expect(t, a.do("POST", "/quizzes", teacherTok, quiz(secA.ID, nil), &qz), 201, "draft quiz")
	if qz.Status != "draft" || qz.TotalMarks != 10 || len(qz.Questions) != 4 || qz.Questions[0].Answer == nil {
		t.Fatalf("quiz: %+v", qz)
	}
	qpath := "/quizzes/" + qz.ID.String()
	mypath := "/my/quizzes/" + qz.ID.String()
	expect(t, a.do("GET", mypath+aliQ, parentTok, nil, nil), 404, "draft hidden from families")
	expect(t, a.do("POST", qpath+"/publish", teacherTok, nil, &qz), 200, "publish")
	expect(t, a.do("POST", qpath+"/publish", teacherTok, nil, nil), 409, "publish twice")

	var myList []struct {
		ID    uuid.UUID
		State string
	}
	expect(t, a.do("GET", "/my/quizzes"+aliQ, parentTok, nil, &myList), 200, "family quizzes")
	if len(myList) != 1 || myList[0].State != "open" {
		t.Fatalf("family list: %+v", myList)
	}

	// First attempt: questions come without answers; saving keeps answers; starting again resumes.
	start := map[string]any{"student_id": ali.ID}
	var mq myQuizDTO
	expect(t, a.do("POST", mypath+"/attempts", parentTok, start, &mq), 200, "start")
	if mq.State != "in_progress" || mq.Current == nil || len(mq.Current.Questions) != 4 || mq.Current.Questions[0].Answer != nil {
		t.Fatalf("started: %+v", mq)
	}
	att := mq.Current.ID
	ids := []string{qz.Questions[0].ID.String(), qz.Questions[1].ID.String(), qz.Questions[2].ID.String(), qz.Questions[3].ID.String()}
	apath := mypath + "/attempts/" + att.String()
	expect(t, a.do("PUT", apath, parentTok, map[string]any{"student_id": ali.ID, "answers": map[string]any{ids[0]: 0}}, nil), 200, "save")
	expect(t, a.do("POST", mypath+"/attempts", parentTok, start, &mq), 200, "resume")
	if mq.Current == nil || mq.Current.ID != att {
		t.Fatalf("resume: %+v", mq.Current)
	}
	expect(t, a.do("PUT", apath, strangerTok, map[string]any{"student_id": ali.ID, "answers": map[string]any{}}, nil), 404, "stranger")
	expect(t, a.do("PUT", apath, parentTok, map[string]any{"student_id": ali.ID, "submit": true, "answers": map[string]any{
		ids[0]: 0, ids[1]: []int{0, 1}, ids[2]: true, ids[3]: "  Numerator ", "junk": 1}}, &mq), 200, "submit")
	if len(mq.Attempts) != 1 || mq.Attempts[0].Score == nil || *mq.Attempts[0].Score != 9 || mq.Review || len(mq.Attempts[0].Questions) != 0 {
		t.Fatalf("after submit: %+v", mq)
	}
	expect(t, a.do("PUT", apath, parentTok, map[string]any{"student_id": ali.ID, "answers": map[string]any{}}, nil), 409, "already submitted")

	// Once started, questions are locked; settings can still change.
	expect(t, a.do("PUT", qpath, teacherTok, quiz(secA.ID, nil), nil), 409, "questions locked")
	expect(t, a.do("DELETE", qpath, teacherTok, nil, nil), 409, "has attempts")
	settings := quiz(secA.ID, map[string]any{"title": "Fractions quiz (retake allowed)"})
	delete(settings, "questions")
	expect(t, a.do("PUT", qpath, teacherTok, settings, &qz), 200, "edit settings")

	// Second attempt runs out of time: it is submitted with what was saved.
	expect(t, a.do("POST", mypath+"/attempts", parentTok, start, &mq), 200, "second attempt")
	att2 := mq.Current.ID
	apath2 := mypath + "/attempts/" + att2.String()
	expect(t, a.do("PUT", apath2, parentTok, map[string]any{"student_id": ali.ID, "answers": map[string]any{ids[3]: "numerator"}}, nil), 200, "save 2")
	if err := database.WithTenantTx(context.Background(), a.db.Pool, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE quiz_attempts SET deadline_at = now() - interval '5 minutes' WHERE id = $1`, att2)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	expect(t, a.do("PUT", apath2, parentTok, map[string]any{"student_id": ali.ID, "submit": true, "answers": map[string]any{
		ids[0]: 0, ids[1]: []int{0, 1}, ids[2]: false, ids[3]: "numerator"}}, nil), 422, "time up")
	expect(t, a.do("GET", mypath+aliQ, parentTok, nil, &mq), 200, "after time up")
	if len(mq.Attempts) != 2 || *mq.Attempts[1].Score != 4 || mq.State != "done" || mq.CanStart || mq.Current != nil {
		t.Fatalf("after time up: %+v", mq)
	}
	expect(t, a.do("POST", mypath+"/attempts", parentTok, start, nil), 422, "no attempts left")

	// Staff results.
	var roster []struct {
		FullName  string `json:"full_name"`
		Attempts  int
		BestScore *int `json:"best_score"`
	}
	expect(t, a.do("GET", qpath+"/results", teacherTok, nil, &roster), 200, "results")
	if len(roster) != 2 || roster[0].Attempts+roster[1].Attempts != 2 {
		t.Fatalf("roster: %+v", roster)
	}
	for _, r := range roster {
		if r.FullName == "Sara" && r.BestScore != nil || r.FullName == "Ali" && (r.BestScore == nil || *r.BestScore != 9) {
			t.Fatalf("roster row: %+v", r)
		}
	}
	var attempts []attemptDTO
	expect(t, a.do("GET", qpath+"/results/"+ali.ID.String(), teacherTok, nil, &attempts), 200, "ali's attempts")
	if len(attempts) != 2 || len(attempts[0].Questions) != 4 || attempts[0].Questions[0].Correct == nil {
		t.Fatalf("attempts: %+v", attempts)
	}
	wrong := 0
	for _, x := range attempts[0].Questions {
		if !*x.Correct {
			wrong++
			if x.Kind != "true_false" {
				t.Fatalf("wrong question: %+v", x)
			}
		}
	}
	if wrong != 1 {
		t.Fatalf("wrong = %d", wrong)
	}

	// After it closes families see the marking.
	closed := quiz(secA.ID, map[string]any{"opens_at": now.Add(-2 * time.Hour).Format(time.RFC3339),
		"closes_at": now.Add(-time.Minute).Format(time.RFC3339)})
	delete(closed, "questions")
	expect(t, a.do("PUT", qpath, teacherTok, closed, nil), 200, "close")
	expect(t, a.do("GET", mypath+aliQ, parentTok, nil, &mq), 200, "review")
	if !mq.Review || mq.State != "closed" || len(mq.Attempts[0].Questions) != 4 || mq.Attempts[0].Questions[0].Answer == nil {
		t.Fatalf("review: %+v", mq)
	}
	_ = sara
}
