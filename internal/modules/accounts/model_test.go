package accounts

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestCheckLines(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	if _, _, msg := CheckLines([]LineIn{{AccountID: a, DebitMinor: 5}}); msg == "" {
		t.Error("one line accepted")
	}
	if _, i, _ := CheckLines([]LineIn{{AccountID: a, DebitMinor: 5, CreditMinor: 5}, {AccountID: b, CreditMinor: 5}}); i != 0 {
		t.Error("both sides accepted")
	}
	if _, i, _ := CheckLines([]LineIn{{AccountID: a, DebitMinor: 5}, {AccountID: b}}); i != 1 {
		t.Error("zero line accepted")
	}
	if _, _, msg := CheckLines([]LineIn{{AccountID: a, DebitMinor: 5}, {AccountID: b, CreditMinor: 4}}); msg == "" {
		t.Error("unbalanced accepted")
	}
	total, i, msg := CheckLines([]LineIn{{AccountID: a, DebitMinor: 500}, {AccountID: b, CreditMinor: 300}, {AccountID: b, CreditMinor: 200}})
	if total != 500 || i != -1 || msg != "" {
		t.Errorf("balanced: %d %d %s", total, i, msg)
	}
	r := Reverse([]LineIn{{AccountID: a, DebitMinor: 7}})
	if r[0].CreditMinor != 7 || r[0].DebitMinor != 0 {
		t.Errorf("reverse: %+v", r)
	}
}

func TestBalance(t *testing.T) {
	if Balance(TypeAsset, 100, 30) != 70 || Balance(TypeIncome, 30, 100) != 70 || Balance(TypeLiability, 100, 0) != -100 {
		t.Error("Balance")
	}
}

func TestRollup(t *testing.T) {
	root, grp, x, y, orphan := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	missing := uuid.New()
	out := Rollup([]Node{
		{ID: y, ParentID: &grp, Code: "1120", DebitMinor: 50},
		{ID: root, Code: "1000", IsGroup: true},
		{ID: x, ParentID: &grp, Code: "1110", DebitMinor: 100, CreditMinor: 20},
		{ID: grp, ParentID: &root, Code: "1100", IsGroup: true},
		{ID: orphan, ParentID: &missing, Code: "9000", CreditMinor: 1},
	})
	codes := ""
	for _, n := range out {
		codes += n.Code + " "
	}
	if codes != "1000 1100 1110 1120 9000 " {
		t.Fatalf("order: %s", codes)
	}
	if out[0].DebitMinor != 150 || out[0].CreditMinor != 20 || out[1].DebitMinor != 150 || out[2].Depth != 2 || out[4].Depth != 0 {
		t.Fatalf("rollup: %+v", out)
	}
}

func TestFiscalYearFor(t *testing.T) {
	s, e, n := FiscalYearFor(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), 7)
	if s.Format(time.DateOnly) != "2026-07-01" || e.Format(time.DateOnly) != "2027-06-30" || n != "FY 2026–27" {
		t.Errorf("%s %s %s", s, e, n)
	}
	s, _, n = FiscalYearFor(time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC), 7)
	if s.Year() != 2025 || n != "FY 2025–26" {
		t.Errorf("%s %s", s, n)
	}
	if _, _, n = FiscalYearFor(time.Date(2026, 3, 5, 0, 0, 0, 0, time.UTC), 1); n != "FY 2026" {
		t.Error(n)
	}
	if monthEnd(time.Date(2028, 2, 10, 0, 0, 0, 0, time.UTC)).Day() != 29 {
		t.Error("monthEnd")
	}
}

func TestClosingLines(t *testing.T) {
	inc, exp, cash, re := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	typ := map[uuid.UUID]string{inc: TypeIncome, exp: TypeExpense, cash: TypeAsset}
	lines := ClosingLines([]sqlc.AcBalancesRow{
		{AccountID: inc, CreditMinor: 1000, DebitMinor: 100}, // 900 income
		{AccountID: exp, DebitMinor: 600},                    // 600 expense
		{AccountID: cash, DebitMinor: 5000},                  // untouched
	}, typ, re)
	if len(lines) != 3 {
		t.Fatalf("lines: %+v", lines)
	}
	if lines[0].DebitMinor != 900 || lines[1].CreditMinor != 600 || lines[2].AccountID != re || lines[2].CreditMinor != 300 {
		t.Fatalf("profit: %+v", lines)
	}
	if _, _, msg := CheckLines(lines); msg != "" {
		t.Fatal(msg)
	}
	loss := ClosingLines([]sqlc.AcBalancesRow{{AccountID: exp, DebitMinor: 50}}, typ, re)
	if loss[1].AccountID != re || loss[1].DebitMinor != 50 {
		t.Fatalf("loss: %+v", loss)
	}
	if ClosingLines([]sqlc.AcBalancesRow{{AccountID: cash, DebitMinor: 5}}, typ, re) != nil {
		t.Fatal("nothing to close")
	}
}
