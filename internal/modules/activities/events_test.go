package activities

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestCanAnswer(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	cases := []struct {
		requires bool
		status   string
		starts   time.Time
		want     bool
	}{
		{true, "planned", later, true},
		{false, "planned", later, false},
		{true, "completed", later, false},
		{true, "planned", earlier, false},
	}
	for i, c := range cases {
		if got := canAnswer(c.requires, c.status, c.starts, now); got != c.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestCanManageEvent(t *testing.T) {
	me := uuid.New()
	other := uuid.New()
	organiser := &auth.Principal{UserID: me, Perms: rbac.NewSet(permMembers)}
	if !canManageEvent(organiser, Event{organiserUserID: &me}) {
		t.Error("organiser with members permission")
	}
	if canManageEvent(organiser, Event{organiserUserID: &other}) {
		t.Error("someone else's event")
	}
	if !canManageEvent(&auth.Principal{Perms: rbac.NewSet(permEvents)}, Event{}) {
		t.Error("event manager")
	}
}
