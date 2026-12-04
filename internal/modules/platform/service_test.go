package platform

import (
	"testing"
	"time"
)

func TestSlugRules(t *testing.T) {
	valid := []string{"abc", "green-valley", "school-123", "a1b"}
	invalid := []string{"ab", "-abc", "abc-", "Green", "has space", "under_score", "a" + string(make([]byte, 40))}
	for _, s := range valid {
		if !slugPattern.MatchString(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	for _, s := range invalid {
		if slugPattern.MatchString(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
	if !reservedSlugs["admin"] || !reservedSlugs["api"] {
		t.Error("admin/api must be reserved")
	}
}

func TestDefaultAcademicYear(t *testing.T) {
	tests := []struct {
		now        time.Time
		name       string
		start, end string
	}{
		{time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC), "2026-27", "2026-12-01", "2027-11-30"},
		{time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC), "2026", "2026-01-01", "2026-12-31"},
		{time.Date(2027, 4, 30, 0, 0, 0, 0, time.UTC), "2027-28", "2027-04-01", "2028-03-31"},
	}
	for _, tt := range tests {
		name, start, end := defaultAcademicYear(tt.now)
		if name != tt.name || start.Format(time.DateOnly) != tt.start || end.Format(time.DateOnly) != tt.end {
			t.Errorf("%v → %s %s..%s, want %s %s..%s", tt.now, name, start.Format(time.DateOnly), end.Format(time.DateOnly), tt.name, tt.start, tt.end)
		}
	}
}
