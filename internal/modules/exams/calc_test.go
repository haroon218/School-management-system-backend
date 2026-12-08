package exams

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

func TestComputeResults(t *testing.T) {
	bands := defaultBands()
	secA, secB, cls := uuid.New(), uuid.New(), uuid.New()
	mk := func(sec uuid.UUID, subs ...calcSubject) calcStudent {
		return calcStudent{EnrollmentID: uuid.New(), ClassID: cls, SectionID: sec, Subjects: subs}
	}
	m := func(got int64, status string) calcSubject {
		return calcSubject{SubjectID: uuid.New(), Mode: "marks", Status: status, Obtained: Score(got * 100), Max: 10000, Pass: 3300}
	}
	art := calcSubject{SubjectID: uuid.New(), Mode: "grade", Status: SubjectSat, Grade: "F"}
	students := []calcStudent{
		mk(secA, m(90, SubjectSat), m(80, SubjectSat), art),              // 85 %
		mk(secA, m(85, SubjectSat), m(85, SubjectSat)),                   // 85 % tie
		mk(secA, m(30, SubjectSat), m(95, SubjectSat)),                   // 62.5 %, one fail
		mk(secB, m(0, SubjectAbsent), m(10, SubjectSat)),                 // two fails
		mk(secB, m(70, SubjectSat), m(0, SubjectExempt)),                 // exempt drops out → 70 %
		mk(secB, m(99, SubjectSat), calcSubject{Status: SubjectMissing}), // withheld
	}
	withRules(students, &Rules{SupplementaryMax: 1})
	rs := computeResults(students, bands, true)

	want := []struct {
		pct       Score
		result    string
		grade     string
		secRank   int
		classRank int
	}{
		{8500, ResultPass, "A", 1, 1},
		{8500, ResultPass, "A", 1, 1},
		{6250, ResultCompartment, "C", 3, 4},
		{500, ResultFail, "F", 2, 5},
		{7000, ResultPass, "B", 1, 3},
		{9900, ResultWithheld, "A+", 0, 0},
	}
	for i, w := range want {
		r := rs[i]
		if r.Percentage != w.pct || r.Result != w.result || r.Grade != w.grade || r.SectionRank != w.secRank || r.ClassRank != w.classRank {
			t.Errorf("student %d: got pct=%v result=%s grade=%s ranks=%d/%d; want %+v", i, r.Percentage, r.Result, r.Grade,
				r.SectionRank, r.ClassRank, w)
		}
	}
	if rs[0].Subjects[2].GradeOut != "F" || !rs[0].Subjects[2].IsPass {
		t.Errorf("grade-only subject must report its grade and never fail: %+v", rs[0].Subjects[2])
	}
	if rs[0].Max != 20000 {
		t.Errorf("grade-only subject must not count in the total: max=%v", rs[0].Max)
	}
	if rs[3].Subjects[0].IsPass || rs[3].Subjects[0].Obtained != 0 {
		t.Errorf("absent counts as 0 and fails: %+v", rs[3].Subjects[0])
	}
	// GPA: A+ (4.0) + A (3.6) → 3.8
	if rs[0].GPA == nil || *rs[0].GPA != 380 {
		t.Errorf("gpa = %v", rs[0].GPA)
	}
	withRules(students[2:3], &Rules{})
	if rs := computeResults(students[2:3], bands, false); rs[0].Result != ResultFail || rs[0].GPA != nil {
		t.Errorf("no compartments → fail, no gpa: %+v", rs[0])
	}
}

func TestComputeResultsOverall(t *testing.T) {
	o := Score(7425)
	rs := computeResults([]calcStudent{{EnrollmentID: uuid.New(), ClassID: uuid.New(), Overall: &o,
		Subjects: []calcSubject{{Mode: "marks", Status: SubjectSat, Obtained: 7000, Max: 10000, Pass: 3300}}}},
		defaultBands(), false)
	if rs[0].Percentage != 7425 || rs[0].Max != 10000 || rs[0].Grade != "B" || rs[0].ClassRank != 1 {
		t.Errorf("weighted overall: %+v", rs[0])
	}
}

func TestWeighted(t *testing.T) {
	if got := weighted([]Score{6000, 8000}, []Score{3000, 7000}); got != 7400 {
		t.Errorf("30%%·60 + 70%%·80 = %v", got)
	}
	if got := weighted([]Score{3333, 6667}, []Score{5000, 5000}); got != 5000 {
		t.Errorf("half up = %v", got)
	}
	if weighted(nil, nil) != 0 {
		t.Error("empty")
	}
}

func withRules(st []calcStudent, r *Rules) {
	for i := range st {
		st[i].Rules = r
	}
}

func TestResultRules(t *testing.T) {
	bands := defaultBands()
	cls := uuid.New()
	maths, eng, art := uuid.New(), uuid.New(), uuid.New()
	sub := func(id uuid.UUID, name string, got int64, status string) calcSubject {
		return calcSubject{SubjectID: id, Name: name, Mode: "marks", Status: status, Obtained: Score(got), Max: 10000, Pass: 3300}
	}
	one := func(r *Rules, subs ...calcSubject) calcResult {
		st := []calcStudent{{EnrollmentID: uuid.New(), ClassID: cls, Subjects: subs, Rules: r}}
		return computeResults(st, bands, false)[0]
	}

	// grace lifts the closest subject within 5 % of its marks, one subject only
	g := &Rules{GraceMaxPercent: 500, GraceMaxSubjects: 1, SupplementaryMax: 1}
	r := one(g, sub(maths, "Mathematics", 3000, SubjectSat), sub(eng, "English", 3100, SubjectSat))
	if r.Result != ResultCompartment || r.Grace != 200 || r.Subjects[1].Grace != 200 || !r.Subjects[1].IsPass || r.Subjects[0].IsPass {
		t.Errorf("grace to the nearest subject only: %+v", r)
	}
	if r.Note != "Grace: 2 marks in English." {
		t.Errorf("note = %q", r.Note)
	}
	// a shortfall beyond the cap gets no grace
	if r := one(g, sub(maths, "Mathematics", 2500, SubjectSat)); r.Grace != 0 || r.Result != ResultCompartment {
		t.Errorf("no grace beyond the cap: %+v", r)
	}

	// percent mode ignores paper pass marks; rounding nearest lifts 39.5 to 40
	pm := &Rules{PassMode: "percent", PassPercent: 4000, RoundMarks: "nearest"}
	if r := one(pm, sub(maths, "", 3950, SubjectSat)); r.Result != ResultPass || r.Subjects[0].Obtained != 4000 {
		t.Errorf("rounded to pass at 40 %%: %+v", r)
	}
	if r := one(&Rules{PassMode: "percent", PassPercent: 4000}, sub(maths, "", 3950, SubjectSat)); r.Result != ResultFail {
		t.Errorf("39.5 fails a 40 %% pass: %+v", r)
	}

	// only selected subjects decide the result
	sel := &Rules{PassSubjects: map[uuid.UUID]bool{maths: true}}
	r = one(sel, sub(maths, "", 5000, SubjectSat), sub(art, "", 1000, SubjectSat))
	if r.Result != ResultPass || r.Failed != 0 || r.Subjects[1].IsPass {
		t.Errorf("a non-counting subject is marked failed but doesn't fail the result: %+v", r)
	}

	// aggregate minimum
	agg := Score(5000)
	if r := one(&Rules{AggregateMin: &agg}, sub(maths, "", 4000, SubjectSat), sub(eng, "", 4000, SubjectSat)); r.Result != ResultFail || r.Note == "" {
		t.Errorf("below the overall minimum fails: %+v", r)
	}

	// medical absence excused
	med := sub(eng, "", 0, SubjectAbsent)
	med.Medical = true
	if r := one(&Rules{MedicalExempt: true}, sub(maths, "", 8000, SubjectSat), med); r.Result != ResultPass || r.Percentage != 8000 {
		t.Errorf("medical absence drops out: %+v", r)
	}
	if r := one(&Rules{}, sub(maths, "", 8000, SubjectSat), med); r.Result != ResultFail {
		t.Errorf("medical absence fails unless excused: %+v", r)
	}
}

func TestRankRules(t *testing.T) {
	cls := uuid.New()
	mk := func(r *Rules, got ...int64) []calcStudent {
		var out []calcStudent
		for _, g := range got {
			out = append(out, calcStudent{EnrollmentID: uuid.New(), ClassID: cls, Rules: r,
				Subjects: []calcSubject{{SubjectID: uuid.New(), Mode: "marks", Status: SubjectSat, Obtained: Score(g), Max: 10000, Pass: 3300}}})
		}
		return out
	}
	ranks := func(rs []calcResult) []int {
		out := make([]int, len(rs))
		for i, r := range rs {
			out[i] = r.ClassRank
		}
		return out
	}
	if got := ranks(computeResults(mk(&Rules{RankDense: true}, 9000, 8000, 8000, 7000), defaultBands(), false)); fmt.Sprint(got) != "[1 2 2 3]" {
		t.Errorf("dense ranks = %v", got)
	}
	if got := ranks(computeResults(mk(&Rules{}, 9000, 8000, 8000, 7000), defaultBands(), false)); fmt.Sprint(got) != "[1 2 2 4]" {
		t.Errorf("competition ranks = %v", got)
	}
	if got := ranks(computeResults(mk(&Rules{RankPassedOnly: true}, 9000, 2000), defaultBands(), false)); fmt.Sprint(got) != "[1 0]" {
		t.Errorf("failed students unranked = %v", got)
	}
}
