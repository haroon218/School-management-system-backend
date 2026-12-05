package transport

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestNormalize(t *testing.T) {
	if got := normalizeReg("  lea  1234 "); got != "LEA 1234" {
		t.Errorf("reg: %q", got)
	}
	if got := normalizeName(" Route   A "); got != "Route A" {
		t.Errorf("name: %q", got)
	}
}

func TestValidClock(t *testing.T) {
	for s, want := range map[string]bool{"07:15": true, "23:59": true, "7:15": false, "24:00": false, "07:60": false, "x": false} {
		if validClock(s) != want {
			t.Errorf("validClock(%q) != %v", s, want)
		}
	}
}

func TestExpiryState(t *testing.T) {
	today := time.Date(2026, 3, 10, 0, 0, 0, 0, time.UTC)
	d := func(days int) *Date { return &Date{today.AddDate(0, 0, days)} }
	cases := []struct {
		d    *Date
		want string
	}{{nil, ""}, {d(-1), "expired"}, {d(0), "due"}, {d(30), "due"}, {d(31), "ok"}}
	for _, c := range cases {
		if got := expiryState(c.d, today, 30); got != c.want {
			t.Errorf("expiryState(%v) = %q, want %q", c.d, got, c.want)
		}
	}
	a := alertOf("vehicle", uuid.New(), "LEA 1", "fitness", d(-3), today)
	if !a.Expired || a.DaysLeft != -3 {
		t.Errorf("alert: %+v", a)
	}
}

func TestStopCheck(t *testing.T) {
	lat, bad := 31.5, "7:5"
	if (stopRequest{Lat: &lat}).check() == nil {
		t.Error("lat without lng")
	}
	if (stopRequest{PickupTime: &bad}).check() == nil {
		t.Error("bad time")
	}
	ok := "07:05"
	if err := (stopRequest{Lat: &lat, Lng: &lat, PickupTime: &ok}).check(); err != nil {
		t.Error(err)
	}
}

func TestSameIDs(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	if !sameIDs([]uuid.UUID{a, b}, []uuid.UUID{b, a}) || sameIDs([]uuid.UUID{a, b}, []uuid.UUID{a, c}) || sameIDs([]uuid.UUID{a}, []uuid.UUID{a, a}) {
		t.Error("sameIDs")
	}
}
