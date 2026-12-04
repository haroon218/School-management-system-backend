package comms

import (
	"slices"
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	got := render("Dear {{ guardian.name }}, {{student.name}} was absent on {{date}}.{{missing}}",
		map[string]string{"guardian.name": "Raza", "student.name": "Ali", "date": "Mon, 2 Jan"})
	if got != "Dear Raza, Ali was absent on Mon, 2 Jan." {
		t.Fatalf("render: %q", got)
	}
}

func TestUnknownVars(t *testing.T) {
	got := unknownVars(EventAbsent, "{{student.name}} {{student.nam}} {{foo}} {{foo}}")
	if !slices.Equal(got, []string{"student.nam", "foo"}) {
		t.Fatalf("unknown: %v", got)
	}
	if got := unknownVars("no.such.event", "{{school.name}}"); len(got) != 1 {
		t.Fatalf("unknown event: %v", got)
	}
}

func TestDefaultsUseKnownVars(t *testing.T) {
	for _, tpl := range defaults {
		if u := unknownVars(tpl.EventKey, tpl.Subject+tpl.Body); len(u) > 0 {
			t.Errorf("%s/%s uses unknown vars %v", tpl.EventKey, tpl.Channel, u)
		}
	}
}

func TestExcerpt(t *testing.T) {
	if got := excerpt("short\n text", 20); got != "short text" {
		t.Fatalf("short: %q", got)
	}
	got := excerpt("Sports day is on Friday, wear house colours and bring water.", 30)
	if got != "Sports day is on Friday, wear…" {
		t.Fatalf("long: %q", got)
	}
	if got := excerpt(strings.Repeat("é", 50), 10); got != strings.Repeat("é", 10)+"…" {
		t.Fatalf("runes: %q", got)
	}
}

func TestSMSParts(t *testing.T) {
	cases := []struct {
		text string
		want int32
	}{
		{strings.Repeat("a", 160), 1},
		{strings.Repeat("a", 161), 2},
		{strings.Repeat("a", 306), 2},
		{strings.Repeat("a", 307), 3},
		{strings.Repeat("ب", 70), 1},
		{strings.Repeat("ب", 71), 2},
	}
	for _, c := range cases {
		if got := smsParts(c.text); got != c.want {
			t.Errorf("smsParts(%d runes) = %d, want %d", len([]rune(c.text)), got, c.want)
		}
	}
}
