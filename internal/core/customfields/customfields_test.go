package customfields

import (
	"encoding/json"
	"testing"
)

var defs = []Def{
	{Key: "bus_pass", Label: "Bus pass", Type: Boolean, Active: true},
	{Key: "house_colour", Label: "House colour", Type: Select, Options: []string{"Red", "Blue"}, Required: true, Active: true},
	{Key: "sports", Label: "Sports", Type: Multiselect, Options: []string{"Cricket", "Hockey"}, Active: true},
	{Key: "siblings", Label: "Siblings", Type: Number, Active: true},
	{Key: "joined_club", Label: "Joined club", Type: Date, Active: true},
	{Key: "alt_phone", Label: "Alt phone", Type: Phone, Active: true},
	{Key: "alt_email", Label: "Alt email", Type: Email, Active: true},
	{Key: "old_code", Label: "Old code", Type: Text, Required: true, Active: false},
}

func TestApplyCreate(t *testing.T) {
	b, errs := Apply(defs, nil, json.RawMessage(`{"house_colour":"Red","bus_pass":true,"sports":["Hockey","Hockey"],"siblings":"2","joined_club":"2026-01-31","alt_phone":"+92 300 1234567","alt_email":"A@B.CO"}`), true)
	if errs != nil {
		t.Fatalf("unexpected errors %+v", errs)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["siblings"] != float64(2) || m["alt_email"] != "a@b.co" || len(m["sports"].([]any)) != 1 {
		t.Fatalf("bad normalisation %v", m)
	}
}

func TestApplyRequiredOnCreateOnly(t *testing.T) {
	_, errs := Apply(defs, nil, json.RawMessage(`{}`), true)
	if len(errs) != 1 || errs[0].Field != "custom_fields.house_colour" || errs[0].Code != "required" {
		t.Fatalf("want house_colour required, got %+v", errs)
	}
	// Updating other fields of an old record that lacks a newly required field is fine.
	if _, errs := Apply(defs, json.RawMessage(`{"bus_pass":false}`), json.RawMessage(`{"siblings":1}`), false); errs != nil {
		t.Fatalf("update should pass: %+v", errs)
	}
	// Clearing a required field is not.
	if _, errs := Apply(defs, json.RawMessage(`{"house_colour":"Red"}`), json.RawMessage(`{"house_colour":null}`), false); len(errs) != 1 {
		t.Fatalf("clearing required should fail: %+v", errs)
	}
}

func TestApplyRejects(t *testing.T) {
	cases := map[string]string{
		`{"house_colour":"Green"}`:     "invalid_option",
		`{"sports":["Chess"]}`:         "invalid_option",
		`{"siblings":"many"}`:          "invalid_number",
		`{"joined_club":"31/01/2026"}`: "invalid_date",
		`{"alt_phone":"abc"}`:          "invalid_phone",
		`{"alt_email":"nope"}`:         "invalid_email",
		`{"bus_pass":"maybe"}`:         "invalid_bool",
		`{"nickname":"x"}`:             "unknown_field",
	}
	for in, code := range cases {
		_, errs := Apply(defs, json.RawMessage(`{"house_colour":"Red"}`), json.RawMessage(in), false)
		if len(errs) != 1 || errs[0].Code != code {
			t.Errorf("%s: want %s, got %+v", in, code, errs)
		}
	}
	if _, errs := Apply(defs, nil, json.RawMessage(`[1]`), false); len(errs) != 1 || errs[0].Code != "object" {
		t.Errorf("non-object: %+v", errs)
	}
}

func TestApplyKeepsAndClears(t *testing.T) {
	b, errs := Apply(defs, json.RawMessage(`{"old_code":"X1","bus_pass":true,"sports":["Cricket"]}`), json.RawMessage(`{"bus_pass":null,"sports":[]}`), false)
	if errs != nil {
		t.Fatal(errs)
	}
	if string(b) != `{"old_code":"X1"}` {
		t.Fatalf("got %s", b)
	}
}

func TestCheckSpec(t *testing.T) {
	s, errs := CheckSpec(Spec{Key: "blood_donor", Label: " Blood donor ", Type: Select, Options: []string{" Yes", "", "No"}})
	if errs != nil || s.Label != "Blood donor" || len(s.Options) != 2 {
		t.Fatalf("got %+v %+v", s, errs)
	}
	_, errs = CheckSpec(Spec{Key: "1bad", Label: "", Type: "colour", Options: nil})
	if len(errs) != 3 {
		t.Fatalf("want 3 errors, got %+v", errs)
	}
	_, errs = CheckSpec(Spec{Key: "ok_key", Label: "L", Type: Multiselect, Options: []string{"A", "a"}})
	if len(errs) != 1 || errs[0].Code != "duplicate" {
		t.Fatalf("duplicate: %+v", errs)
	}
	s, _ = CheckSpec(Spec{Key: "ok_key", Label: "L", Type: Text, Options: []string{"A"}})
	if len(s.Options) != 0 {
		t.Fatal("options dropped for text")
	}
}

func TestTextOf(t *testing.T) {
	if TextOf(Def{}, true) != "Yes" || TextOf(Def{}, []any{"A", "B"}) != "A, B" || TextOf(Def{}, 2.5) != "2.5" || TextOf(Def{}, nil) != "" {
		t.Fatal("TextOf")
	}
}

func TestFilter(t *testing.T) {
	defs := []Def{{Key: "house", Label: "House", Type: Select, Options: []string{"Red"}}, {Key: "bus", Label: "Bus", Type: Boolean},
		{Key: "sports", Label: "Sports", Type: Multiselect}, {Key: "weight", Label: "Weight", Type: Number}}
	b, errs := Filter(defs, map[string]string{"house": "Red", "bus": "true", "sports": "Chess", "weight": "40"})
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	if m["house"] != "Red" || m["bus"] != true || m["weight"] != 40.0 || m["sports"].([]any)[0] != "Chess" {
		t.Fatalf("filter %s", b)
	}
	if _, errs := Filter(defs, map[string]string{"nope": "x", "bus": "maybe", "weight": "x"}); len(errs) != 3 {
		t.Fatalf("want 3 errors, got %+v", errs)
	}
}
