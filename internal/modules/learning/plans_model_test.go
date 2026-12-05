package learning

import (
	"testing"

	"github.com/google/uuid"
)

func TestBuildSyllabus(t *testing.T) {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	p16 := func(v int16) *int16 { return &v }
	u1, u2, u3 := id(), id(), id()
	rows := []unitRow{
		{ID: u1, Title: "Numbers", PlannedPeriods: nil},
		{ID: u2, Title: "Shapes", PlannedPeriods: p16(5), PlannedCount: 1},
		{ID: u3, Title: "Measures", PlannedPeriods: p16(2), DonePeriods: 1}, // a unit with topics, taught directly too
		{ID: id(), ParentID: &u1, Title: "Counting", PlannedPeriods: p16(4), DonePeriods: 2, LastDone: "2026-11-01"},
		{ID: id(), ParentID: &u1, Title: "Place value", PlannedPeriods: p16(3), DonePeriods: 1},
		{ID: id(), ParentID: &u3, Title: "Length", PlannedPeriods: p16(9)},
		{ID: id(), ParentID: &uuid.Nil, Title: "Orphan"},
	}
	units, topics, covered, planned, done := buildSyllabus(rows, true)
	if len(units) != 3 || len(units[0].Topics) != 2 || len(units[2].Topics) != 1 {
		t.Fatalf("tree: %+v", units)
	}
	// Topics: Counting, Place value, Shapes (a unit without topics), Length.
	if topics != 4 || covered != 2 || planned != 7+5+2 || done != 4 {
		t.Fatalf("totals: topics=%d covered=%d planned=%d done=%d", topics, covered, planned, done)
	}
	if units[0].Status != UnitCovered || units[1].Status != UnitPlanned || units[2].Status != UnitInProgress ||
		units[2].Topics[0].Status != UnitNotStarted {
		t.Fatalf("status: %s %s %s %s", units[0].Status, units[1].Status, units[2].Status, units[2].Topics[0].Status)
	}
	if units[0].Topics[0].LastDone == nil || *units[0].Topics[0].LastDone != "2026-11-01" || units[0].PlannedPeriods != nil {
		t.Fatalf("fields: %+v", units[0])
	}

	units, _, covered, _, _ = buildSyllabus(rows, false)
	if covered != 0 || units[0].Status != "" {
		t.Fatalf("without a section there is no coverage")
	}
	if units, topics, _, _, _ := buildSyllabus(nil, true); units == nil || topics != 0 {
		t.Fatalf("empty syllabus")
	}
}

func TestSameIDs(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	cases := []struct {
		want, got []uuid.UUID
		ok        bool
	}{
		{[]uuid.UUID{a, b}, []uuid.UUID{b, a}, true},
		{[]uuid.UUID{a, b}, []uuid.UUID{a, a}, false},
		{[]uuid.UUID{a, b}, []uuid.UUID{a}, false},
		{[]uuid.UUID{a, b}, []uuid.UUID{a, c}, false},
		{nil, nil, true},
	}
	for i, tc := range cases {
		if sameIDs(tc.want, tc.got) != tc.ok {
			t.Errorf("case %d", i)
		}
	}
	if percent(1, 3) != 33 || percent(0, 0) != 0 || percent(3, 3) != 100 {
		t.Errorf("percent")
	}
}
