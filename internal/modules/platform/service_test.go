package platform

import (
	"testing"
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
