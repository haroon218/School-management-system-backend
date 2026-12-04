package fees

import (
	"encoding/json"
	"testing"
)

func TestParsePercent(t *testing.T) {
	for in, want := range map[string]int64{"25": 2500, "33.33": 3333, "33.3": 3330, "100": 10000, "0.01": 1} {
		if got, ok := parsePercent(json.Number(in)); !ok || got != want {
			t.Errorf("parsePercent(%s) = %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"0", "100.01", "1.234", "-5", "1e2", "abc"} {
		if _, ok := parsePercent(json.Number(in)); ok {
			t.Errorf("parsePercent(%s) accepted", in)
		}
	}
	for h, want := range map[int64]string{2500: "25", 3333: "33.33", 3330: "33.3", 5: "0.05"} {
		if got := percentNumber(h); string(got) != want {
			t.Errorf("percentNumber(%d) = %s", h, got)
		}
	}
}

func TestSplitAddsUp(t *testing.T) {
	parts := split(100000, []int64{3333, 3333, 3334})
	if parts[0] != 33330 || parts[1] != 33330 || parts[2] != 33340 {
		t.Fatalf("split: %v", parts)
	}
	parts = split(1001, []int64{5000, 5000})
	if parts[0]+parts[1] != 1001 || parts[0] != 500 {
		t.Fatalf("odd split: %v", parts)
	}
}

func TestTimesPerYear(t *testing.T) {
	cases := []struct {
		freq   string
		months []int16
		terms  int32
		want   int
	}{
		{"monthly", nil, 3, 12}, {"monthly", []int16{4, 5, 6}, 3, 3}, {"quarterly", nil, 0, 4},
		{"term", nil, 3, 3}, {"term", nil, 0, 1}, {"yearly", nil, 0, 1}, {"one_time", nil, 0, 1},
	}
	for _, c := range cases {
		if got := timesPerYear(c.freq, c.months, c.terms); got != c.want {
			t.Errorf("%s %v %d: %d", c.freq, c.months, c.terms, got)
		}
	}
}
