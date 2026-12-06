//go:build integration

package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type resultDTO struct {
	ID               uuid.UUID
	FullName         string       `json:"full_name"`
	Percentage       json.Number  `json:"percentage"`
	Grade            string       `json:"grade"`
	Result           string       `json:"result"`
	FailedSubjects   int          `json:"failed_subjects"`
	SectionRank      *int         `json:"section_rank"`
	ClassRank        *int         `json:"class_rank"`
	TeacherRemarks   string       `json:"teacher_remarks"`
	PrincipalRemarks string       `json:"principal_remarks"`
	PublishedAt      *time.Time   `json:"published_at"`
	AttendancePct    *json.Number `json:"attendance_percent"`
	Subjects         []struct {
		SubjectName string      `json:"subject_name"`
		Mode        string      `json:"mode"`
		Status      string      `json:"status"`
		Percentage  json.Number `json:"percentage"`
		Grade       string      `json:"grade"`
		IsPass      bool        `json:"is_pass"`
	}
}

type resultSheetDTO struct {
	Status  string
	Stale   bool
	Actions []string
	Stats   struct {
		Students, Passed, Failed, Compartment, Withheld int
		PassRate                                        json.Number `json:"pass_rate"`
		Average                                         json.Number
	}
	Subjects []struct {
		Name    string
		Average json.Number
	}
	Results []resultDTO
}

func (s resultSheetDTO) byName() map[string]resultDTO {
	out := map[string]resultDTO{}
	for _, r := range s.Results {
		out[r.FullName] = r
	}
	return out
}

func rank(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func TestResults(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("res-school", "owner@res.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	year, branch := years[0].ID, years[0].BranchID
	b, y := branch.String(), year.String()
	start, _ := time.Parse(time.DateOnly, years[0].StartDate)
	day := func(n int) string { return start.AddDate(0, 0, n).Format(time.DateOnly) }

	var cls, secA, secB, maths, eng, art struct{ ID uuid.UUID }
	expect(t, a.do("POST", "/classes", tok, map[string]any{"branch_id": branch, "name": "Grade 2", "code": "G2"}, &cls), 201, "class")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "A"}, &secA), 201, "A")
	expect(t, a.do("POST", "/sections", tok, map[string]any{"class_id": cls.ID, "academic_year_id": year, "name": "B"}, &secB), 201, "B")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Maths", "code": "MATH"}, &maths), 201, "maths")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "English", "code": "ENG"}, &eng), 201, "eng")
	expect(t, a.do("POST", "/subjects", tok, map[string]any{"name": "Art", "code": "ART", "assessment_mode": "grade"}, &art), 201, "art")
	expect(t, a.do("PUT", "/classes/"+cls.ID.String()+"/curriculum", tok, map[string]any{"academic_year_id": year,
		"subjects": []map[string]any{{"subject_id": maths.ID}, {"subject_id": eng.ID}, {"subject_id": art.ID}}}, nil), 200, "curriculum")
	studentIDs := map[string]uuid.UUID{}
	var aliGuardian uuid.UUID
	for _, s := range []struct {
		name string
		sec  uuid.UUID
	}{{"Ali", secA.ID}, {"Sara", secA.ID}, {"Omar", secB.ID}, {"Zara", secB.ID}} {
		var st studentDTO
		body := map[string]any{
			"branch_id": branch, "first_name": s.name, "dob": "2018-01-01", "gender": "male",
			"enrollment": map[string]any{"academic_year_id": year, "class_id": cls.ID, "section_id": s.sec},
		}
		if s.name == "Ali" {
			body["guardians"] = []map[string]any{{"relationship": "father", "is_primary_contact": true,
				"guardian": map[string]any{"full_name": "Raza Ahmed", "phone": "+923001110000", "email": "raza@res.test"}}}
		}
		expect(t, a.do("POST", "/students", tok, body, &st), 201, s.name)
		studentIDs[s.name] = st.ID
		if s.name == "Ali" {
			aliGuardian = st.Guardians[0].GuardianID
		}
	}

	// Ayesha is a class teacher (section A) with a login.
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
	ctTok, mem := a.inviteAndAccept(tok, "ct@res.test", roles["class_teacher"].ID)
	var ayesha employeeDTO
	expect(t, a.do("POST", "/employees", tok, map[string]any{"branch_id": branch, "first_name": "Ayesha",
		"designation_id": teacherDesig, "joining_date": "2024-08-01", "user_id": mem.UserID}, &ayesha), 201, "ayesha")
	expect(t, a.do("PUT", "/sections/"+secA.ID.String()+"/class-teacher", tok, map[string]any{"employee_id": ayesha.ID}, nil), 200, "class teacher")

	var look struct {
		AssessmentTypes []struct {
			ID   uuid.UUID
			Code string
		} `json:"assessment_types"`
	}
	expect(t, a.do("GET", "/exams/lookups?branch_id="+b+"&academic_year_id="+y, tok, nil, &look), 200, "lookups")
	types := map[string]uuid.UUID{}
	for _, at := range look.AssessmentTypes {
		types[at.Code] = at.ID
	}

	// An exam whose marks are entered (owner) for both sections. marks: name → {maths, english}; -1 = absent.
	runExam := func(name, code string, offset int, marks map[string][2]float64) (string, exDetailDTO) {
		var ex exDetailDTO
		expect(t, a.do("POST", "/exams", tok, map[string]any{"branch_id": branch, "academic_year_id": year, "name": name,
			"assessment_type_id": types[code], "start_date": day(offset), "end_date": day(offset + 3),
			"class_ids": []uuid.UUID{cls.ID}}, &ex), 201, name)
		eid := ex.ID.String()
		paper := func(subject uuid.UUID, d int) map[string]any {
			return map[string]any{"class_id": cls.ID, "subject_id": subject, "date": day(offset + d), "start_time": "09:00",
				"end_time": "10:00", "max_marks": 100, "pass_marks": 40}
		}
		expect(t, a.do("PUT", "/exams/"+eid+"/papers", tok, map[string]any{"papers": []any{
			paper(maths.ID, 0), paper(eng.ID, 1), paper(art.ID, 2)}}, &ex), 200, name+" papers")
		expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "scheduled"}, nil), 200, "scheduled")
		expect(t, a.do("POST", "/exams/"+eid+"/status", tok, map[string]any{"status": "ongoing"}, nil), 200, "ongoing")
		for _, p := range ex.PaperList {
			for _, sec := range []uuid.UUID{secA.ID, secB.ID} {
				path := "/exams/papers/" + p.ID.String() + "/sections/" + sec.String()
				var sh exSheetDTO
				expect(t, a.do("GET", path, tok, nil, &sh), 200, "sheet")
				var recs []map[string]any
				for _, st := range sh.Students {
					r := map[string]any{"enrollment_id": st.EnrollmentID}
					m := marks[st.FullName]
					switch {
					case p.SubjectID == art.ID:
						r["grade"] = "A"
					case p.SubjectID == maths.ID && m[0] < 0:
						r["is_absent"] = true
					case p.SubjectID == maths.ID:
						r["marks_obtained"] = m[0]
					default:
						r["marks_obtained"] = m[1]
					}
					recs = append(recs, r)
				}
				expect(t, a.do("PUT", path, tok, map[string]any{"records": recs, "submit": true}, nil), 200, "marks")
			}
		}
		return eid, ex
	}
	mid, _ := runExam("Mid-term", "midterm", 10, map[string][2]float64{
		"Ali": {80, 70}, "Sara": {60, 90}, "Omar": {30, 90}, "Zara": {-1, 50}})

	// Not before marks entry, and not while sheets await approval.
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", tok, nil, nil), 409, "ongoing")
	expect(t, a.do("POST", "/exams/"+mid+"/status", tok, map[string]any{"status": "marks_entry"}, nil), 200, "marks entry")
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", ctTok, nil, nil), 403, "class teacher computes")
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", tok, nil, nil), 409, "sheets pending")
	expect(t, a.do("POST", "/exams/"+mid+"/approve-all", tok, nil, nil), 200, "approve all")

	var rs resultSheetDTO
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", tok, nil, &rs), 200, "compute")
	got := rs.byName()
	check := func(name, pct, grade, result string, sec, cl int) {
		t.Helper()
		r := got[name]
		if string(r.Percentage) != pct || r.Grade != grade || r.Result != result || rank(r.SectionRank) != sec || rank(r.ClassRank) != cl {
			t.Errorf("%s: pct=%s grade=%s result=%s ranks=%d/%d; want %s %s %s %d/%d", name, r.Percentage, r.Grade, r.Result,
				rank(r.SectionRank), rank(r.ClassRank), pct, grade, result, sec, cl)
		}
	}
	check("Ali", "75", "B", "pass", 1, 1)
	check("Sara", "75", "B", "pass", 1, 1)
	check("Omar", "60", "C", "fail", 1, 3)
	check("Zara", "25", "F", "fail", 2, 4)
	if rs.Status != "computed" || rs.Stats.Students != 4 || rs.Stats.Passed != 2 || rs.Stats.PassRate != "50" ||
		len(rs.Subjects) != 2 || len(got["Ali"].Subjects) != 3 {
		t.Fatalf("sheet: %+v", rs)
	}
	for _, sj := range got["Zara"].Subjects {
		if sj.SubjectName == "Maths" && (sj.Status != "absent" || sj.IsPass) {
			t.Errorf("absent maths: %+v", sj)
		}
		if sj.Mode == "grade" && (sj.Grade != "A" || !sj.IsPass) {
			t.Errorf("art: %+v", sj)
		}
	}

	// Section filter; one result; remarks: the class teacher for their section, the principal's need manage.
	expect(t, a.do("GET", "/exams/"+mid+"/results?section_id="+secB.ID.String(), ctTok, nil, &rs), 200, "section B")
	if len(rs.Results) != 2 || len(rs.Actions) != 0 {
		t.Fatalf("section B: %+v", rs)
	}
	ali, omar := got["Ali"].ID.String(), got["Omar"].ID.String()
	var one resultDTO
	expect(t, a.do("PUT", "/exams/results/"+ali+"/remarks", ctTok, map[string]any{"teacher_remarks": "Steady work."}, &one), 200, "teacher remark")
	if one.TeacherRemarks != "Steady work." {
		t.Fatalf("remark: %+v", one)
	}
	expect(t, a.do("PUT", "/exams/results/"+omar+"/remarks", ctTok, map[string]any{"teacher_remarks": "x"}, nil), 403, "other section")
	expect(t, a.do("PUT", "/exams/results/"+ali+"/remarks", ctTok, map[string]any{"principal_remarks": "x"}, nil), 403, "principal remark")
	expect(t, a.do("PUT", "/exams/results/"+ali+"/remarks", tok, map[string]any{"principal_remarks": "Well done."}, nil), 200, "principal")

	// Compartments: with one allowed, Omar's single failed subject becomes a compartment; remarks survive recomputes.
	expect(t, a.do("PUT", "/settings/exams.compartment_max_subjects", tok, map[string]any{"value": 1}, nil), 200, "setting")
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", tok, nil, &rs), 200, "recompute")
	got = rs.byName()
	if got["Omar"].Result != "compartment" || got["Zara"].Result != "compartment" || got["Ali"].TeacherRemarks != "Steady work." ||
		got["Ali"].PrincipalRemarks != "Well done." || got["Ali"].ID.String() != ali {
		t.Fatalf("recompute: %+v", got)
	}

	// Publish → unpublish → reopen (stale) → compute → publish → lock.
	expect(t, a.do("POST", "/exams/"+mid+"/results/publish", tok, nil, &rs), 200, "publish")
	if rs.Status != "published" || rs.Results[0].PublishedAt == nil {
		t.Fatalf("published: %+v", rs)
	}
	expect(t, a.do("POST", "/exams/"+mid+"/results/reopen", tok, nil, nil), 409, "reopen published")
	expect(t, a.do("POST", "/exams/"+mid+"/results/unpublish", tok, nil, &rs), 200, "unpublish")
	expect(t, a.do("POST", "/exams/"+mid+"/results/reopen", tok, nil, &rs), 200, "reopen")
	if rs.Status != "marks_entry" || !rs.Stale || rs.Results[0].PublishedAt != nil {
		t.Fatalf("reopened: %+v", rs)
	}
	expect(t, a.do("POST", "/exams/"+mid+"/results/compute", tok, nil, nil), 200, "compute again")
	expect(t, a.do("POST", "/exams/"+mid+"/results/publish", tok, nil, nil), 200, "publish again")
	expect(t, a.do("POST", "/exams/"+mid+"/results/lock", tok, nil, &rs), 200, "lock")
	if rs.Status != "locked" || len(rs.Actions) != 0 {
		t.Fatalf("locked: %+v", rs)
	}
	expect(t, a.do("PUT", "/exams/results/"+ali+"/remarks", tok, map[string]any{"principal_remarks": "Late"}, nil), 409, "locked remarks")
	expect(t, a.do("POST", "/exams/"+mid+"/status", tok, map[string]any{"status": "scheduled"}, nil), 409, "locked exam status")

	// A final exam and a 30/70 weighted aggregation.
	final, _ := runExam("Final term", "final", 40, map[string][2]float64{
		"Ali": {90, 90}, "Sara": {50, 50}, "Omar": {70, 70}, "Zara": {60, 40}})
	midID, finalID := uuid.MustParse(mid), uuid.MustParse(final)
	aggBody := func(w1, w2 float64) map[string]any {
		return map[string]any{"branch_id": branch, "academic_year_id": year, "name": "Annual Result", "class_ids": []uuid.UUID{cls.ID},
			"components": []map[string]any{{"exam_id": midID, "weight": w1}, {"exam_id": finalID, "weight": w2}}}
	}
	expect(t, a.do("POST", "/exams/aggregations", tok, aggBody(30, 60), nil), 422, "weights must total 100")
	var agg struct {
		ID     uuid.UUID
		Status string
	}
	expect(t, a.do("POST", "/exams/aggregations", tok, aggBody(30, 70), &agg), 201, "aggregation")
	expect(t, a.do("POST", "/exams/aggregations", tok, aggBody(30, 70), nil), 409, "name taken")
	aid := agg.ID.String()
	expect(t, a.do("POST", "/exams/aggregations/"+aid+"/compute", tok, nil, nil), 409, "final not computed")
	expect(t, a.do("POST", "/exams/"+final+"/status", tok, map[string]any{"status": "marks_entry"}, nil), 200, "final marks entry")
	expect(t, a.do("POST", "/exams/"+final+"/approve-all", tok, nil, nil), 200, "final approve")
	expect(t, a.do("POST", "/exams/"+final+"/results/compute", tok, nil, nil), 200, "final compute")
	expect(t, a.do("POST", "/exams/aggregations/"+aid+"/compute", tok, nil, &rs), 200, "aggregate")
	got = rs.byName()
	check("Ali", "85.5", "A", "pass", 1, 1)
	check("Omar", "67", "C", "pass", 1, 2)
	check("Sara", "57.5", "D", "pass", 2, 3)
	check("Zara", "42.5", "E", "pass", 2, 4)
	for _, sj := range got["Zara"].Subjects {
		if sj.SubjectName == "Maths" && (sj.Percentage != "42" || !sj.IsPass || sj.Status != "sat") {
			t.Errorf("weighted maths: %+v", sj)
		}
	}
	var aggs struct {
		Items []struct{ Status string }
		Exams []struct{ ID uuid.UUID }
	}
	expect(t, a.do("GET", "/exams/aggregations?branch_id="+b+"&academic_year_id="+y, ctTok, nil, &aggs), 200, "list aggregations")
	if len(aggs.Items) != 1 || aggs.Items[0].Status != "computed" || len(aggs.Exams) != 2 {
		t.Fatalf("aggregations: %+v", aggs)
	}
	expect(t, a.do("POST", "/exams/aggregations/"+aid+"/publish", tok, nil, nil), 200, "publish aggregation")
	expect(t, a.do("PUT", "/exams/aggregations/"+aid, tok, aggBody(40, 60), nil), 409, "edit published")
	expect(t, a.do("DELETE", "/exams/aggregations/"+aid, tok, nil, nil), 409, "delete published")
	expect(t, a.do("POST", "/exams/aggregations/"+aid+"/unpublish", tok, nil, nil), 200, "unpublish aggregation")
	expect(t, a.do("PUT", "/exams/aggregations/"+aid, tok, aggBody(40, 60), &agg), 200, "edit")
	expect(t, a.do("GET", "/exams/aggregations/"+aid+"/results", tok, nil, &rs), 200, "stale results")
	if agg.Status != "draft" || !rs.Stale {
		t.Fatalf("edited: %+v %+v", agg, rs)
	}

	// Promotion suggestions need computed results; Grade 2 is the last class here, so passes graduate.
	expect(t, a.do("GET", "/exams/aggregations/"+aid+"/promotion", tok, nil, nil), 409, "stale aggregation")
	expect(t, a.do("POST", "/exams/aggregations/"+aid+"/compute", tok, nil, nil), 200, "recompute aggregation")
	var promo []struct {
		FullName   string `json:"full_name"`
		Suggestion string
	}
	expect(t, a.do("GET", "/exams/aggregations/"+aid+"/promotion", ctTok, nil, &promo), 200, "promotion")
	if len(promo) != 4 || promo[0].Suggestion != "graduate" {
		t.Fatalf("promotion: %+v", promo)
	}

	// Co-scholastic grades: the class teacher grades their own section from the configured areas and grades.
	coPath := "/exams/co-scholastic?section_id=" + secA.ID.String()
	var co struct {
		Areas    []string
		Grades   []string
		Editable bool
		Students []struct {
			EnrollmentID uuid.UUID `json:"enrollment_id"`
			Grades       map[string]string
		}
	}
	expect(t, a.do("GET", coPath, ctTok, nil, &co), 200, "co sheet")
	if !co.Editable || len(co.Areas) != 5 || len(co.Students) != 2 {
		t.Fatalf("co sheet: %+v", co)
	}
	first := co.Students[0].EnrollmentID
	coBody := func(sec uuid.UUID, grades map[string]string) map[string]any {
		return map[string]any{"section_id": sec, "records": []map[string]any{{"enrollment_id": first, "grades": grades}}}
	}
	expect(t, a.do("PUT", "/exams/co-scholastic", ctTok, coBody(secA.ID, map[string]string{"Discipline": "Z"}), nil), 422, "unknown grade")
	expect(t, a.do("PUT", "/exams/co-scholastic", ctTok, coBody(secA.ID, map[string]string{"Cooking": "A"}), nil), 422, "unknown area")
	expect(t, a.do("PUT", "/exams/co-scholastic", ctTok, coBody(secB.ID, map[string]string{"Discipline": "A"}), nil), 403, "other section")
	expect(t, a.do("PUT", "/exams/co-scholastic", ctTok, coBody(secA.ID, map[string]string{"Discipline": "A", "Sports": "B"}), &co), 200, "grade")
	if co.Students[0].Grades["Sports"] != "B" {
		t.Fatalf("co grades: %+v", co.Students[0])
	}

	// Report cards: JSON for one result, PDFs for one result and a whole section.
	var card struct {
		Title     string
		Published bool
		Result    struct {
			FullName string `json:"full_name"`
		}
		CoScholastic []struct{ Area, Grade string } `json:"co_scholastic"`
		Achievements []struct{ Title, Level, Position string }
	}
	// Achievements marked for the report print on it (D069); hidden ones don't.
	today := time.Now().Format(time.DateOnly)
	for _, ach := range []map[string]any{
		{"title": "Spelling bee", "category": "academic", "level": "district", "position": "1st"},
		{"title": "Quiet one", "category": "other", "level": "school", "show_on_report": false},
	} {
		ach["student_id"], ach["academic_year_id"], ach["achieved_on"] = studentIDs["Ali"], year, today
		expect(t, a.do("POST", "/achievements", tok, ach, nil), 201, "achievement")
	}
	expect(t, a.do("GET", "/exams/results/"+ali+"/report-card", ctTok, nil, &card), 200, "report card")
	if len(card.Achievements) != 1 || card.Achievements[0].Title != "Spelling bee" || card.Achievements[0].Position != "1st" {
		t.Fatalf("card achievements: %+v", card.Achievements)
	}
	if card.Title != "Mid-term" || !card.Published || card.Result.FullName != "Ali" {
		t.Fatalf("card: %+v", card)
	}
	for _, path := range []string{"/exams/results/" + ali + "/report-card.pdf",
		"/exams/" + mid + "/report-cards.pdf?section_id=" + secA.ID.String(),
		"/exams/aggregations/" + aid + "/report-cards.pdf?section_id=" + secB.ID.String()} {
		rec := a.do("GET", path, tok, nil, nil)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/pdf" || !strings.HasPrefix(rec.Body.String(), "%PDF") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Header())
		}
	}
	expect(t, a.do("GET", "/exams/"+final+"/report-cards.pdf", tok, nil, nil), 400, "section required")

	// Ali's father sees the published mid-term only (the aggregation is computed but not published).
	expect(t, a.do("POST", "/guardians/"+aliGuardian.String()+"/portal-invite", tok, nil, nil), 200, "portal invite")
	var sess struct {
		AccessToken string `json:"access_token"`
	}
	expect(t, a.do("POST", "/auth/accept-invite", "", map[string]string{"token": a.mail.lastToken(t, "raza@res.test"),
		"password": "parent-pass-1"}, &sess), 200, "accept")
	ptok := sess.AccessToken
	var mine []struct {
		ID         uuid.UUID
		Kind       string
		Title      string
		Percentage float64
		Grade      string
	}
	expect(t, a.do("GET", "/my/results?student_id="+studentIDs["Ali"].String(), ptok, nil, &mine), 200, "my results")
	if len(mine) != 1 || mine[0].ID.String() != ali || mine[0].Kind != "exam" || mine[0].Title != "Mid-term" {
		t.Fatalf("my results: %+v", mine)
	}
	var myOne resultDTO
	expect(t, a.do("GET", "/my/results/"+ali, ptok, nil, &myOne), 200, "my result")
	if myOne.FullName != "Ali" || len(myOne.Subjects) == 0 {
		t.Fatalf("my result: %+v", myOne)
	}
	expect(t, a.do("GET", "/my/results/"+ali+"/report-card", ptok, nil, &card), 200, "my report card")
	if card.Title != "Mid-term" || card.Result.FullName != "Ali" {
		t.Fatalf("my card: %+v", card)
	}
	if rec := a.do("GET", "/my/results/"+ali+"/report-card.pdf", ptok, nil, nil); rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "%PDF") {
		t.Fatalf("my card pdf: %d", rec.Code)
	}
	expect(t, a.do("GET", "/exams/aggregations/"+aid+"/results", tok, nil, &rs), 200, "agg results")
	expect(t, a.do("GET", "/my/results/"+rs.byName()["Ali"].ID.String(), ptok, nil, nil), 404, "unpublished")
	expect(t, a.do("GET", "/my/results/"+omar, ptok, nil, nil), 404, "not my child's")
	expect(t, a.do("GET", "/my/results?student_id="+studentIDs["Omar"].String(), ptok, nil, nil), 404, "not my child")
	expect(t, a.do("GET", "/my/results", ptok, nil, nil), 400, "student required")
	expect(t, a.do("GET", "/exams/results/"+ali, ptok, nil, nil), 403, "staff route")

	expect(t, a.do("DELETE", "/exams/aggregations/"+aid, tok, nil, nil), 204, "delete")
}
