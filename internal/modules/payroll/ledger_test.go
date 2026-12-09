package payroll

import (
	"encoding/json"
	"testing"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestAccrualAndPaymentLines(t *testing.T) {
	slip := func(net int64, mode string, lines ...Line) sqlc.PrPayslipsRow {
		b, _ := json.Marshal(lines)
		return sqlc.PrPayslipsRow{Lines: b, NetMinor: net, PayMode: mode}
	}
	slips := []sqlc.PrPayslipsRow{
		slip(80_000, "bank", Line{Kind: "earning", AmountMinor: 100_000}, Line{Kind: "deduction", Code: CodeUnpaidLeave, AmountMinor: 5_000},
			Line{Kind: "deduction", Code: CodeTax, AmountMinor: 4_000}, Line{Kind: "deduction", Code: CodeLoan, AmountMinor: 10_000},
			Line{Kind: "deduction", Code: "EOBI", AmountMinor: 1_000}),
		slip(30_000, "cash", Line{Kind: "earning", AmountMinor: 30_000}),
	}
	lines, err := AccrualLines(slips, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][2]int64{acctSalExpense: {125_000, 0}, acctSalPayable: {0, 110_000}, acctTaxPayable: {0, 4_000},
		acctStaffLoans: {0, 10_000}, acctDeductions: {0, 1_000}}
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
	pay := PaymentLines(slips)
	if pay[0].DebitMinor != 110_000 || pay[1].CreditMinor != 80_000 || pay[2].CreditMinor != 30_000 {
		t.Fatalf("payment: %+v", pay)
	}
}

func TestPayLines(t *testing.T) {
	got := PayLines(7000, 3000)
	if got[0].DebitMinor != 10000 || got[1].CreditMinor != 7000 || got[2].CreditMinor != 3000 {
		t.Fatalf("%+v", got)
	}
}
