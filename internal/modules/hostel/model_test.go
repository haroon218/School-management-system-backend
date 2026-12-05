package hostel

import "testing"

func TestFits(t *testing.T) {
	for _, c := range []struct {
		hostel, gender string
		want           bool
	}{
		{"boys", "male", true}, {"boys", "female", false}, {"girls", "female", true}, {"girls", "other", false},
		{"mixed", "other", true}, {"staff", "male", false},
	} {
		if got := fits(c.hostel, c.gender); got != c.want {
			t.Errorf("fits(%s, %s) = %v", c.hostel, c.gender, got)
		}
	}
}

func TestFreeBed(t *testing.T) {
	if got := freeBed(3, nil); got != 1 {
		t.Errorf("empty room: %d", got)
	}
	if got := freeBed(3, []int16{1, 3}); got != 2 {
		t.Errorf("gap: %d", got)
	}
	if got := freeBed(2, []int16{2, 1}); got != 0 {
		t.Errorf("full: %d", got)
	}
}
