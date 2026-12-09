package payroll

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestOneTimeOnSlip(t *testing.T) {
	sl := Slip{Lines: []Line{{Kind: "earning", Taxable: true, AmountMinor: 100_000}}, GrossMinor: 100_000, NetMinor: 100_000}
	bonus, fine, big := uuid.New(), uuid.New(), uuid.New()
	items := []OneTime{
		{ID: bonus, Kind: "earning", Category: "bonus", Label: "Eid bonus", AmountMinor: 20_000, Taxable: true},
		{ID: uuid.New(), Kind: "earning", Category: "allowance", Label: "Travel", AmountMinor: 5_000},
		{ID: fine, Kind: "deduction", Category: "fine", Label: "Late fine", AmountMinor: 1_000},
		{ID: big, Kind: "deduction", Category: "recovery", Label: "Damage", AmountMinor: 500_000},
	}
	sl.Earn(items)
	if sl.GrossMinor != 125_000 || sl.NetMinor != 125_000 {
		t.Fatalf("earn: %+v", sl)
	}
	if got := TaxableMinor(sl); got != 120_000 {
		t.Fatalf("taxable = %d, want 120000 (travel is not taxable)", got)
	}
	took := sl.DeductOneTime(items)
	if took[fine] != 1_000 || took[big] != 124_000 || sl.NetMinor != 0 || sl.DeductionsMinor != 125_000 {
		t.Fatalf("deduct: %v %+v", took, sl)
	}
	for _, l := range sl.Lines[1:] {
		if !IsOneTime(l) || l.RefID == nil {
			t.Fatalf("one-time line not marked: %+v", l)
		}
	}
	if sl.Lines[1].Code != "OT_E_BONUS" || sl.Lines[3].Code != "OT_D_FINE" {
		t.Fatalf("codes: %s %s", sl.Lines[1].Code, sl.Lines[3].Code)
	}
}

func TestTaxableLeaveDocksRegularPayOnly(t *testing.T) {
	id := uuid.New()
	sl := Slip{Lines: []Line{
		{Kind: "earning", Taxable: true, AmountMinor: 60_000},
		{Kind: "earning", AmountMinor: 40_000},
		{Kind: "deduction", Code: CodeUnpaidLeave, AmountMinor: 10_000},
		{Kind: "earning", Code: "OT_E_BONUS", Taxable: true, AmountMinor: 30_000, RefID: &id},
	}, GrossMinor: 130_000}
	// 60k − 10k × 60/100 = 54k regular, + 30k bonus.
	if got := TaxableMinor(sl); got != 84_000 {
		t.Fatalf("taxable = %d", got)
	}
}

func TestRecoveryWantAndCategories(t *testing.T) {
	zero, two := int64(0), int64(2_000)
	cases := []struct {
		inst, out int64
		ov        *int64
		want      int64
	}{{5_000, 20_000, nil, 5_000}, {5_000, 3_000, nil, 3_000}, {5_000, 20_000, &zero, 0}, {5_000, 20_000, &two, 2_000},
		{5_000, 1_000, &two, 1_000}}
	for _, c := range cases {
		if got := RecoveryWant(c.inst, c.out, c.ov); got != c.want {
			t.Fatalf("RecoveryWant(%d,%d) = %d, want %d", c.inst, c.out, got, c.want)
		}
	}
	if !validCategory("earning", "bonus") || validCategory("earning", "fine") || !validCategory("deduction", "other") ||
		validCategory("x", "other") {
		t.Fatal("validCategory")
	}
	if kindOf("overtime") != "earning" || kindOf("fine") != "deduction" || kindOf("other") != "" {
		t.Fatal("kindOf")
	}
}

func TestAccrualOneTimeDeductionLowersExpense(t *testing.T) {
	id := uuid.New()
	b, _ := json.Marshal([]Line{{Kind: "earning", AmountMinor: 100_000},
		{Kind: "earning", Code: "OT_E_BONUS", AmountMinor: 10_000, RefID: &id},
		{Kind: "deduction", Code: "OT_D_FINE", AmountMinor: 2_000, RefID: &id}})
	lines, err := AccrualLines([]sqlc.PrPayslipsRow{{Lines: b, NetMinor: 108_000}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lines[0].DebitMinor != 108_000 || lines[1].CreditMinor != 108_000 || lines[4].CreditMinor != 0 {
		t.Fatalf("accrual: %+v", lines)
	}
}

func TestParseAdjustmentRows(t *testing.T) {
	ali := sqlc.PrRunEmployeesRow{ID: uuid.New(), FullName: "Ali Khan", EmployeeCode: "EMP-001"}
	staff := map[string]sqlc.PrRunEmployeesRow{"emp-001": ali}
	rows := [][]string{
		{"Employee Code", "Type", "Category", "Label", "Amount", "Taxable", "Note", "Extra"},
		{"EMP-001", "", "Bonus", "Eid bonus", "5,000", "yes", "", "x"},
		{"emp-001", "deduction", "other", "", "250.50", "", "", ""},
		{"EMP-001", "", "Fine", "", "100", "yes", "", ""}, // taxable ignored on deductions
		{"EMP-404", "", "bonus", "", "1", "", "", ""},
		{"EMP-001", "", "other", "", "1", "", "", ""},
		{"EMP-001", "", "bonus", "", "abc", "", "", ""},
		{"", "", "", "", "", "", "", ""},
	}
	out := parseAdjustmentRows(rows, staff)
	if len(out.Records) != 3 || len(out.Problems) != 3 {
		t.Fatalf("records %d problems %+v", len(out.Records), out.Problems)
	}
	r0, r1, r2 := out.Records[0], out.Records[1], out.Records[2]
	if r0.Kind != "earning" || r0.AmountMinor != 500_000 || !r0.IsTaxable || r0.EmployeeName != "Ali Khan" || r0.Row != 2 {
		t.Fatalf("r0 %+v", r0)
	}
	if r1.Kind != "deduction" || r1.Category != "other" || r1.AmountMinor != 25_050 {
		t.Fatalf("r1 %+v", r1)
	}
	if r2.Kind != "deduction" || r2.IsTaxable {
		t.Fatalf("r2 %+v", r2)
	}
	if out.Problems[0].Row != 5 || out.Columns[7] != "ignored" {
		t.Fatalf("problems %+v cols %v", out.Problems, out.Columns)
	}
	if bad := parseAdjustmentRows([][]string{{"name", "amount"}, {"a", "1"}}, staff); len(bad.Problems) != 1 || bad.Problems[0].Row != 1 {
		t.Fatalf("header check %+v", bad)
	}
}
