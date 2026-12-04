package academics

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
)

func TestParseMarks(t *testing.T) {
	ok := map[string]int64{"100": 10000, "33.5": 3350, "0.25": 25, "9999.99": 999999}
	for in, want := range ok {
		if got, valid := parseMarks(json.Number(in)); !valid || got != want {
			t.Errorf("%s → %d %v", in, got, valid)
		}
	}
	for _, bad := range []string{"-1", "1.234", "10000", "1e2", "abc", ""} {
		if _, valid := parseMarks(json.Number(bad)); valid {
			t.Errorf("%s accepted", bad)
		}
	}
	if *marksOut("100.00") != "100" || *marksOut("33.50") != "33.5" || marksOut("") != nil {
		t.Error("marksOut")
	}
}

func TestValidateCurriculum(t *testing.T) {
	sub := uuid.NewString
	n := func(s string) *json.Number { v := json.Number(s); return &v }
	g := "Science"
	lines, err := validateCurriculum(curriculumRequest{
		ElectiveGroups: []electiveGroupRequest{{Name: "Science", MinChoices: 1, MaxChoices: 2}},
		Subjects: []classSubjectRequest{
			{SubjectID: sub(), MaxMarks: n("100"), PassMarks: n("33")},
			{SubjectID: sub(), ElectiveGroup: &g},
		},
	})
	if err != nil || len(lines) != 2 || !lines[1].optional || lines[1].group != "science" {
		t.Fatalf("valid curriculum: %v %+v", err, lines)
	}
	dup := sub()
	missing := "Arts"
	_, err = validateCurriculum(curriculumRequest{
		ElectiveGroups: []electiveGroupRequest{{Name: "A", MinChoices: 3, MaxChoices: 1}, {Name: "a", MaxChoices: 1}},
		Subjects: []classSubjectRequest{
			{SubjectID: dup, MaxMarks: n("50"), PassMarks: n("60")},
			{SubjectID: dup, ElectiveGroup: &missing},
		},
	})
	if err == nil {
		t.Fatal("expected validation errors")
	}
}
