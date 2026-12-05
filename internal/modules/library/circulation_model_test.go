package library

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func day(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func TestPolicyFine(t *testing.T) {
	p := Policy{FinePerDayMinor: 500, GraceDays: 2, MaxFineMinor: 4000}
	cases := []struct {
		due, today string
		want       int64
	}{
		{"2026-03-10", "2026-03-09", 0},
		{"2026-03-10", "2026-03-10", 0},
		{"2026-03-10", "2026-03-12", 0},    // within grace
		{"2026-03-10", "2026-03-13", 500},  // 3 late, 1 charged
		{"2026-03-10", "2026-03-16", 2000}, // 6 late, 4 charged
		{"2026-03-10", "2026-04-30", 4000}, // capped
	}
	for _, c := range cases {
		if got := p.fine(day(c.due), day(c.today)); got != c.want {
			t.Errorf("fine(%s, %s) = %d, want %d", c.due, c.today, got, c.want)
		}
	}
	if got := (Policy{}).fine(day("2026-01-01"), day("2026-02-01")); got != 0 {
		t.Errorf("no rate: got %d", got)
	}
	if got := (Policy{FinePerDayMinor: 100}).fine(day("2026-01-01"), day("2026-02-01")); got != 3100 {
		t.Errorf("uncapped: got %d", got)
	}
}

func TestParsePolicy(t *testing.T) {
	if p := parsePolicy(nil); p != defaultPolicy {
		t.Errorf("nil: %+v", p)
	}
	if p := parsePolicy([]byte("{bad")); p != defaultPolicy {
		t.Errorf("bad json: %+v", p)
	}
	p := parsePolicy([]byte(`{"loan_days_student":7,"max_books_staff":9}`))
	if p.loanDays(BorrowerStudent) != 7 || p.maxBooks(BorrowerEmployee) != 9 || p.loanDays(BorrowerEmployee) != 30 || p.HoldDays != 3 {
		t.Errorf("partial: %+v", p)
	}
}

func TestSameBorrower(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	a2 := a
	if !sameBorrower(&a, nil, &a2, nil) || sameBorrower(&a, nil, &b, nil) || sameBorrower(&a, nil, nil, &a2) || !sameBorrower(nil, &b, nil, &b) {
		t.Error("sameBorrower")
	}
}

func TestItoa(t *testing.T) {
	for n, want := range map[int]string{0: "0", 7: "7", 120: "120"} {
		if got := itoa(n); got != want {
			t.Errorf("itoa(%d) = %q", n, got)
		}
	}
}
