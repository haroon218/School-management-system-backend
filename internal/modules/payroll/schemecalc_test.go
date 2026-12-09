package payroll

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func i32(v int32) *int32 { return &v }
func i64(v int64) *int64 { return &v }

func TestSchemeContribute(t *testing.T) {
	pf := Scheme{Code: "PF", EmployeeCalc: "percent", EmployeeRate: i32(1000), EmployerCalc: "percent", EmployerRate: i32(1000)}
	if c := pf.Contribute(60_000); c.EmployeeMinor != 6_000 || c.EmployerMinor != 6_000 || c.BaseMinor != 60_000 {
		t.Fatalf("pf: %+v", c)
	}
	// Base capped at the ceiling, then the employer share capped.
	pf.Ceiling, pf.EmployerCap = i64(50_000), i64(4_000)
	if c := pf.Contribute(80_000); c.BaseMinor != 50_000 || c.EmployeeMinor != 5_000 || c.EmployerMinor != 4_000 {
		t.Fatalf("ceiling/cap: %+v", c)
	}
	eobi := Scheme{EmployeeCalc: "fixed", EmployeeFixed: i64(370), EmployerCalc: "fixed", EmployerFixed: i64(1_850)}
	if c := eobi.Contribute(0); c.EmployeeMinor != 370 || c.EmployerMinor != 1_850 {
		t.Fatalf("fixed: %+v", c)
	}
	grat := Scheme{Category: categoryGratuity, Base: "basic", EmployeeCalc: "none", EmployerCalc: "percent", EmployerRate: i32(833)}
	if c := grat.Contribute(60_000); c.EmployeeMinor != 0 || c.EmployerMinor != 4_998 {
		t.Fatalf("gratuity: %+v", c)
	}
	if f, _ := ValidateScheme(Scheme{Category: categoryGratuity, Base: "basic", EmployeeCalc: "fixed", EmployeeFixed: i64(1),
		EmployerCalc: "none"}); f != "employee_calc" {
		t.Fatalf("gratuity employee share allowed: %s", f)
	}
	if f, _ := ValidateScheme(Scheme{Category: "pension", Base: "basic", EmployeeCalc: "percent", EmployerCalc: "none"}); f != "employee_rate_bp" {
		t.Fatalf("missing rate: %s", f)
	}
	if f, _ := ValidateScheme(Scheme{Category: "pension", Base: "basic", EmployeeCalc: "none", EmployerCalc: "none"}); f != "employee_calc" {
		t.Fatalf("no share: %s", f)
	}
	if f, _ := ValidateScheme(grat); f != "" {
		t.Fatalf("valid gratuity: %s", f)
	}
}

func TestSchemeBases(t *testing.T) {
	basicID, hra := uuid.New(), uuid.New()
	ref := uuid.New()
	sl := Slip{Lines: []Line{
		{ComponentID: basicID, Kind: "earning", AmountMinor: 60_000},
		{ComponentID: hra, Kind: "earning", AmountMinor: 40_000},
		{Kind: "earning", Code: CodeOvertime, AmountMinor: 5_000},
		{Kind: "earning", Code: "OT_E_BONUS", AmountMinor: 9_000, RefID: &ref},
		{Kind: "deduction", Code: CodeAbsence, AmountMinor: 10_000},
		{Kind: "deduction", Code: "EOBI", AmountMinor: 370},
	}}
	b, g := SchemeBases(sl, map[uuid.UUID]bool{basicID: true})
	// Regular gross 100k less 10k docked; basic docked in proportion: 60k − 6k.
	if b != 54_000 || g != 90_000 {
		t.Fatalf("bases %d %d", b, g)
	}
	pf := Scheme{ID: uuid.New(), Code: "PF", Name: "Provident fund", Base: "basic", EmployeeCalc: "percent", EmployeeRate: i32(1000),
		EmployerCalc: "percent", EmployerRate: i32(1000)}
	hi := Scheme{ID: uuid.New(), Code: "HI", Base: "gross", EmployerCalc: "percent", EmployeeCalc: "none", EmployerRate: i32(200)}
	out := slipSchemes(sl, []Scheme{pf, hi}, func(s Scheme) bool { return s.ID == pf.ID }, map[uuid.UUID]bool{basicID: true})
	if len(out) != 1 || out[0].EmployeeMinor != 5_400 {
		t.Fatalf("membership: %+v", out)
	}
}

func TestAccrualWithSchemes(t *testing.T) {
	b, _ := json.Marshal([]Line{{Kind: "earning", AmountMinor: 100_000},
		{Kind: "deduction", Code: "SC_PF", AmountMinor: 6_000}})
	lines, err := AccrualLines([]sqlc.PrPayslipsRow{{Lines: b, NetMinor: 94_000}},
		[]sqlc.PcByRunRow{{Category: "provident_fund", EmployeeMinor: 6_000, EmployerMinor: 6_000},
			{Category: categoryGratuity, EmployerMinor: 4_998}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]int64{acctSalExpense: {100_000, 0}, acctSalPayable: {0, 94_000}, acctEmployer: {10_998, 0},
		acctSchemes: {0, 12_000}, acctGratuity: {0, 4_998}}
	var dr, cr int64
	for _, l := range lines {
		if w := want[l.Key]; w != [2]int64{l.DebitMinor, l.CreditMinor} {
			t.Fatalf("%s: got %d/%d want %v", l.Key, l.DebitMinor, l.CreditMinor, w)
		}
		dr, cr = dr+l.DebitMinor, cr+l.CreditMinor
	}
	if dr != cr {
		t.Fatalf("unbalanced %d/%d", dr, cr)
	}
}
