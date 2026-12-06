package attendance

import (
	"testing"
	"time"
)

func TestParseMonth(t *testing.T) {
	today := time.Date(2026, 3, 17, 0, 0, 0, 0, time.UTC)
	if m, err := ParseMonth("", today); err != nil || !m.Equal(time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("default: %v %v", m, err)
	}
	if m, err := ParseMonth("2025-12", today); err != nil || m.Month() != time.December || m.Day() != 1 {
		t.Fatalf("given: %v %v", m, err)
	}
	for _, bad := range []string{"March", "2025-13", "2025-1-01"} {
		if _, err := ParseMonth(bad, today); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
