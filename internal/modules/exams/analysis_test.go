package exams

import (
	"testing"

	"github.com/google/uuid"
)

func res(name string, student, section uuid.UUID, pct Score, result string, subs ...ResultSubject) StudentResult {
	sec := section
	return StudentResult{ID: uuid.New(), EnrollmentID: uuid.New(), StudentID: student, FullName: name, ClassID: uuid.Nil,
		ClassName: "Class 1", SectionID: &sec, SectionName: "A", Percentage: pct, Max: 10000, Result: result,
		Grade: map[bool]string{true: "A", false: "F"}[pct >= 5000], Subjects: subs}
}

func subj(id uuid.UUID, name string, pct Score, pass bool, status string) ResultSubject {
	return ResultSubject{SubjectID: id, SubjectName: name, Mode: "marks", Status: status, Percentage: sp(int64(pct)), IsPass: pass,
		Grade: map[bool]string{true: "A", false: "F"}[pass]}
}

func TestAnalyze(t *testing.T) {
	sec := uuid.New()
	math, eng := uuid.New(), uuid.New()
	teacher := uuid.New()
	rs := []StudentResult{
		res("Ali", uuid.New(), sec, 9000, ResultPass, subj(math, "Maths", 9500, true, SubjectSat), subj(eng, "English", 8500, true, SubjectSat)),
		res("Bina", uuid.New(), sec, 9000, ResultPass, subj(math, "Maths", 8000, true, SubjectSat), subj(eng, "English", 10000, true, SubjectSat)),
		res("Cyrus", uuid.New(), sec, 4500, ResultPass, subj(math, "Maths", 4000, true, SubjectSat), subj(eng, "English", 5000, true, SubjectSat)),
		res("Dua", uuid.New(), sec, 2000, ResultFail, subj(math, "Maths", 0, false, SubjectAbsent), subj(eng, "English", 4000, false, SubjectSat)),
		{ID: uuid.New(), FullName: "Withheld", Result: ResultWithheld, Max: 0, SectionID: &sec},
	}
	order := []GradeCount{{Grade: "A"}, {Grade: "B"}, {Grade: "F", Fail: true}}
	a := analyze(rs, order, map[[2]uuid.UUID]teacherRef{{sec, math}: {ID: teacher, Name: "Mr Khan"}}, 5000)

	if a.Overview.Students != 5 || a.Overview.Passed != 3 || a.Overview.Failed != 1 || a.Overview.Withheld != 1 {
		t.Fatalf("overview %+v", a.Overview)
	}
	if a.Overview.Lowest != 2000 || a.Overview.Median != 6750 {
		t.Fatalf("lowest/median %v %v", a.Overview.Lowest, a.Overview.Median)
	}
	if a.Grades[0].Students != 2 || a.Grades[1].Students != 0 || a.Grades[2].Students != 2 || !a.Grades[2].Fail {
		t.Fatalf("grades %+v", a.Grades)
	}
	if a.Buckets[9].Students != 2 || a.Buckets[4].Students != 1 || a.Buckets[2].Students != 1 {
		t.Fatalf("buckets %+v", a.Buckets)
	}
	if len(a.Sections) != 1 || a.Sections[0].Students != 4 || a.Sections[0].Lowest != 2000 || a.Sections[0].Highest != 9000 {
		t.Fatalf("sections %+v", a.Sections)
	}
	// Subjects sorted by name: English, Maths.
	if len(a.Subjects) != 2 || a.Subjects[1].Name != "Maths" || a.Subjects[1].Absent != 1 || a.Subjects[1].Students != 4 {
		t.Fatalf("subjects %+v", a.Subjects)
	}
	if top := a.Subjects[0].Toppers; len(top) != 3 || top[0].FullName != "Bina" || top[0].Rank != 1 {
		t.Fatalf("english toppers %+v", top)
	}
	// Ties share a rank: Ali and Bina both 1st, Cyrus 3rd.
	if a.Toppers[0].Rank != 1 || a.Toppers[1].Rank != 1 || a.Toppers[2].Rank != 3 || len(a.Toppers) != 4 {
		t.Fatalf("toppers %+v", a.Toppers)
	}
	// Teachers: Mr Khan (Maths) first, unassigned (English) last.
	if len(a.Teachers) != 2 || a.Teachers[0].Name != "Mr Khan" || a.Teachers[1].EmployeeID != nil || a.Teachers[0].Students != 4 {
		t.Fatalf("teachers %+v", a.Teachers)
	}
	if a.Teachers[0].PassRate != 7500 || len(a.Teachers[0].Lines) != 1 {
		t.Fatalf("teacher rate %+v", a.Teachers[0])
	}
	// Weak: Dua failed, Cyrus is under 50%.
	if a.WeakTotal != 2 || a.Weak[0].FullName != "Dua" || len(a.Weak[0].FailedSubjects) != 2 || a.Weak[1].FullName != "Cyrus" {
		t.Fatalf("weak %+v", a.Weak)
	}
}

func TestRankToppersKeepsTiesAtTheCut(t *testing.T) {
	ts := []Topper{{FullName: "a", Percentage: 90}, {FullName: "b", Percentage: 80}, {FullName: "c", Percentage: 80}, {FullName: "d", Percentage: 70}}
	out := rankToppers(ts, 2)
	if len(out) != 3 || out[2].Rank != 2 {
		t.Fatalf("got %+v", out)
	}
}

func TestCompareResults(t *testing.T) {
	sec := uuid.New()
	math := uuid.New()
	s1, s2, s3 := uuid.New(), uuid.New(), uuid.New()
	cur := []StudentResult{
		res("One", s1, sec, 8000, ResultPass, subj(math, "Maths", 8000, true, SubjectSat)),
		res("Two", s2, sec, 4000, ResultFail, subj(math, "Maths", 4000, false, SubjectSat)),
	}
	prev := []StudentResult{
		res("One", s1, sec, 6000, ResultPass, subj(math, "Maths", 6000, true, SubjectSat)),
		res("Two", s2, sec, 5000, ResultPass, subj(math, "Maths", 5000, true, SubjectSat)),
		res("Three", s3, sec, 9000, ResultPass, subj(math, "Maths", 9000, true, SubjectSat)),
	}
	c := compareResults(cur, prev, false)
	if c.Matched != 2 || c.Improved != 1 || c.Declined != 1 || c.Previous.Students != 3 {
		t.Fatalf("compare %+v", c)
	}
	if c.Risers[0].Change != 2000 || c.Fallers[0].Change != -1000 {
		t.Fatalf("movers %+v %+v", c.Risers, c.Fallers)
	}
	if len(c.Subjects) != 1 || *c.Subjects[0].Average != 6000 || *c.Subjects[0].PrevAverage != 6667 {
		t.Fatalf("subjects %+v", c.Subjects[0])
	}
	if only := compareResults(cur, prev, true); only.Previous.Students != 2 {
		t.Fatalf("only matched %+v", only.Previous)
	}
}
