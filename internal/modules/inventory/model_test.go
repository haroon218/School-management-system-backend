package inventory

import (
	"testing"
	"time"
)

func TestMove(t *testing.T) {
	c := func(v int64) *int64 { return &v }
	s := stockState{}
	// Receive 10 at 100, then 10 at 200: average 150.
	s, v, _, err := move(s, 10000, c(100))
	if err != nil || v != 1000 || s.Value != 1000 {
		t.Fatalf("receive: %+v %d %v", s, v, err)
	}
	s, _, _, _ = move(s, 10000, c(200))
	if s.avgCost() != 150 || s.Value != 3000 {
		t.Fatalf("avg: %+v", s)
	}
	// Issue 3: 450 out at 150.
	s, v, uc, err := move(s, -3000, nil)
	if err != nil || v != -450 || uc != 150 || s.Milli != 17000 || s.Value != 2550 {
		t.Fatalf("issue: %+v %d %d %v", s, v, uc, err)
	}
	// A return without a cost comes back at the average.
	s, v, uc, _ = move(s, 1000, nil)
	if v != 150 || uc != 150 {
		t.Fatalf("return: %d %d", v, uc)
	}
	// Too much out is refused; taking everything takes all the value (no rounding residue).
	if _, _, _, err := move(s, -18001, nil); err != errInsufficient {
		t.Fatalf("insufficient: %v", err)
	}
	s, v, _, _ = move(stockState{Milli: 3000, Value: 100}, -3000, nil)
	if s.Value != 0 || s.Milli != 0 || v != -100 {
		t.Fatalf("empty: %+v %d", s, v)
	}
	// Fractions: 2.5 kg at 400/kg = 1000; 1.25 kg out = 500.
	s, _, _, _ = move(stockState{}, 2500, c(400))
	s, v, _, _ = move(s, -1250, nil)
	if v != -500 || s.Value != 500 {
		t.Fatalf("fractions: %+v %d", s, v)
	}
}

func TestQuantities(t *testing.T) {
	if !whole(3) || whole(2.5) || !whole(2.0000001) || milli(0.1+0.2) != 300 {
		t.Error("whole/milli")
	}
	l := 5.0
	if !low(5, &l) || low(5.001, &l) || low(0, nil) {
		t.Error("low")
	}
	if divRound(-5, 2) != -3 || divRound(5, 2) != 3 || divRound(4, 3) != 1 {
		t.Error("divRound")
	}
}

func TestReceivedStatus(t *testing.T) {
	cases := []struct {
		ordered, received []int64
		want              string
	}{
		{[]int64{5000, 2000}, []int64{0, 0}, POOrdered},
		{[]int64{5000, 2000}, []int64{5000, 0}, POPartial},
		{[]int64{5000, 2000}, []int64{1, 0}, POPartial},
		{[]int64{5000, 2000}, []int64{5000, 2000}, POReceived},
	}
	for _, c := range cases {
		if got := receivedStatus(c.ordered, c.received); got != c.want {
			t.Errorf("receivedStatus(%v, %v) = %s, want %s", c.ordered, c.received, got, c.want)
		}
	}
}

func TestLineAmount(t *testing.T) {
	if got := lineAmount(2000, 45000); got != 90000 {
		t.Errorf("2 × 450 = %d", got)
	}
	if got := lineAmount(1500, 333); got != 500 { // 499.5 rounds half away from zero
		t.Errorf("1.5 × 3.33 = %d", got)
	}
}

func TestDepreciation(t *testing.T) {
	// 100,000 over 3 months: 33,333 + 33,333 + 33,334.
	var sum int64
	for n := 0; n < 3; n++ {
		sum += monthlyCharge(100000, 3, n)
	}
	if monthlyCharge(100000, 3, 0) != 33333 || monthlyCharge(100000, 3, 2) != 33334 || sum != 100000 {
		t.Fatalf("charges: sum %d", sum)
	}
	if monthlyCharge(100000, 3, 3) != 0 {
		t.Fatal("past the life")
	}
	d := func(s string) time.Time { v, _ := time.Parse(time.DateOnly, s); return v }
	// Bought 15 Jan: charged from February; through April that's Feb, Mar, Apr.
	got := dueMonths(d("2026-01-15"), 12, 0, d("2026-04-30"), nil)
	if len(got) != 3 || !got[0].Equal(d("2026-02-01")) || !got[2].Equal(d("2026-04-01")) {
		t.Fatalf("due: %v", got)
	}
	// One done already; disposed in April stops before April.
	disposed := d("2026-04-10")
	got = dueMonths(d("2026-01-15"), 12, 1, d("2026-06-30"), &disposed)
	if len(got) != 1 || !got[0].Equal(d("2026-03-01")) {
		t.Fatalf("due after disposal: %v", got)
	}
	// End of life.
	if got := dueMonths(d("2026-01-15"), 2, 0, d("2027-01-01"), nil); len(got) != 2 {
		t.Fatalf("life: %v", got)
	}
}
