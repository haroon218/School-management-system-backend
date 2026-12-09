package payroll

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func paidLines(t *testing.T, period string, segs []Segment, unpaid []LeaveSpan) []Line {
	t.Helper()
	s, ok := ComputeSlip(SlipInput{PeriodStart: d(period), Joining: d("2020-01-01"), Segments: segs, UnpaidLeave: unpaid})
	if !ok {
		t.Fatal("no slip")
	}
	return s.Lines
}

func TestArrearsBackdatedRevision(t *testing.T) {
	to := "2026-02-28"
	old := []Segment{segment("2024-01-01", nil, 10000000)}
	// Paid March on the old salary; a raise to 120,000 basic is dated back to 1 March.
	paid := paidLines(t, "2026-03-01", old, nil)
	now := []Segment{segment("2024-01-01", &to, 10000000), segment("2026-03-01", nil, 12000000)}
	earn, tax := MonthDue(d("2026-03-01"), d("2020-01-01"), nil, now)
	if earn != 17400000 { // 120,000 + 45 % HRA
		t.Fatalf("due %d", earn)
	}
	amt, _ := ArrearFor(paid, earn, tax, 0, 0)
	if amt != 2900000 {
		t.Fatalf("arrear %d", amt)
	}
	// Already settled on another run: nothing more.
	if amt, _ := ArrearFor(paid, earn, tax, 2900000, 0); amt != 0 {
		t.Fatalf("settled %d", amt)
	}
	// Unchanged salary: no arrears.
	e2, t2 := MonthDue(d("2026-03-01"), d("2020-01-01"), nil, old)
	if amt, _ := ArrearFor(paid, e2, t2, 0, 0); amt != 0 {
		t.Fatalf("unchanged %d", amt)
	}
}

func TestArrearsScaleWithDocking(t *testing.T) {
	old := []Segment{segment("2024-01-01", nil, 10000000)}
	// April has 30 days; 3 days unpaid leave dock 3/30 of the month.
	paid := paidLines(t, "2026-04-01", old, []LeaveSpan{{From: d("2026-04-06"), To: d("2026-04-08")}})
	to := "2026-03-31"
	now := []Segment{segment("2024-01-01", &to, 10000000), segment("2026-04-01", nil, 11000000)}
	earn, tax := MonthDue(d("2026-04-01"), d("2020-01-01"), nil, now)
	amt, _ := ArrearFor(paid, earn, tax, 0, 0)
	// Raise of 14,500 (10,000 + HRA) × 27/30 = 13,050.
	if amt != 1305000 {
		t.Fatalf("arrear %d", amt)
	}
}

func TestArrearsMidMonthAndLabels(t *testing.T) {
	old := []Segment{segment("2024-01-01", nil, 10000000)}
	paid := paidLines(t, "2026-03-01", old, nil)
	to := "2026-03-15"
	now := []Segment{segment("2024-01-01", &to, 10000000), segment("2026-03-16", nil, 13100000)}
	earn, tax := MonthDue(d("2026-03-01"), d("2020-01-01"), nil, now)
	amt, _ := ArrearFor(paid, earn, tax, 0, 0)
	// 31,000 basic raise + 45 % = 44,950 a month × 16/31 days = 23,200.
	if amt != 2320000 {
		t.Fatalf("arrear %d", amt)
	}
	ms := []MonthArrear{{Period: d("2026-05-01"), AmountMinor: 5}, {Period: d("2026-03-01"), AmountMinor: 7}}
	total, _, from, last := SumArrears(ms)
	if total != 12 || ArrearsLabel("Arrears", from, last) != "Arrears (March – May 2026)" {
		t.Fatalf("%d %s", total, ArrearsLabel("Arrears", from, last))
	}
	if ArrearsLabel("Arrears", from, from) != "Arrears (March 2026)" ||
		ArrearsLabel("Arrears", d("2025-12-01"), d("2026-01-01")) != "Arrears (December 2025 – January 2026)" {
		t.Fatal("labels")
	}
}

func TestArrearsTaxAndRecovery(t *testing.T) {
	var sl Slip
	sl.Lines = []Line{{ComponentID: b, Code: "BASIC", Kind: "earning", Taxable: true, AmountMinor: 100000}}
	sl.GrossMinor, sl.NetMinor = 100000, 100000
	sl.AddArrears(20000, "Arrears (March 2026)", true)
	if TaxableMinor(sl) != 120000 || sl.NetMinor != 120000 {
		t.Fatalf("taxable %d net %d", TaxableMinor(sl), sl.NetMinor)
	}
	// Arrears are not part of a scheme's base.
	basic, gross := SchemeBases(sl, map[uuid.UUID]bool{b: true})
	if basic != 100000 || gross != 100000 {
		t.Fatalf("bases %d %d", basic, gross)
	}
	ms := []MonthArrear{{Period: d("2026-03-01"), AmountMinor: -3000, TaxableMinor: -3000},
		{Period: d("2026-04-01"), AmountMinor: -5000, TaxableMinor: -2500}}
	got := RecoverySplit(ms, 6000)
	if len(got) != 2 || got[0].AmountMinor != -3000 || got[1].AmountMinor != -3000 || got[1].TaxableMinor != -1500 {
		t.Fatalf("%+v", got)
	}
}

func TestIncrementAmounts(t *testing.T) {
	lines := segment("2024-01-01", nil, 10000000).Lines
	fixed := map[uuid.UUID]bool{b: true, e: true}
	pct := IncrementRule{Mode: "percent", Target: "basic", RateBp: 1000, RoundTo: 100000}
	got := IncrementAmounts(pct, lines, fixed, b, map[string]int64{"x": 1})
	if got[b.String()] != 11000000 || got["x"] != 1 || len(got) != 2 {
		t.Fatalf("%v", got)
	}
	// 7.5 % of 100,000 = 7,500 → rounded to the nearest 1,000.00 → 108,000.
	odd := IncrementRule{Mode: "percent", Target: "basic", RateBp: 750, RoundTo: 100000}
	if v := IncrementAmounts(odd, lines, fixed, b, nil)[b.String()]; v != 10800000 {
		t.Fatalf("rounded %d", v)
	}
	add := IncrementRule{Mode: "fixed", Target: "basic", Amount: 500000}
	if v := IncrementAmounts(add, lines, fixed, b, nil)[b.String()]; v != 10500000 {
		t.Fatalf("fixed %d", v)
	}
	// "earnings" raises every fixed earning (here only basic; HRA is a percentage, EOBI a deduction).
	all := IncrementRule{Mode: "percent", Target: "earnings", RateBp: 1000}
	got = IncrementAmounts(all, lines, fixed, b, nil)
	if len(got) != 1 || got[b.String()] != 11000000 {
		t.Fatalf("%v", got)
	}
	cut := IncrementRule{Mode: "fixed", Target: "basic", Amount: -20000000}
	if v := IncrementAmounts(cut, lines, fixed, b, nil)[b.String()]; v != 0 {
		t.Fatalf("floor %d", v)
	}
	_ = time.Now
}
