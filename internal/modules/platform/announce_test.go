package platform

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/rbac"
)

func TestAnnState(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	later, earlier := now.Add(time.Hour), now.Add(-time.Hour)
	cases := []struct {
		starts         time.Time
		ends, archived *time.Time
		want           string
	}{
		{later, nil, nil, AnnScheduled},
		{earlier, nil, nil, AnnLive},
		{earlier, &later, nil, AnnLive},
		{earlier.Add(-time.Hour), &earlier, nil, AnnEnded},
		{earlier, nil, &earlier, AnnArchived},
	}
	for i, c := range cases {
		if got := annState(now, c.starts, c.ends, c.archived); got != c.want {
			t.Errorf("%d: %s, want %s", i, got, c.want)
		}
	}
}

func TestAudiences(t *testing.T) {
	school := uuid.New()
	p := func(typ string, perms ...rbac.Permission) *auth.Principal {
		return &auth.Principal{TenantID: school, UserType: typ, Perms: rbac.NewSet(perms...)}
	}
	if got := audiences(p("owner")); !slices.Equal(got, []string{"staff", "admins"}) {
		t.Fatalf("owner: %v", got)
	}
	if got := audiences(p("staff", "school.subscription.view")); len(got) != 2 {
		t.Fatalf("principal: %v", got)
	}
	if got := audiences(p("staff")); !slices.Equal(got, []string{"staff"}) {
		t.Fatalf("teacher: %v", got)
	}
	if audiences(p("guardian")) != nil || audiences(&auth.Principal{UserType: "platform_admin"}) != nil {
		t.Fatal("families and the console see none")
	}
}
