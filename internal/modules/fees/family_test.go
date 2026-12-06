package fees

import (
	"testing"
	"time"
)

func TestDues(t *testing.T) {
	day := func(d int) Date { return Date{time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC)} }
	today := day(10).Time
	invs := []InvoiceSummary{
		{Status: "overdue", DueDate: day(1), BalanceMinor: 500},
		{Status: "partially_paid", DueDate: day(9), BalanceMinor: 200},
		{Status: "void", DueDate: day(2), BalanceMinor: 900},
		{Status: "paid", DueDate: day(3), BalanceMinor: 0},
		{Status: "issued", DueDate: day(20), BalanceMinor: 1000},
		{Status: "issued", DueDate: day(10), BalanceMinor: 1000},
	}
	overdue, next := dues(invs, today)
	if overdue != 700 {
		t.Fatalf("overdue = %d, want 700", overdue)
	}
	if next == nil || !next.Equal(day(10).Time) {
		t.Fatalf("next = %v, want the 10th (due today isn't overdue)", next)
	}
	if o, n := dues(nil, today); o != 0 || n != nil {
		t.Fatalf("empty: %d %v", o, n)
	}
}
