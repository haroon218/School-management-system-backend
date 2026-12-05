package payroll

import (
	"testing"
	"time"
)

func p64(v int64) *int64 { return &v }

// A Pakistan-style salaried table (in rupees × 100).
var testSlabs = []Slab{
	{FromMinor: 0, ToMinor: p64(600_000_00)},
	{FromMinor: 600_000_00, ToMinor: p64(1_200_000_00), RateBp: 500},
	{FromMinor: 1_200_000_00, ToMinor: p64(2_200_000_00), FixedMinor: 30_000_00, RateBp: 1500},
	{FromMinor: 2_200_000_00, FixedMinor: 180_000_00, RateBp: 2500},
}

func TestAnnualTax(t *testing.T) {
	cases := []struct{ income, want int64 }{
		{0, 0}, {500_000_00, 0}, {600_000_00, 0}, {900_000_00, 15_000_00},
		{1_200_000_00, 30_000_00}, {1_800_000_00, 120_000_00}, {3_000_000_00, 380_000_00},
	}
	for _, c := range cases {
		if got := AnnualTax(testSlabs, c.income); got != c.want {
			t.Errorf("AnnualTax(%d) = %d, want %d", c.income, got, c.want)
		}
	}
	if got := AnnualTax(nil, 1_000_000_00); got != 0 {
		t.Errorf("no slabs = %d", got)
	}
	// 150,000 a month → 1.8m a year → 120,000 tax → 10,000 a month.
	if got := MonthlyTax(testSlabs, 150_000_00); got != 10_000_00 {
		t.Errorf("MonthlyTax = %d", got)
	}
}

func TestValidateSlabs(t *testing.T) {
	if i, msg := ValidateSlabs(testSlabs); i != -1 {
		t.Fatalf("valid table rejected: %d %s", i, msg)
	}
	bad := [][]Slab{
		{{FromMinor: 1}},
		{{FromMinor: 0, ToMinor: p64(10)}, {FromMinor: 11}},
		{{FromMinor: 0}, {FromMinor: 10}},
		{{FromMinor: 0, ToMinor: p64(10)}},
		{{FromMinor: 0, RateBp: 10001}},
	}
	for n, b := range bad {
		if i, _ := ValidateSlabs(b); i == -1 {
			t.Errorf("case %d accepted", n)
		}
	}
}

func TestTaxableAndDeduct(t *testing.T) {
	sl := Slip{GrossMinor: 100_000, NetMinor: 80_000, DeductionsMinor: 20_000, Lines: []Line{
		{Code: "BASIC", Kind: "earning", Taxable: true, AmountMinor: 60_000},
		{Code: "MED", Kind: "earning", AmountMinor: 40_000},
		{Code: CodeAbsence, Kind: "deduction", AmountMinor: 10_000},
		{Code: "PF", Kind: "deduction", AmountMinor: 10_000},
	}}
	if got := TaxableMinor(sl); got != 54_000 {
		t.Errorf("TaxableMinor = %d", got)
	}
	if got := sl.Deduct(CodeLoan, "Loan", 70_000); got != 70_000 || sl.NetMinor != 10_000 || sl.DeductionsMinor != 90_000 {
		t.Errorf("Deduct = %d net %d", got, sl.NetMinor)
	}
	if got := sl.Deduct(CodeAdvance, "Advance", 25_000); got != 10_000 || sl.NetMinor != 0 {
		t.Errorf("capped Deduct = %d net %d", got, sl.NetMinor)
	}
	if got := sl.Deduct(CodeTax, "Tax", 5); got != 0 || len(sl.Lines) != 6 {
		t.Errorf("no room Deduct = %d lines %d", got, len(sl.Lines))
	}
}

func TestFiscalYear(t *testing.T) {
	if FiscalYear(time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), 7) != 2025 ||
		FiscalYear(time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), 7) != 2026 ||
		FiscalYear(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), 1) != 2026 {
		t.Error("FiscalYear")
	}
	if FiscalYearLabel(2026, 7) != "2026–27" || FiscalYearLabel(2099, 7) != "2099–00" || FiscalYearLabel(2026, 1) != "2026" {
		t.Error("FiscalYearLabel")
	}
}
