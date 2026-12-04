package school

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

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

func TestFormatNumber(t *testing.T) {
	cases := map[string]string{
		formatNumber("INV-", 42, 5):  "INV-00042",
		formatNumber("", 7, 1):       "7",
		formatNumber("A", 123456, 3): "A123456",
	}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
	if !validKind("invoice") || validKind("bogus") {
		t.Error("validKind")
	}
}

func TestBranchLimit(t *testing.T) {
	for in, want := range map[string]int{`{"branches":1}`: 1, `{"branches":-1}`: -1, `{}`: -1, `nope`: -1} {
		if got := branchLimit(json.RawMessage(in)); got != want {
			t.Errorf("%s → %d want %d", in, got, want)
		}
	}
}

func TestCanAccess(t *testing.T) {
	b1, b2 := uuid.New(), uuid.New()
	wide := &auth.Principal{}
	scoped := &auth.Principal{BranchIDs: []uuid.UUID{b1}}
	if !canAccess(wide, nil) || !canAccess(wide, &b2) {
		t.Error("tenant-wide principal should access everything")
	}
	if canAccess(scoped, nil) || canAccess(scoped, &b2) || !canAccess(scoped, &b1) {
		t.Error("branch-scoped principal: own branch only, no tenant-wide records")
	}
	if scopeIDs(wide) != nil || len(scopeIDs(scoped)) != 1 {
		t.Error("scopeIDs")
	}
}

func TestSettingsRegistry(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range settingsRegistry {
		if seen[d.Key] {
			t.Fatalf("duplicate key %s", d.Key)
		}
		seen[d.Key] = true
		if !d.validate(marshalJSON(d.Default)) {
			t.Errorf("%s: default fails its own validator", d.Key)
		}
	}
	def, _ := lookupSetting("attendance.mode")
	if def.validate(json.RawMessage(`"weekly"`)) || def.validate(json.RawMessage(`1`)) {
		t.Error("attendance.mode accepts invalid values")
	}
	if _, ok := lookupSetting("nope"); ok {
		t.Error("unknown key found")
	}
}

func TestEffectiveSettings(t *testing.T) {
	b := uuid.New()
	other := uuid.New()
	rows := []sqlc.ListSettingsRow{
		{Key: "attendance.mode", Value: []byte(`"period"`)},
		{BranchID: &b, Key: "attendance.mode", Value: []byte(`"daily"`)},
		{BranchID: &other, Key: "fees.invoice_due_day", Value: []byte(`5`)},
		{BranchID: &b, Key: "school.week_start", Value: []byte(`"sunday"`)}, // not branch-level → ignored
	}
	get := func(list []SettingResponse, key string) SettingResponse {
		for _, s := range list {
			if s.Key == key {
				return s
			}
		}
		t.Fatalf("missing %s", key)
		return SettingResponse{}
	}
	school := effectiveSettings(rows, nil)
	if s := get(school, "attendance.mode"); s.Source != "school" || string(s.Value) != `"period"` {
		t.Errorf("school scope: %+v", s)
	}
	branch := effectiveSettings(rows, &b)
	if s := get(branch, "attendance.mode"); s.Source != "branch" || string(s.Value) != `"daily"` {
		t.Errorf("branch override: %+v", s)
	}
	if s := get(branch, "fees.invoice_due_day"); s.Source != "default" {
		t.Errorf("other branch leaked: %+v", s)
	}
	if s := get(branch, "school.week_start"); s.Source != "default" {
		t.Errorf("school-level key overridden per branch: %+v", s)
	}
}

func TestClosedDays(t *testing.T) {
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	// 2026-12-20 is a Sunday.
	got := closedDays(d("2026-12-19"), d("2026-12-27"), []int16{0}, []closure{
		{start: d("2026-12-25"), end: d("2026-12-26"), title: "Winter break"},
	})
	want := map[string]string{"2026-12-20": "weekly_off", "2026-12-25": "Winter break", "2026-12-26": "Winter break", "2026-12-27": "weekly_off"}
	if len(got) != len(want) {
		t.Fatalf("got %d closed days: %+v", len(got), got)
	}
	for _, c := range got {
		if want[c.Date.Format(time.DateOnly)] != c.Reason {
			t.Errorf("%s: %s", c.Date.Format(time.DateOnly), c.Reason)
		}
	}
	if normCode(" sr teacher-1 ") != "SR_TEACHER_1" {
		t.Error("normCode")
	}
}

func TestLateFeePolicyValidator(t *testing.T) {
	for raw, want := range map[string]bool{
		`{"enabled":false,"grace_days":0,"type":"fixed","amount_minor":0}`:                           true,
		`{"enabled":true,"grace_days":3,"type":"per_day","amount_minor":100,"max_amount_minor":500}`: true,
		`{"enabled":true,"type":"percentage","percent":2.5}`:                                         true,
		`{"enabled":true,"type":"percentage","percent":150}`:                                         false,
		`{"enabled":true,"type":"weekly"}`:                                                           false,
		`{"type":"fixed"}`:                                                                           false,
		`{"enabled":true,"type":"fixed","amount_minor":-1}`:                                          false,
		`{"enabled":true,"type":"fixed","colour":"red"}`:                                             false,
	} {
		if got := isLateFeePolicy([]byte(raw)); got != want {
			t.Errorf("%s: got %v", raw, got)
		}
	}
}
