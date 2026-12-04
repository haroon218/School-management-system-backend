package fees

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestAllocate(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	open := []sqlc.OpenInvoicesForUpdateRow{
		{ID: a, Number: "INV-1", NetMinor: 1000, PaidMinor: 400}, // 600 due
		{ID: b, Number: "INV-2", NetMinor: 500},
		{ID: c, Number: "INV-3", NetMinor: 300},
	}
	sum := func(as []Allocation) map[uuid.UUID]int64 {
		m := map[uuid.UUID]int64{}
		for _, x := range as {
			m[x.InvoiceID] += x.AmountMinor
		}
		return m
	}
	// FIFO, partial on the second.
	got, credit, err := allocate(open, 800, nil)
	if m := sum(got); err != nil || credit != 0 || m[a] != 600 || m[b] != 200 || m[c] != 0 {
		t.Fatalf("fifo: %v %d %v", m, credit, err)
	}
	// Overpayment becomes credit.
	got, credit, _ = allocate(open, 2000, nil)
	if m := sum(got); credit != 600 || m[a] != 600 || m[b] != 500 || m[c] != 300 {
		t.Fatalf("over: %v %d", m, credit)
	}
	// Explicit first, then FIFO for the rest; order on the receipt stays FIFO.
	got, credit, _ = allocate(open, 500, []allocationRequest{{InvoiceID: c.String(), AmountMinor: 300}})
	if m := sum(got); credit != 0 || m[c] != 300 || m[a] != 200 || got[0].InvoiceID != a {
		t.Fatalf("explicit: %v %d %v", m, credit, got)
	}
	for name, ex := range map[string][]allocationRequest{
		"not open":     {{InvoiceID: uuid.NewString(), AmountMinor: 1}},
		"over balance": {{InvoiceID: b.String(), AmountMinor: 501}},
		"over payment": {{InvoiceID: a.String(), AmountMinor: 300}, {InvoiceID: b.String(), AmountMinor: 300}},
	} {
		if _, _, err := allocate(open, 500, ex); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	// No open invoices: all credit.
	if got, credit, _ := allocate(nil, 700, nil); len(got) != 0 || credit != 700 {
		t.Fatalf("advance: %v %d", got, credit)
	}
}

func TestLateFee(t *testing.T) {
	cases := []struct {
		name string
		lp   lateFeePolicy
		base int64
		days int
		want int64
	}{
		{"disabled", lateFeePolicy{Type: "fixed", AmountMinor: 500}, 10000, 5, 0},
		{"not late", lateFeePolicy{Enabled: true, Type: "fixed", AmountMinor: 500}, 10000, 0, 0},
		{"fixed", lateFeePolicy{Enabled: true, Type: "fixed", AmountMinor: 500}, 10000, 30, 500},
		{"per day", lateFeePolicy{Enabled: true, Type: "per_day", AmountMinor: 100}, 10000, 7, 700},
		{"per day capped", lateFeePolicy{Enabled: true, Type: "per_day", AmountMinor: 100, MaxAmountMinor: 500}, 10000, 7, 500},
		{"percentage", lateFeePolicy{Enabled: true, Type: "percentage", Percent: json.Number("2.5")}, 10001, 1, 250},
		{"unknown type", lateFeePolicy{Enabled: true, Type: "bogus", AmountMinor: 100}, 10000, 3, 0},
	}
	for _, c := range cases {
		if got := c.lp.lateFee(c.base, c.days); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}
