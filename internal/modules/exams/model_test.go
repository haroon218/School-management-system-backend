package exams

import (
	"encoding/json"
	"testing"
)

func TestScoreJSON(t *testing.T) {
	for in, want := range map[string]Score{"61.5": 6150, "100": 10000, "0.05": 5, "7.25": 725, "-1": -100} {
		var s Score
		if err := json.Unmarshal([]byte(in), &s); err != nil || s != want {
			t.Errorf("%s → %d (%v), want %d", in, s, err, want)
		}
	}
	for _, bad := range []string{"1.234", "1e2", `"12"`, ".5"} {
		var s Score
		if err := json.Unmarshal([]byte(bad), &s); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	for s, want := range map[Score]string{6150: "61.5", 10000: "100", 5: "0.05", 725: "7.25", -150: "-1.5"} {
		b, _ := json.Marshal(s)
		if string(b) != want {
			t.Errorf("%d → %s, want %s", s, b, want)
		}
	}
}

func TestValidateBands(t *testing.T) {
	if errs := validateBands("gpa", defaultBands()); errs != nil {
		t.Fatalf("default bands: %v", errs)
	}
	gap := []Band{{Min: 0, Max: 4999, Grade: "F", IsFail: true}, {Min: 5100, Max: 10000, Grade: "P"}}
	if errs := validateBands("grade", gap); len(errs) != 1 || errs[0].Code != "gap" {
		t.Errorf("gap: %v", errs)
	}
	overlap := []Band{{Min: 0, Max: 5000, Grade: "F", IsFail: true}, {Min: 5000, Max: 10000, Grade: "P"}}
	if errs := validateBands("grade", overlap); len(errs) != 1 || errs[0].Code != "overlap" {
		t.Errorf("overlap: %v", errs)
	}
	allFail := []Band{{Min: 0, Max: 10000, Grade: "F", IsFail: true}}
	if errs := validateBands("grade", allFail); len(errs) != 1 || errs[0].Code != "no_pass" {
		t.Errorf("no pass: %v", errs)
	}
	noPoints := []Band{{Min: 0, Max: 10000, Grade: "P"}}
	if errs := validateBands("gpa", noPoints); len(errs) != 1 || errs[0].Code != "required" {
		t.Errorf("gpa points: %v", errs)
	}
	dupGrade := []Band{{Min: 0, Max: 4999, Grade: "A"}, {Min: 5000, Max: 10000, Grade: "a"}}
	if errs := validateBands("grade", dupGrade); len(errs) != 1 || errs[0].Code != "duplicate" {
		t.Errorf("duplicate: %v", errs)
	}
	if b, ok := gradeFor(defaultBands(), 8999); !ok || b.Grade != "A" {
		t.Errorf("89.99%% → %v", b)
	}
}

func TestValidateComponents(t *testing.T) {
	cs := []Component{{"theory", "Theory", 7500}, {"practical", "Practical", 2500}}
	if errs := validateComponents("c", 10000, cs); errs != nil {
		t.Errorf("valid: %v", errs)
	}
	if errs := validateComponents("c", 9000, cs); len(errs) != 1 || errs[0].Code != "sum" {
		t.Errorf("sum: %v", errs)
	}
	if errs := validateComponents("c", 10000, cs[:1]); len(errs) != 1 {
		t.Errorf("single: %v", errs)
	}
}

func sc(v Score) *Score { return &v }

func TestNormalize(t *testing.T) {
	marks := PaperRules{Max: 10000}
	if _, errs := normalize("r", marks, MarkInput{Marks: sc(10050)}); len(errs) != 1 || errs[0].Code != "range" {
		t.Errorf("over max: %v", errs)
	}
	if _, errs := normalize("r", marks, MarkInput{Marks: sc(5000), IsAbsent: true}); len(errs) != 1 {
		t.Errorf("absent with marks: %v", errs)
	}
	if _, errs := normalize("r", marks, MarkInput{Grade: "A"}); len(errs) != 1 || errs[0].Code != "marks_only" {
		t.Errorf("grade on marks paper: %v", errs)
	}
	comp := PaperRules{Max: 10000, Components: []Component{{"th", "Theory", 7500}, {"pr", "Practical", 2500}}}
	m, errs := normalize("r", comp, MarkInput{Components: map[string]Score{"th": 6000, "pr": 2050}})
	if errs != nil || m.Marks == nil || *m.Marks != 8050 {
		t.Errorf("components sum: %v %v", m.Marks, errs)
	}
	if _, errs := normalize("r", comp, MarkInput{Components: map[string]Score{"th": 8000, "pr": 1000}}); len(errs) != 1 {
		t.Errorf("component over max: %v", errs)
	}
	if _, errs := normalize("r", comp, MarkInput{Marks: sc(5000)}); len(errs) != 1 {
		t.Errorf("total without components: %v", errs)
	}
	grade := PaperRules{Max: 10000, GradeMode: true, Grades: []string{"A", "B"}}
	if _, errs := normalize("r", grade, MarkInput{Grade: "Z"}); len(errs) != 1 {
		t.Errorf("unknown grade: %v", errs)
	}
	if _, errs := normalize("r", grade, MarkInput{Marks: sc(10)}); len(errs) != 1 {
		t.Errorf("marks on graded subject: %v", errs)
	}
	if !(MarkInput{IsExempt: true}).complete(false) || (MarkInput{}).complete(false) || !(MarkInput{}).blank() {
		t.Error("complete/blank")
	}
}

func TestStatusAndPercent(t *testing.T) {
	if !canMove(StatusDraft, StatusScheduled) || canMove(StatusDraft, StatusMarksEntry) || !canMove(StatusMarksEntry, StatusOngoing) {
		t.Error("transitions")
	}
	if pct(6150, 7500) != 8200 || pct(1, 3) != 3333 || pct(2, 3) != 6667 {
		t.Errorf("pct: %d %d %d", pct(6150, 7500), pct(1, 3), pct(2, 3))
	}
	if !overlaps("09:00", "11:00", "10:30", "12:00") || overlaps("09:00", "10:00", "10:00", "11:00") {
		t.Error("overlaps")
	}
	if defaultPass(10000, -1) != 3300 || defaultPass(7500, 2500) != 2500 {
		t.Error("default pass")
	}
}
