package clock

import (
	"testing"
	"time"
)

func TestDateIn(t *testing.T) {
	// 21:30 UTC on 30 April is already 1 May in Karachi (UTC+5) and still 30 April in New York.
	at := time.Date(2026, 4, 30, 21, 30, 0, 0, time.UTC)
	cases := map[string]string{
		"Asia/Karachi":     "2026-05-01",
		"America/New_York": "2026-04-30",
		"":                 "2026-04-30",
		"Mars/Base":        "2026-04-30",
	}
	for tz, want := range cases {
		got := DateIn(at, tz)
		if got.Format(time.DateOnly) != want || got.Location() != time.UTC || got.Hour() != 0 {
			t.Errorf("DateIn(%q) = %v, want %s at UTC midnight", tz, got, want)
		}
	}
}
