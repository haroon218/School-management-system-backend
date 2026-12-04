package admissions

import (
	"encoding/json"
	"testing"
)

func TestScoreJSON(t *testing.T) {
	for in, want := range map[string]Score{"72": 7200, "72.5": 7250, "72.25": 7225, "0.05": 5, `"40"`: 4000} {
		var s Score
		if err := json.Unmarshal([]byte(in), &s); err != nil || s != want {
			t.Errorf("unmarshal %s = %d, %v; want %d", in, s, err, want)
		}
	}
	for _, bad := range []string{"-1", "1.234", "abc", "1e3"} {
		var s Score
		if err := json.Unmarshal([]byte(bad), &s); err == nil {
			t.Errorf("unmarshal %s: want error", bad)
		}
	}
	for s, want := range map[Score]string{7200: "72", 7250: "72.5", 7225: "72.25", 5: "0.05", 0: "0"} {
		if b, _ := json.Marshal(s); string(b) != want {
			t.Errorf("marshal %d = %s; want %s", s, b, want)
		}
	}
}

func TestCleanAnswers(t *testing.T) {
	fields := []FormField{
		{Key: "religion", Label: "Religion", Type: "select", Required: true, Options: []string{"Islam", "Other"}},
		{Key: "siblings", Label: "Siblings at school", Type: "number"},
		{Key: "consent", Label: "I agree", Type: "checkbox", Required: true},
		{Key: "visit", Label: "Visit date", Type: "date"},
	}
	out, err := cleanAnswers(fields, json.RawMessage(`{"religion":"Islam","siblings":2,"consent":true,"junk":"x"}`), true)
	if err != nil || string(out) != `{"consent":true,"religion":"Islam","siblings":2}` {
		t.Fatalf("clean = %s, %v", out, err)
	}
	if _, err := cleanAnswers(fields, json.RawMessage(`{"religion":"Islam"}`), true); err == nil {
		t.Error("missing required checkbox: want error")
	}
	if _, err := cleanAnswers(fields, json.RawMessage(`{"religion":"Islam"}`), false); err != nil {
		t.Errorf("office entry skips required: %v", err)
	}
	if _, err := cleanAnswers(fields, json.RawMessage(`{"religion":"Hindu","consent":true}`), true); err == nil {
		t.Error("unknown option: want error")
	}
	if _, err := cleanAnswers(fields, json.RawMessage(`{"religion":"Islam","consent":true,"visit":"next week"}`), true); err == nil {
		t.Error("bad date: want error")
	}
	if _, err := cleanAnswers(fields, json.RawMessage(`[1]`), false); err == nil {
		t.Error("non-object: want error")
	}
}

func TestCheckFields(t *testing.T) {
	ok := []FormField{{Key: "a_1", Label: "A", Type: "text"}, {Key: "b", Label: "B", Type: "select", Options: []string{"x"}}}
	if err := checkFields(ok); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string][]FormField{
		"key":     {{Key: "Bad Key", Label: "A", Type: "text"}},
		"dup":     {{Key: "a", Label: "A", Type: "text"}, {Key: "a", Label: "B", Type: "text"}},
		"type":    {{Key: "a", Label: "A", Type: "file"}},
		"options": {{Key: "a", Label: "A", Type: "select"}},
		"label":   {{Key: "a", Label: " ", Type: "text"}},
	} {
		if err := checkFields(bad); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
