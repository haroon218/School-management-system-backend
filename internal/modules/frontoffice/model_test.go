package frontoffice

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPickupDecision(t *testing.T) {
	mom, uncle, stranger := uuid.New(), uuid.New(), uuid.New()
	list := []Pickup{{GuardianID: mom, Name: "Amna", CanPickup: true}, {GuardianID: uncle, Name: "Tariq", CanPickup: false}}

	p, ok, err := pickupDecision(list, &mom)
	if err != nil || !ok || p.Name != "Amna" {
		t.Fatalf("mother: %v %v %v", p, ok, err)
	}
	if p, ok, err = pickupDecision(list, &uncle); err != nil || ok || p.Name != "Tariq" {
		t.Fatalf("uncle not allowed: %v %v %v", p, ok, err)
	}
	if p, ok, err = pickupDecision(list, nil); err != nil || ok || p != nil {
		t.Fatalf("someone else: %v %v %v", p, ok, err)
	}
	if _, _, err = pickupDecision(list, &stranger); !errors.Is(err, errNotGuardian) {
		t.Fatalf("not linked: %v", err)
	}
}

func TestDayBounds(t *testing.T) {
	loc, _ := time.LoadLocation("Asia/Karachi")
	from, to := dayBounds(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), loc)
	if from.UTC().Format(time.RFC3339) != "2026-12-04T19:00:00Z" || to.Sub(from) != 24*time.Hour {
		t.Fatalf("bounds: %v %v", from.UTC(), to.UTC())
	}
}
