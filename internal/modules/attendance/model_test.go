package attendance

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func d(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s)
	return t
}

func TestPercentage(t *testing.T) {
	var c Counts
	if c.Percentage() != nil {
		t.Fatal("empty counts should have no percentage")
	}
	c.add("present", 6)
	c.add("late", 1)
	c.add("half_day", 1)
	c.add("absent", 1)
	c.add("leave", 1)
	c.add("excused", 2)
	c.add("bogus", 9)
	if c.Total != 12 {
		t.Fatalf("total = %d", c.Total)
	}
	// (6 + 1 + 0.5) / (12 - 2) = 75%
	if p := c.Percentage(); p == nil || *p != 75 {
		t.Fatalf("pct = %v", p)
	}
	c = Counts{}
	c.add("present", 2)
	c.add("absent", 1)
	if p := c.Percentage(); *p != 66.7 {
		t.Fatalf("rounding: %v", *p)
	}
	c = Counts{}
	c.add("excused", 3)
	if c.Percentage() != nil {
		t.Fatal("only excused → no percentage")
	}
}

func TestEditRules(t *testing.T) {
	base := editRules{date: d("2026-12-03"), today: d("2026-12-04"), yearStart: d("2026-04-01"), yearEnd: d("2027-03-31"), windowDays: 7}
	cases := []struct {
		name string
		mod  func(*editRules)
		want string
	}{
		{"ok", func(*editRules) {}, ""},
		{"today", func(r *editRules) { r.date = r.today }, ""},
		{"future", func(r *editRules) { r.date = d("2026-12-05") }, blockFuture},
		{"before year", func(r *editRules) { r.date = d("2026-03-31") }, blockOutOfYear},
		{"closed year", func(r *editRules) { r.yearClosed = true }, blockYearClosed},
		{"closed day", func(r *editRules) { r.closedDay = true }, blockClosedDay},
		{"locked", func(r *editRules) { r.locked = true }, blockLocked},
		{"window edge", func(r *editRules) { r.date = d("2026-11-27") }, ""},
		{"past window", func(r *editRules) { r.date = d("2026-11-26") }, blockWindow},
		{"same-day only", func(r *editRules) { r.windowDays = 0 }, blockWindow},
		{"staff: no year", func(r *editRules) {
			r.yearStart, r.yearEnd = time.Time{}, time.Time{}
			r.date = d("2020-01-01")
			r.windowDays = 9999
		}, ""},
	}
	for _, c := range cases {
		r := base
		c.mod(&r)
		if got := r.block(); got != c.want {
			t.Errorf("%s: block = %q, want %q", c.name, got, c.want)
		}
	}
	if !hardBlock(blockFuture) || hardBlock(blockWindow) {
		t.Error("hardBlock")
	}
}

func TestFill(t *testing.T) {
	a, b, c, x := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	out, unknown, dup := fill([]uuid.UUID{a, b, c}, []mark{
		{id: b, status: "absent", remarks: "sick"}, {id: x, status: "late"}, {id: b, status: "late"},
	}, "present")
	if len(out) != 3 || out[0].status != "present" || out[1].status != "absent" || out[1].remarks != "sick" || out[2].status != "present" {
		t.Fatalf("out = %+v", out)
	}
	if len(unknown) != 1 || unknown[0] != 1 || len(dup) != 1 || dup[0] != 2 {
		t.Fatalf("unknown=%v dup=%v", unknown, dup)
	}
}

func TestMonthDays(t *testing.T) {
	days := monthDays(d("2026-04-01"), d("2026-04-10"), d("2027-03-31"))
	if len(days) != 21 || !days[0].Equal(d("2026-04-10")) || !days[20].Equal(d("2026-04-30")) {
		t.Fatalf("days = %d %v", len(days), days)
	}
	if len(monthDays(d("2026-02-01"), d("2026-01-01"), d("2026-12-31"))) != 28 {
		t.Fatal("february")
	}
}
