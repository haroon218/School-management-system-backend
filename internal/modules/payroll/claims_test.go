package payroll

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestClaimState(t *testing.T) {
	cases := []struct {
		status      string
		onRun, paid bool
		want        string
	}{
		{"submitted", false, false, "submitted"},
		{"approved", false, false, "approved"},
		{"approved", true, false, "in_payroll"},
		{"approved", true, true, "paid"},
		{"paid", false, false, "paid"},
		{"rejected", false, false, "rejected"},
		{"cancelled", false, false, "cancelled"},
	}
	for _, c := range cases {
		if got := ClaimState(c.status, c.onRun, c.paid); got != c.want {
			t.Errorf("%s/%v/%v: got %s want %s", c.status, c.onRun, c.paid, got, c.want)
		}
	}
}

func fieldCode(err error) string {
	if e := apperr.As(err); e != nil && len(e.Fields) > 0 {
		return e.Fields[0].Code
	}
	return ""
}

func TestCheckClaimDate(t *testing.T) {
	today := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	if err := CheckClaimDate(today, today); err != nil {
		t.Fatal(err)
	}
	if err := CheckClaimDate(today.AddDate(-1, 0, 0), today); err != nil {
		t.Fatalf("a year back is allowed: %v", err)
	}
	if got := fieldCode(CheckClaimDate(today.AddDate(0, 0, 1), today)); got != "future" {
		t.Fatalf("future: %q", got)
	}
	if got := fieldCode(CheckClaimDate(today.AddDate(-1, 0, -1), today)); got != "too_old" {
		t.Fatalf("too old: %q", got)
	}
}

func TestApprovedTerms(t *testing.T) {
	part := int64(3_000)
	amt, via, err := approvedTerms(5_000, claimDecision{})
	if err != nil || amt != 5_000 || via != "payroll" {
		t.Fatalf("defaults: %d %s %v", amt, via, err)
	}
	amt, via, err = approvedTerms(5_000, claimDecision{ApprovedMinor: &part, PayVia: "accounts"})
	if err != nil || amt != 3_000 || via != "accounts" {
		t.Fatalf("part: %d %s %v", amt, via, err)
	}
	over := int64(6_000)
	if _, _, err = approvedTerms(5_000, claimDecision{ApprovedMinor: &over}); fieldCode(err) != "lte" {
		t.Fatalf("over: %v", err)
	}
}

func TestClaimOutcome(t *testing.T) {
	note := "No receipt"
	for _, c := range []struct{ got, want string }{
		{ClaimOutcome(true, "Rs 1,200", "payroll", nil, ""), "was approved for Rs 1,200 and will be paid with your next salary."},
		{ClaimOutcome(true, "Rs 1,200", "accounts", nil, ""), "was approved for Rs 1,200; Accounts will pay it."},
		{ClaimOutcome(false, "", "", &note, ""), "was not approved: No receipt"},
		{ClaimOutcome(true, "", "accounts", nil, "9 Dec 2026"), "was paid on 9 Dec 2026."},
	} {
		if c.got != c.want {
			t.Errorf("got %q want %q", c.got, c.want)
		}
	}
}

// Claims are paid in full, outside tax and scheme bases, and post to staff reimbursements, not salaries.
func TestClaimsOnSlip(t *testing.T) {
	basic := uuid.New()
	sl := Slip{Lines: []Line{{ComponentID: basic, Code: "BASIC", Kind: "earning", Taxable: true, AmountMinor: 100_000}},
		GrossMinor: 100_000, NetMinor: 100_000}
	before := TaxableMinor(sl)
	bb, bg := SchemeBases(sl, map[uuid.UUID]bool{basic: true})
	sl.AddClaims([]ClaimItem{{ID: uuid.New(), Title: "Taxi", AmountMinor: 2_500}, {ID: uuid.New(), Title: "Zero", AmountMinor: 0}})
	if len(sl.Lines) != 2 || sl.Lines[1].Code != CodeClaim || sl.Lines[1].Name != "Reimbursement · Taxi" || sl.Lines[1].Taxable {
		t.Fatalf("lines: %+v", sl.Lines)
	}
	if sl.GrossMinor != 102_500 || sl.NetMinor != 102_500 {
		t.Fatalf("totals: %d %d", sl.GrossMinor, sl.NetMinor)
	}
	if TaxableMinor(sl) != before {
		t.Fatalf("taxable moved: %d → %d", before, TaxableMinor(sl))
	}
	if b, g := SchemeBases(sl, map[uuid.UUID]bool{basic: true}); b != bb || g != bg {
		t.Fatalf("scheme bases moved: %d/%d → %d/%d", bb, bg, b, g)
	}
	raw, _ := json.Marshal(sl.Lines)
	lines, err := AccrualLines([]sqlc.PrPayslipsRow{{Lines: raw, NetMinor: sl.NetMinor}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]int64{}
	var dr, cr int64
	for _, l := range lines {
		if l.DebitMinor != 0 || l.CreditMinor != 0 {
			got[l.Key] = [2]int64{l.DebitMinor, l.CreditMinor}
		}
		dr, cr = dr+l.DebitMinor, cr+l.CreditMinor
	}
	if got[acctSalExpense] != [2]int64{100_000, 0} || got[acctReimburse] != [2]int64{2_500, 0} || got[acctSalPayable] != [2]int64{0, 102_500} {
		t.Fatalf("accrual: %v", got)
	}
	if dr != cr {
		t.Fatalf("unbalanced %d/%d", dr, cr)
	}
}
