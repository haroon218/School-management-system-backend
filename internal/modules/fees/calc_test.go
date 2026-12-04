package fees

import (
	"testing"

	"github.com/google/uuid"
)

func TestCompute(t *testing.T) {
	tuition, transport, annual := uuid.New(), uuid.New(), uuid.New()
	lines := []ChargeLine{
		{FeeHeadID: tuition, GrossMinor: 500000},
		{FeeHeadID: transport, GrossMinor: 200000},
		{FeeHeadID: annual, GrossMinor: 99999},
	}
	pct := func(id uuid.UUID, h int64, heads ...uuid.UUID) CalcDiscount {
		return CalcDiscount{TypeID: id, PercentH: h, HeadIDs: heads}
	}
	merit, sib, waiver := uuid.New(), uuid.New(), uuid.New()
	stack := Policy{CapPercentH: 10000}

	cases := []struct {
		name      string
		discounts []CalcDiscount
		pol       Policy
		wantLines []int64 // discount per line
	}{
		{"no discounts", nil, stack, []int64{0, 0, 0}},
		{"10% all, rounding down", []CalcDiscount{pct(merit, 1000)}, stack, []int64{50000, 20000, 9999}},
		{"head scope", []CalcDiscount{pct(merit, 5000, tuition)}, stack, []int64{250000, 0, 0}},
		{"stack two", []CalcDiscount{pct(merit, 1000), pct(sib, 2000)}, stack, []int64{150000, 60000, 29998}},
		{"best only", []CalcDiscount{pct(merit, 1000), pct(sib, 2000)}, Policy{BestOnly: true}, []int64{100000, 40000, 19999}},
		{"stack capped at 25%", []CalcDiscount{pct(merit, 2000), pct(sib, 2000)}, Policy{CapPercentH: 2500}, []int64{125000, 50000, 24999}},
		{"fixed spread in order", []CalcDiscount{{TypeID: waiver, Fixed: true, AmountMinor: 600000}}, stack, []int64{500000, 100000, 0}},
		{"fixed scoped", []CalcDiscount{{TypeID: waiver, Fixed: true, AmountMinor: 600000, HeadIDs: []uuid.UUID{transport}}}, stack, []int64{0, 200000, 0}},
		{"type max cap", []CalcDiscount{{TypeID: merit, PercentH: 5000, MaxMinor: 300000}}, stack, []int64{250000, 50000, 0}},
		{"never above gross", []CalcDiscount{pct(merit, 8000), pct(sib, 8000)}, stack, []int64{500000, 200000, 99999}},
	}
	for _, c := range cases {
		res, tot := Compute(lines, c.discounts, c.pol)
		var sumD, sumN int64
		for i, r := range res {
			if r.DiscountMinor != c.wantLines[i] {
				t.Errorf("%s: line %d discount %d want %d", c.name, i, r.DiscountMinor, c.wantLines[i])
			}
			if r.NetMinor != r.GrossMinor-r.DiscountMinor || r.NetMinor < 0 {
				t.Errorf("%s: line %d net %d", c.name, i, r.NetMinor)
			}
			var b int64
			for _, x := range r.Breakdown {
				b += x.AmountMinor
			}
			if b != r.DiscountMinor {
				t.Errorf("%s: line %d breakdown %d ≠ discount %d", c.name, i, b, r.DiscountMinor)
			}
			sumD, sumN = sumD+r.DiscountMinor, sumN+r.NetMinor
		}
		if tot.GrossMinor != 799999 || tot.DiscountMinor != sumD || tot.NetMinor != sumN || tot.GrossMinor != sumD+sumN {
			t.Errorf("%s: totals %+v", c.name, tot)
		}
	}
}

func TestSiblingPercent(t *testing.T) {
	cfg := map[int]int64{2: 1000, 3: 1500}
	for n, want := range map[int]int64{1: 0, 2: 1000, 3: 1500, 5: 1500} {
		if got := siblingPercent(cfg, n); got != want {
			t.Errorf("child %d: %d want %d", n, got, want)
		}
	}
}
