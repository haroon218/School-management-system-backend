package reports

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
)

func TestNewWindow(t *testing.T) {
	// 2026-12-31 21:30 UTC is already 2027-01-01 in Karachi (UTC+5).
	w := newWindow(time.Date(2026, 12, 31, 21, 30, 0, 0, time.UTC), "Asia/Karachi")
	if w.today.Format(time.DateOnly) != "2027-01-01" || w.monthStart.Format(time.DateOnly) != "2027-01-01" ||
		w.lastMonth.Format(time.DateOnly) != "2026-12-01" || w.nextMonth.Format(time.DateOnly) != "2027-02-01" {
		t.Fatalf("dates: %+v", w)
	}
	if !w.dayStart.Equal(time.Date(2026, 12, 31, 19, 0, 0, 0, time.UTC)) || w.dayEnd.Sub(w.dayStart) != 24*time.Hour {
		t.Fatalf("day: %s %s", w.dayStart, w.dayEnd)
	}
	if u := newWindow(time.Date(2026, 5, 2, 3, 0, 0, 0, time.UTC), "Not/AZone"); u.today.Format(time.DateOnly) != "2026-05-02" {
		t.Fatalf("fallback: %s", u.today)
	}
}

func TestScope(t *testing.T) {
	b1, b2 := uuid.New(), uuid.New()
	all := &auth.Principal{}
	scoped := &auth.Principal{BranchIDs: []uuid.UUID{b1}}
	if got, _ := scope(all, nil); got != nil {
		t.Fatalf("all: %v", got)
	}
	if got, _ := scope(scoped, nil); len(got) != 1 || got[0] != b1 {
		t.Fatalf("scoped: %v", got)
	}
	if _, err := scope(scoped, &b2); err == nil {
		t.Fatal("other branch must be refused")
	}
	if got, _ := scope(all, &b2); len(got) != 1 || got[0] != b2 {
		t.Fatalf("pick: %v", got)
	}
}

func TestTeacherPending(t *testing.T) {
	d := TeacherDashboard{
		SchoolOpen: true,
		Registers:  []Register{{Taken: false}, {Taken: true}},
		MarkSheets: []MarkSheet{{}, {}},
		Homework:   []HomeworkToCheck{{}},
	}
	if got := pending(d); got != 4 {
		t.Fatalf("open day: %d", got)
	}
	d.SchoolOpen = false // registers aren't chased on a day off
	if got := pending(d); got != 3 {
		t.Fatalf("day off: %d", got)
	}
}
