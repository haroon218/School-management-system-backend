package exams

import (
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
	rs := computeResults(students, bands, true, 1)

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
	if rs := computeResults(students[2:3], bands, false, 0); rs[0].Result != ResultFail || rs[0].GPA != nil {
		t.Errorf("no compartments → fail, no gpa: %+v", rs[0])
	}
}

func TestComputeResultsOverall(t *testing.T) {
	o := Score(7425)
	rs := computeResults([]calcStudent{{EnrollmentID: uuid.New(), ClassID: uuid.New(), Overall: &o,
		Subjects: []calcSubject{{Mode: "marks", Status: SubjectSat, Obtained: 7000, Max: 10000, Pass: 3300}}}},
		defaultBands(), false, 0)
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
