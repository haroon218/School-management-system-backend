package activities

import "testing"

func TestCleanSchedule(t *testing.T) {
	got, err := cleanSchedule([]Slot{{Weekday: 3, Start: "15:00", End: "16:00"}, {Weekday: 1, Start: "14:00", End: "15:00"}})
	if err != nil || len(got) != 2 || got[0].Weekday != 1 {
		t.Fatalf("sorted: %v %v", got, err)
	}
	bad := [][]Slot{
		{{Weekday: 8, Start: "15:00", End: "16:00"}},
		{{Weekday: 1, Start: "3pm", End: "16:00"}},
		{{Weekday: 1, Start: "16:00", End: "15:00"}},
		{{Weekday: 2, Start: "15:00", End: "16:00"}, {Weekday: 2, Start: "15:30", End: "17:00"}},
	}
	for i, b := range bad {
		if _, err := cleanSchedule(b); err == nil {
			t.Fatalf("case %d accepted", i)
		}
	}
	if got, err := cleanSchedule(nil); err != nil || len(got) != 0 {
		t.Fatalf("empty: %v %v", got, err)
	}
}

func TestParseSchedule(t *testing.T) {
	if got := parseSchedule([]byte(`[{"weekday":5,"start":"10:00","end":"11:00"}]`)); len(got) != 1 || got[0].Weekday != 5 {
		t.Fatalf("got %v", got)
	}
	if got := parseSchedule(nil); got == nil || len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
}
