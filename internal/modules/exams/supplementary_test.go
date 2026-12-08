package exams

import (
	"testing"

	"github.com/google/uuid"
)

func TestMergeReexam(t *testing.T) {
	en1, en2, en3 := uuid.New(), uuid.New(), uuid.New()
	eng, mat, sci := uuid.New(), uuid.New(), uuid.New()
	sub := func(id uuid.UUID, status string, got Score) calcSubject {
		return calcSubject{SubjectID: id, Mode: "marks", Status: status, Obtained: got, Max: 10000, Pass: 3300}
	}
	parent := []calcStudent{
		{EnrollmentID: en1, Subjects: []calcSubject{sub(eng, SubjectSat, 6000), sub(mat, SubjectSat, 2000), sub(sci, SubjectSat, 2500)}},
		{EnrollmentID: en2, Subjects: []calcSubject{sub(eng, SubjectSat, 7000), sub(mat, SubjectSat, 8000), sub(sci, SubjectSat, 5000)}},
		{EnrollmentID: en3, Subjects: []calcSubject{sub(eng, SubjectSat, 9000)}},
	}
	re := []calcStudent{
		{EnrollmentID: en1, Subjects: []calcSubject{sub(mat, SubjectSat, 4000), sub(sci, SubjectAbsent, 0)}},
		{EnrollmentID: en2, Subjects: []calcSubject{sub(mat, SubjectSat, 6000), sub(sci, SubjectSat, 7500), sub(eng, SubjectMissing, 0)}},
	}

	sup := mergeReexam(parent, re, KindSupplementary)
	if len(sup) != 2 {
		t.Fatalf("only candidates are recomputed, got %d", len(sup))
	}
	if sup[0].Subjects[1].Obtained != 4000 || sup[0].Subjects[2].Status != SubjectAbsent || sup[0].Subjects[0].Obtained != 6000 {
		t.Errorf("supplementary replaces re-sat subjects: %+v", sup[0].Subjects)
	}
	if parent[0].Subjects[1].Obtained != 2000 {
		t.Errorf("parent input must not change")
	}

	imp := mergeReexam(parent, re, KindImprovement)
	if imp[1].Subjects[1].Obtained != 8000 {
		t.Errorf("improvement keeps the better mark (80 over 60), got %d", imp[1].Subjects[1].Obtained)
	}
	if imp[1].Subjects[2].Obtained != 7500 {
		t.Errorf("improvement takes a higher mark, got %d", imp[1].Subjects[2].Obtained)
	}
	if imp[1].Subjects[0].Obtained != 7000 {
		t.Errorf("a missing re-exam mark keeps the parent's")
	}
	if imp[0].Subjects[2].Status != SubjectSat || imp[0].Subjects[2].Obtained != 2500 {
		t.Errorf("an improvement absence keeps the parent's mark: %+v", imp[0].Subjects[2])
	}
}

func TestNoCompartmentAfterReexam(t *testing.T) {
	r := &Rules{SupplementaryMax: 2}
	sts := []calcStudent{{Rules: r}, {}}
	noCompartment(sts)
	if sts[0].Rules.SupplementaryMax != 0 || r.SupplementaryMax != 2 {
		t.Errorf("re-exam rules drop the compartment without touching the shared rule set")
	}
}

func TestSameIDsAndItoa(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	if !sameIDs([]uuid.UUID{a, b}, []uuid.UUID{b, a}) || sameIDs([]uuid.UUID{a}, []uuid.UUID{a, b}) {
		t.Error("sameIDs")
	}
	if itoa(0) != "0" || itoa(42) != "42" || itoa(1203) != "1203" {
		t.Error("itoa")
	}
}
