package fees

import (
	"slices"

	"github.com/google/uuid"
)

// The invoice calculation engine is pure (no DB) so it can be tested exhaustively. Money is int64 minor units;
// percentages are int64 hundredths (1250 = 12.5 %). Rounding is always down per line, so a discount never
// exceeds what the percentages say; fixed amounts are allocated line by line in order.

// ChargeLine is one fee to bill before discounts.
type ChargeLine struct {
	FeeHeadID   uuid.UUID
	Description string
	GrossMinor  int64
}

// AppliedDiscount is one discount's share of a line.
type AppliedDiscount struct {
	DiscountTypeID uuid.UUID `json:"discount_type_id"`
	Name           string    `json:"name"`
	AmountMinor    int64     `json:"amount_minor"`
}

// CalcDiscount is a discount to apply (from a student grant or a rule).
type CalcDiscount struct {
	TypeID      uuid.UUID
	Name        string
	Fixed       bool
	PercentH    int64       // percentage discounts
	AmountMinor int64       // fixed discounts: total for the invoice
	HeadIDs     []uuid.UUID // empty = all heads
	MaxMinor    int64       // cap on this discount for the invoice; 0 = none
}

// Policy is the tenant's stacking setting.
type Policy struct {
	BestOnly    bool  // apply only the largest discount per line
	CapPercentH int64 // stacking: total discount ≤ this share of a line's gross (10000 = 100 %)
}

// LineResult is a billed line.
type LineResult struct {
	ChargeLine
	DiscountMinor int64
	NetMinor      int64
	Breakdown     []AppliedDiscount
}

// Totals of an invoice.
type Totals struct {
	GrossMinor, DiscountMinor, NetMinor int64
}

// Compute applies discounts to lines under the policy.
func Compute(lines []ChargeLine, discounts []CalcDiscount, pol Policy) ([]LineResult, Totals) {
	// amounts[d][l] = what discount d would take off line l on its own.
	amounts := make([][]int64, len(discounts))
	for d, disc := range discounts {
		amounts[d] = make([]int64, len(lines))
		remaining := disc.AmountMinor
		for l, ln := range lines {
			if ln.GrossMinor <= 0 || (len(disc.HeadIDs) > 0 && !slices.Contains(disc.HeadIDs, ln.FeeHeadID)) {
				continue
			}
			if disc.Fixed {
				a := min(remaining, ln.GrossMinor)
				amounts[d][l], remaining = a, remaining-a
			} else {
				amounts[d][l] = ln.GrossMinor * disc.PercentH / 10000
			}
		}
		if disc.MaxMinor > 0 { // per-discount cap, consumed in line order
			left := disc.MaxMinor
			for l := range amounts[d] {
				amounts[d][l] = min(amounts[d][l], left)
				left -= amounts[d][l]
			}
		}
	}

	out := make([]LineResult, len(lines))
	var t Totals
	for l, ln := range lines {
		r := LineResult{ChargeLine: ln, Breakdown: []AppliedDiscount{}}
		if pol.BestOnly {
			best := -1
			for d := range discounts {
				if amounts[d][l] > 0 && (best < 0 || amounts[d][l] > amounts[best][l]) {
					best = d
				}
			}
			if best >= 0 {
				r.Breakdown = append(r.Breakdown, AppliedDiscount{discounts[best].TypeID, discounts[best].Name, amounts[best][l]})
			}
		} else {
			limit := ln.GrossMinor * min(max(pol.CapPercentH, 0), 10000) / 10000
			for d := range discounts {
				a := min(amounts[d][l], limit)
				if a > 0 {
					r.Breakdown = append(r.Breakdown, AppliedDiscount{discounts[d].TypeID, discounts[d].Name, a})
					limit -= a
				}
			}
		}
		for _, b := range r.Breakdown {
			r.DiscountMinor += b.AmountMinor
		}
		r.DiscountMinor = min(r.DiscountMinor, max(ln.GrossMinor, 0))
		r.NetMinor = ln.GrossMinor - r.DiscountMinor
		t.GrossMinor += ln.GrossMinor
		t.DiscountMinor += r.DiscountMinor
		t.NetMinor += r.NetMinor
		out[l] = r
	}
	return out, t
}

// siblingPercent returns the % (hundredths) for the n-th child: the highest configured ordinal ≤ n.
func siblingPercent(cfg map[int]int64, n int) int64 {
	best, pct := 0, int64(0)
	for k, v := range cfg {
		if k <= n && k > best {
			best, pct = k, v
		}
	}
	return pct
}
