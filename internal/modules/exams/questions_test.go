package exams

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func qcodes(in QuestionInput) []string {
	var out []string
	for _, e := range checkQuestion(&in) {
		out = append(out, e.Field+":"+e.Code)
	}
	return out
}

func TestCheckQuestion(t *testing.T) {
	sub := uuid.New()
	ok := QuestionInput{SubjectID: sub, Type: QTypeMCQ, Difficulty: QEasy, Marks: 100, Body: "  2 + 2 = ?  ",
		Chapter: " Numbers ", Options: []QOption{{Text: "3"}, {Text: " 4 ", Correct: true}, {Text: "  "}}}
	if errs := checkQuestion(&ok); errs != nil {
		t.Fatalf("unexpected %v", errs)
	}
	if ok.Body != "2 + 2 = ?" || ok.Chapter != "Numbers" || len(ok.Options) != 2 || ok.Options[1].Text != "4" || ok.Status != QActive {
		t.Errorf("trimmed and blank options dropped: %+v", ok)
	}
	tf := QuestionInput{SubjectID: sub, Type: QTypeTrueFalse, Difficulty: QHard, Marks: 50, Body: "Sky is blue",
		Answer: " TRUE ", Options: []QOption{{Text: "x"}}}
	if errs := checkQuestion(&tf); errs != nil || tf.Answer != "true" || len(tf.Options) != 0 {
		t.Errorf("true/false normalised: %+v %v", tf, errs)
	}
	base := func(f func(*QuestionInput)) QuestionInput {
		in := QuestionInput{SubjectID: sub, Type: QTypeShort, Difficulty: QMedium, Marks: 200, Body: "Define force."}
		f(&in)
		return in
	}
	for _, c := range []struct {
		in   QuestionInput
		want string
	}{
		{base(func(in *QuestionInput) { in.SubjectID = uuid.Nil }), "subject_id:required"},
		{base(func(in *QuestionInput) { in.Type = "essay" }), "type:invalid"},
		{base(func(in *QuestionInput) { in.Difficulty = "insane" }), "difficulty:invalid"},
		{base(func(in *QuestionInput) { in.Marks = 49 }), "marks:range"},
		{base(func(in *QuestionInput) { in.Marks = 10001 }), "marks:range"},
		{base(func(in *QuestionInput) { in.Body = " " }), "body:invalid"},
		{base(func(in *QuestionInput) { in.Chapter = strings.Repeat("c", 81) }), "chapter:too_long"},
		{base(func(in *QuestionInput) { in.Status = "deleted" }), "status:invalid"},
		{base(func(in *QuestionInput) { in.Type = QTypeMCQ; in.Options = []QOption{{Text: "a", Correct: true}} }), "options:count"},
		{base(func(in *QuestionInput) { in.Type = QTypeMCQ; in.Options = []QOption{{Text: "a"}, {Text: "b"}} }), "options:no_correct"},
		{base(func(in *QuestionInput) {
			in.Type = QTypeMCQ
			in.Options = []QOption{{Text: "a"}, {Text: "A", Correct: true}}
		}), "options:duplicate"},
		{base(func(in *QuestionInput) { in.Type = QTypeTrueFalse; in.Answer = "maybe" }), "answer:invalid"},
		{base(func(in *QuestionInput) { in.Type = QTypeFillBlank; in.Answer = "x" }), "body:no_blank"},
		{base(func(in *QuestionInput) { in.Type = QTypeFillBlank; in.Body = "Water boils at ___" }), "answer:required"},
	} {
		if got := qcodes(c.in); !slices.Contains(got, c.want) {
			t.Errorf("%+v: want %s, got %v", c.in, c.want, got)
		}
	}
}

func pool() []Question {
	mk := func(ch, typ, diff string, used int) Question {
		return Question{ID: uuid.New(), Chapter: ch, Type: typ, Difficulty: diff, Marks: 100, UsedIn: used}
	}
	return []Question{
		mk("Algebra", QTypeMCQ, QEasy, 0), mk("Algebra", QTypeMCQ, QEasy, 3), mk("Algebra", QTypeMCQ, QHard, 0),
		mk("Geometry", QTypeMCQ, QEasy, 1), mk("Geometry", QTypeShort, QMedium, 0), mk("Geometry", QTypeLong, QHard, 0),
	}
}

func TestPickQuestions(t *testing.T) {
	secs := []BlueprintSection{
		{Title: "A", Rules: []QPaperRule{{Type: QTypeMCQ, Count: 3}}},
		{Title: "B", Rules: []QPaperRule{{Type: QTypeMCQ, Difficulty: QHard, Chapter: "algebra", Count: 1}, {Type: QTypeLong, Count: 2}}},
	}
	out, shorts := PickQuestions(pool(), secs, 42)
	if len(out[0].Questions) != 3 || len(out[1].Questions) != 2 {
		t.Fatalf("sizes: %d %d", len(out[0].Questions), len(out[1].Questions))
	}
	if q := out[1].Questions[0]; q.Difficulty != QHard || q.Chapter != "Algebra" {
		t.Errorf("narrow rule picks first so the broad mcq rule leaves it: %+v", q)
	}
	for _, q := range out[0].Questions {
		if q.Difficulty == QHard {
			t.Errorf("broad rule took the only hard algebra mcq")
		}
	}
	if len(shorts) != 1 || shorts[0].Section != 1 || shorts[0].Rule != 1 || shorts[0].Wanted != 2 || shorts[0].Found != 1 {
		t.Errorf("shortfall for the long rule: %+v", shorts)
	}
	if out[0].Marks != 300 {
		t.Errorf("section marks: %v", out[0].Marks)
	}
	// least used first: two mcqs wanted from the three unused-or-less-used easy ones
	out, _ = PickQuestions(pool(), []BlueprintSection{{Title: "A", Rules: []QPaperRule{{Type: QTypeMCQ, Difficulty: QEasy, Count: 2}}}}, 7)
	for _, q := range out[0].Questions {
		if q.UsedIn == 3 {
			t.Errorf("most-used question picked before less-used ones")
		}
	}
	// same seed, same draw
	p := pool()
	a, _ := PickQuestions(p, []BlueprintSection{{Title: "A", Rules: []QPaperRule{{Count: 4}}}}, 9)
	b, _ := PickQuestions(p, []BlueprintSection{{Title: "A", Rules: []QPaperRule{{Count: 4}}}}, 9)
	for i := range a[0].Questions {
		if a[0].Questions[i].ID != b[0].Questions[i].ID {
			t.Fatal("seeded draw is not repeatable")
		}
	}
}

func TestCheckBlueprintAndPaper(t *testing.T) {
	if errs := checkBlueprint("sections", nil, true); len(errs) != 1 {
		t.Errorf("required sections: %v", errs)
	}
	secs := []BlueprintSection{{Title: " ", Rules: []QPaperRule{{Type: "x", Difficulty: "y", Count: 0}}}}
	got := map[string]bool{}
	for _, e := range checkBlueprint("sections", secs, true) {
		got[e.Field+":"+e.Code] = true
	}
	for _, w := range []string{"sections[0].title:invalid", "sections[0].rules[0].type:invalid",
		"sections[0].rules[0].difficulty:invalid", "sections[0].rules[0].count:range"} {
		if !got[w] {
			t.Errorf("want %s in %v", w, got)
		}
	}
	big := []BlueprintSection{{Title: "A", Rules: []QPaperRule{{Count: 100}, {Count: 100}, {Count: 1}}}}
	if errs := checkBlueprint("sections", big, true); len(errs) != 1 || errs[0].Code != "too_many" {
		t.Errorf("over 200 questions: %v", errs)
	}

	id := uuid.New()
	in := QPaperInput{Name: " Unit test ", SubjectID: uuid.New(), Sections: []QPaperSection{{Title: "A", QuestionIDs: []uuid.UUID{id}}}}
	if errs := checkQPaper(&in); errs != nil || in.Status != QPaperDraft || in.Name != "Unit test" {
		t.Errorf("valid paper: %v %+v", errs, in)
	}
	dup := QPaperInput{Name: "x", SubjectID: uuid.New(), DurationMinutes: 700, Status: "printed",
		Sections: []QPaperSection{{Title: "A", QuestionIDs: []uuid.UUID{id}}, {Title: "B", QuestionIDs: []uuid.UUID{id}}}}
	got = map[string]bool{}
	for _, e := range checkQPaper(&dup) {
		got[e.Field+":"+e.Code] = true
	}
	for _, w := range []string{"duration_minutes:range", "status:invalid", "sections[1].question_ids:duplicate"} {
		if !got[w] {
			t.Errorf("want %s in %v", w, got)
		}
	}
	empty := QPaperInput{Name: "x", SubjectID: uuid.New(), Sections: []QPaperSection{{Title: "A"}}}
	if errs := checkQPaper(&empty); len(errs) != 1 || errs[0].Code != "empty" {
		t.Errorf("empty paper: %v", errs)
	}
}

func TestFillSectionsAndChapters(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	secs, missing := fillSections([]QPaperSection{{Title: "A", QuestionIDs: []uuid.UUID{a, b}}},
		map[uuid.UUID]Question{a: {ID: a, Marks: 250}})
	if missing != 1 || len(secs[0].Questions) != 1 || secs[0].Marks != 250 {
		t.Errorf("missing questions counted: %d %+v", missing, secs)
	}
	ch := chapterCounts([]sqlc.QbChaptersRow{
		{Chapter: "Algebra", Topic: "Linear", Difficulty: QEasy, N: 2},
		{Chapter: "algebra", Topic: "linear", Difficulty: QHard, N: 1},
		{Chapter: "Algebra", Topic: "", Difficulty: QEasy, N: 4},
		{Chapter: "Geometry", Topic: "Circles", Difficulty: QMedium, N: 3},
	})
	if len(ch) != 2 || ch[0].Count != 7 || ch[0].ByDifficulty[QEasy] != 6 || len(ch[0].Topics) != 1 || ch[1].Count != 3 {
		t.Errorf("chapter counts: %+v", ch)
	}
}

func TestRenderQuestionPaper(t *testing.T) {
	mcq := Question{ID: uuid.New(), Type: QTypeMCQ, Marks: 100, Body: "Pick <b>four</b>",
		Options: []QOption{{Text: "3"}, {Text: "4", Correct: true}}}
	tf := Question{ID: uuid.New(), Type: QTypeTrueFalse, Marks: 50, Body: "Sky is blue", Answer: "true"}
	long := Question{ID: uuid.New(), Type: QTypeLong, Marks: 500, Body: "Explain gravity.", Answer: "Mass attracts mass."}
	d := QPaperDetail{Name: "Mid-term maths", SubjectName: "Maths", ClassLevelName: "Grade 5", DurationMinutes: 90,
		Instructions: "Answer all.", TotalMarks: 650, Sections: []QPaperSectionFull{
			{Title: "Section A", Marks: 150, Questions: []Question{mcq, tf}},
			{Title: "Section B", Marks: 500, Questions: []Question{long}},
		}}
	html, err := RenderQuestionPaper(QPaperPrint{School: "Green Valley", Paper: d})
	if err != nil {
		t.Fatal(err)
	}
	s := string(html)
	for _, w := range []string{"Green Valley", "Mid-term maths", "90 minutes", "6.5", "(b) 4", "True / False",
		"Answer all.", `<span class="n">3.</span>`, "&lt;b&gt;four"} {
		if !strings.Contains(s, w) {
			t.Errorf("paper missing %q", w)
		}
	}
	if strings.Contains(s, "Mass attracts") {
		t.Error("paper printed an answer")
	}
	html, err = RenderQuestionPaper(QPaperPrint{School: "Green Valley", Paper: d, Answers: true})
	if err != nil {
		t.Fatal(err)
	}
	s = string(html)
	for _, w := range []string{"Answer key", "(b) 4", "True", "Mass attracts mass."} {
		if !strings.Contains(s, w) {
			t.Errorf("key missing %q", w)
		}
	}
	if strings.Contains(s, "Answer all.") {
		t.Error("key printed the student instructions")
	}
}
