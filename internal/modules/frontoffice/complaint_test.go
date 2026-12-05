package frontoffice

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestCanMove(t *testing.T) {
	cases := []struct {
		from, to string
		want     error
	}{
		{statusOpen, statusInProgress, nil},
		{statusOpen, statusResolved, nil},
		{statusOpen, statusClosed, nil},
		{statusInProgress, statusResolved, nil},
		{statusInProgress, statusOpen, errBadTransition},
		{statusResolved, statusInProgress, nil},
		{statusResolved, statusClosed, nil},
		{statusResolved, statusResolved, errSameStatus},
		{statusClosed, statusInProgress, errComplaintClosed},
	}
	for _, c := range cases {
		if got := canMove(c.from, c.to); !errors.Is(got, c.want) && got != c.want {
			t.Errorf("%s → %s: got %v, want %v", c.from, c.to, got, c.want)
		}
	}
}

func TestStatusFields(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	earlier := now.Add(-time.Hour)
	r := sqlc.CmListRow{ID: uuid.New(), Status: statusInProgress}

	res := statusFields(r, statusResolved, "Refunded the fee", now)
	if res.Resolution == nil || *res.Resolution != "Refunded the fee" || res.ResolvedAt == nil || !res.ResolvedAt.Equal(now) {
		t.Fatalf("resolve: %+v", res)
	}

	r.Status, r.Resolution, r.ResolvedAt = statusResolved, "Refunded the fee", &earlier
	reopen := statusFields(r, statusInProgress, "", now)
	if reopen.ResolvedAt != nil || reopen.Resolution == nil || *reopen.Resolution != "Refunded the fee" {
		t.Fatalf("reopen keeps the old resolution text but clears the time: %+v", reopen)
	}

	closed := statusFields(r, statusClosed, "", now)
	if closed.ClosedAt == nil || closed.ResolvedAt == nil {
		t.Fatalf("close keeps resolved_at and stamps closed_at: %+v", closed)
	}
}

func TestForFamilyHidesStaffDetails(t *testing.T) {
	id := uuid.New()
	c := forFamily(Complaint{AssignedTo: &id, AssignedName: "Amina", RaisedByPhone: "0300", Subject: "Bus late"})
	if c.AssignedTo != nil || c.AssignedName != "" || c.RaisedByPhone != "" || c.Subject != "Bus late" {
		t.Fatalf("%+v", c)
	}
}
