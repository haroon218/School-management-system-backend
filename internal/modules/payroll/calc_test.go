package payroll

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
)

func code(err error) string {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func TestCompute(t *testing.T) {
	basic := Component{ID: uuid.New(), Code: "BASIC", Name: "Basic", Kind: "earning", Calc: "fixed", IsBasic: true}
	hra := Component{ID: uuid.New(), Code: "HRA", Name: "House rent", Kind: "earning", Calc: "percent_of_basic", RateBp: 4500}
	med := Component{ID: uuid.New(), Code: "MED", Name: "Medical", Kind: "earning", Calc: "percent_of_basic", RateBp: 1000}
	pf := Component{ID: uuid.New(), Code: "PF", Name: "Provident fund", Kind: "deduction", Calc: "percent_of_basic", RateBp: 833}
	eobi := Component{ID: uuid.New(), Code: "EOBI", Name: "EOBI", Kind: "deduction", Calc: "fixed"}
	comps := []Component{basic, hra, med, pf, eobi}
	amt := func(v int64) *int64 { return &v }
	rate := func(v int32) *int32 { return &v }
	lines := []StructureLine{{ComponentID: basic.ID}, {ComponentID: hra.ID}, {ComponentID: med.ID, RateBp: rate(500)},
		{ComponentID: pf.ID}, {ComponentID: eobi.ID, AmountMinor: amt(37000)}}

	b, err := Compute(comps, lines, map[uuid.UUID]int64{basic.ID: 5000001})
	if err != nil {
		t.Fatal(err)
	}
	// 50,000.01 basic: HRA 22,500.00 (rounded half up), medical 5 % override, PF 8.33 %.
	want := map[string]int64{"BASIC": 5000001, "HRA": 2250000, "MED": 250000, "PF": 416500, "EOBI": 37000}
	for _, l := range b.Lines {
		if want[l.Code] != l.AmountMinor {
			t.Errorf("%s = %d, want %d", l.Code, l.AmountMinor, want[l.Code])
		}
	}
	if b.GrossMinor != 5000001+2250000+250000 || b.DeductionsMinor != 416500+37000 || b.NetMinor != b.GrossMinor-b.DeductionsMinor {
		t.Fatalf("totals: %+v", b)
	}

	if _, err := Compute(comps, lines, nil); code(err) != "amount_required" {
		t.Fatalf("basic required: %v", err)
	}
	if _, err := Compute(comps, lines, map[uuid.UUID]int64{basic.ID: 1, hra.ID: 5}); code(err) != "amount_not_fixed" {
		t.Fatalf("percent takes no amount: %v", err)
	}
	if _, err := Compute(comps, lines[1:], map[uuid.UUID]int64{}); code(err) != "no_basic" {
		t.Fatalf("no basic: %v", err)
	}
	if _, err := Compute(comps, lines, map[uuid.UUID]int64{basic.ID: 10000}); code(err) != "negative_net" {
		t.Fatalf("negative net: %v", err)
	}
	if _, err := Compute(comps, lines[:2], map[uuid.UUID]int64{basic.ID: 1, eobi.ID: 2}); code(err) != "amount_not_in_structure" {
		t.Fatalf("unknown amount: %v", err)
	}
}
