package hostel

import (
	"testing"
	"time"
)

func TestFits(t *testing.T) {
	for _, c := range []struct {
		hostel, gender string
		want           bool
	}{
		{"boys", "male", true}, {"boys", "female", false}, {"girls", "female", true}, {"girls", "other", false},
		{"mixed", "other", true}, {"staff", "male", false},
	} {
		if got := fits(c.hostel, c.gender); got != c.want {
			t.Errorf("fits(%s, %s) = %v", c.hostel, c.gender, got)
		}
	}
}

func TestFreeBed(t *testing.T) {
	if got := freeBed(3, nil); got != 1 {
		t.Errorf("empty room: %d", got)
	}
	if got := freeBed(3, []int16{1, 3}); got != 2 {
		t.Errorf("gap: %d", got)
	}
	if got := freeBed(2, []int16{2, 1}); got != 0 {
		t.Errorf("full: %d", got)
	}
}

func TestPassNext(t *testing.T) {
	cases := []struct{ from, action, want string }{
		{"requested", "approve", "approved"}, {"requested", "reject", "rejected"}, {"approved", "out", "out"},
		{"out", "in", "returned"}, {"requested", "cancel", "cancelled"}, {"approved", "cancel", "cancelled"},
		{"out", "cancel", ""}, {"approved", "approve", ""}, {"returned", "in", ""}, {"rejected", "out", ""},
	}
	for _, c := range cases {
		if got := passNext(c.from, c.action); got != c.want {
			t.Errorf("passNext(%s, %s) = %q, want %q", c.from, c.action, got, c.want)
		}
	}
	now := time.Date(2026, 5, 1, 18, 0, 0, 0, time.UTC)
	if !overdue("out", now.Add(-time.Minute), now) || overdue("out", now.Add(time.Minute), now) ||
		overdue("returned", now.Add(-time.Hour), now) {
		t.Error("overdue is wrong")
	}
}
