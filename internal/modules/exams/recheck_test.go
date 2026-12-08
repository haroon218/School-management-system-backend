package exams

import (
	"testing"
	"time"
)

func TestRecheckOpen(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }
	cases := []struct {
		name                string
		status, year, until string
		published           bool
		today               time.Time
		want                bool
	}{
		{"open until the last day", StatusPublished, "active", "2026-12-10", true, day(10), true},
		{"closed after the last day", StatusPublished, "active", "2026-12-10", true, day(11), false},
		{"no window", StatusPublished, "active", "", true, day(1), false},
		{"unpublished exam", StatusComputed, "active", "2026-12-10", true, day(1), false},
		{"locked exam", StatusLocked, "active", "2026-12-10", true, day(1), false},
		{"result not published", StatusPublished, "active", "2026-12-10", false, day(1), false},
		{"closed year", StatusPublished, "closed", "2026-12-10", true, day(1), false},
	}
	for _, c := range cases {
		if got := recheckOpen(c.status, c.year, c.until, c.published, c.today); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestJSONEqual(t *testing.T) {
	if !jsonEqual(`{"theory":60,"practical":20}`, []byte(`{"practical": 20, "theory": 60}`)) {
		t.Error("same components in another order are equal")
	}
	if jsonEqual(`{"theory":61}`, []byte(`{"theory":60}`)) {
		t.Error("different marks differ")
	}
	if jsonEqual(`{"theory":61}`, nil) {
		t.Error("no stored components differ")
	}
}

func TestRecheckLiveAndLabels(t *testing.T) {
	for _, s := range []string{RecheckPending, RecheckInReview} {
		if !recheckLive(s) {
			t.Errorf("%s is live", s)
		}
	}
	for _, s := range []string{RecheckChanged, RecheckUnchanged, RecheckRejected, RecheckCancelled} {
		if recheckLive(s) {
			t.Errorf("%s is decided", s)
		}
	}
	for _, s := range []string{RecheckChanged, RecheckUnchanged, RecheckRejected} {
		if recheckOutcomeLabel[s] == "" {
			t.Errorf("%s has no label for guardians", s)
		}
	}
}
