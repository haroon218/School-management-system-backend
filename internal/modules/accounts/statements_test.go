package accounts

import (
	"testing"

	"github.com/google/uuid"

	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

func TestSections(t *testing.T) {
	id := func() uuid.UUID { return uuid.Must(uuid.NewV7()) }
	exp, util, rent, inc, fees := id(), id(), id(), id(), id()
	accts := []sqlc.AcAccountsRow{
		{ID: exp, Code: "5000", Name: "Expenses", Type: TypeExpense, IsGroup: true},
		{ID: util, ParentID: &exp, Code: "5200", Name: "Utilities", Type: TypeExpense},
		{ID: rent, ParentID: &exp, Code: "5300", Name: "Rent", Type: TypeExpense},
		{ID: inc, Code: "4000", Name: "Income", Type: TypeIncome, IsGroup: true},
		{ID: fees, ParentID: &inc, Code: "4100", Name: "Fees", Type: TypeIncome},
	}
	bal := []sqlc.RpBalancesRow{
		{AccountID: util, DebitMinor: 500, CreditMinor: 100},
		{AccountID: fees, DebitMinor: 50, CreditMinor: 1050},
	}
	got := sections(accts, bal, TypeIncome, TypeExpense)
	e := got[TypeExpense]
	if e.TotalMinor != 400 || len(e.Rows) != 2 || !e.Rows[0].IsGroup || e.Rows[0].AmountMinor != 400 || e.Rows[1].Depth != 1 {
		t.Fatalf("expenses: %+v", e)
	}
	if i := got[TypeIncome]; i.TotalMinor != 1000 || len(i.Rows) != 2 {
		t.Fatalf("income: %+v", i)
	}
}
