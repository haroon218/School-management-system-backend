package welfare

import (
	"errors"
	"strings"
	"testing"
)

func ptr(s string) *string { return &s }

func TestActionDates(t *testing.T) {
	if _, _, err := actionDates("suspension", ptr("2026-03-02"), nil); !errors.Is(err, errSuspensionDates) {
		t.Fatalf("suspension without an end: %v", err)
	}
	if _, _, err := actionDates("detention", ptr("2026-03-05"), ptr("2026-03-02")); !errors.Is(err, errDateOrder) {
		t.Fatalf("end before start: %v", err)
	}
	from, to, err := actionDates("detention", nil, ptr("2026-03-05"))
	if err != nil || from == nil || !from.Equal(*to) {
		t.Fatalf("an end alone starts the same day: %v %v %v", from, to, err)
	}
	from, to, err = actionDates("warning", nil, nil)
	if err != nil || from != nil || to != nil {
		t.Fatalf("no dates: %v %v %v", from, to, err)
	}
}

func TestSummary(t *testing.T) {
	if got := summary("  Pushed   in line "); got != "Pushed in line" {
		t.Fatalf("squeeze: %q", got)
	}
	long := strings.Repeat("a", 200)
	if got := summary(long); len([]rune(got)) != summaryLen || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncate: %d %q", len([]rune(got)), got[len(got)-4:])
	}
}

func TestUniqueIDs(t *testing.T) {
	a, b := "0190c0b0-0000-7000-8000-000000000001", "0190c0b0-0000-7000-8000-000000000002"
	if got := uniqueIDs([]string{a, b, a}); len(got) != 2 || got[0].String() != a {
		t.Fatalf("got %v", got)
	}
}
