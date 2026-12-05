//go:build integration

package app

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFinancialReports(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("rep-school", "owner@rep.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@rep.test", roles["teacher"].ID)
	expect(t, a.do("GET", "/accounts/reports/profit-loss", teacherTok, nil, nil), 403, "teacher p&l")

	var chart []acctDTO
	expect(t, a.do("GET", "/accounts/chart", tok, nil, &chart), 200, "chart")
	byCode := map[string]acctDTO{}
	for _, c := range chart {
		byCode[c.Code] = c
	}
	var money []moneyDTO
	expect(t, a.do("GET", "/accounts/money-accounts", tok, nil, &money), 200, "money")
	cash, bank := money[0], money[1]
	var fys []fyDTO
	expect(t, a.do("GET", "/accounts/fiscal-years", tok, nil, &fys), 200, "fys")
	day := fys[0].StartDate

	// Capital into the bank, other income in cash, a utilities bill paid from the bank.
	var v journalDTO
	expect(t, a.do("POST", "/accounts/journals", tok, map[string]any{"branch_id": branch, "date": day, "submit": true,
		"lines": []map[string]any{{"account_id": bank.ID, "debit_minor": 50000}, {"account_id": byCode["3100"].ID, "credit_minor": 50000}}},
		&v), 201, "capital")
	expect(t, a.do("POST", "/accounts/journals/"+v.ID.String()+"/approve", tok, nil, nil), 200, "approve capital")
	expect(t, a.do("POST", "/accounts/income", tok, map[string]any{"branch_id": branch, "received_on": day,
		"income_account_id": byCode["4300"].ID, "money_account_id": cash.ID, "amount_minor": 10000}, nil), 201, "income")
	var b billDTO
	expect(t, a.do("POST", "/accounts/bills", tok, map[string]any{"branch_id": branch, "bill_date": day, "submit": true,
		"lines": []map[string]any{{"account_id": byCode["5200"].ID, "amount_minor": 3000}}}, &b), 201, "bill")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/approve", tok, nil, nil), 200, "approve bill")
	expect(t, a.do("POST", "/accounts/bills/"+b.ID.String()+"/payments", tok, map[string]any{"money_account_id": bank.ID,
		"paid_on": day, "amount_minor": 3000}, nil), 201, "pay bill")

	// Profit and loss.
	var pl struct {
		Income struct {
			TotalMinor int64 `json:"total_minor"`
		}
		Expenses struct {
			TotalMinor int64 `json:"total_minor"`
			Rows       []struct {
				Code        string
				IsGroup     bool  `json:"is_group"`
				AmountMinor int64 `json:"amount_minor"`
			}
		}
		NetMinor int64 `json:"net_minor"`
	}
	expect(t, a.do("GET", "/accounts/reports/profit-loss?from="+day, tok, nil, &pl), 200, "p&l")
	if pl.Income.TotalMinor != 10000 || pl.Expenses.TotalMinor != 3000 || pl.NetMinor != 7000 || len(pl.Expenses.Rows) != 2 {
		t.Fatalf("p&l: %+v", pl)
	}

	// Balance sheet.
	var bs struct {
		Assets struct {
			TotalMinor int64 `json:"total_minor"`
		}
		Liabilities struct {
			TotalMinor int64 `json:"total_minor"`
		}
		Equity struct {
			TotalMinor int64 `json:"total_minor"`
		}
		SurplusMinor int64 `json:"surplus_minor"`
		Balanced     bool
	}
	expect(t, a.do("GET", "/accounts/reports/balance-sheet", tok, nil, &bs), 200, "balance sheet")
	if bs.Assets.TotalMinor != 57000 || bs.Liabilities.TotalMinor != 0 || bs.Equity.TotalMinor != 50000 ||
		bs.SurplusMinor != 7000 || !bs.Balanced {
		t.Fatalf("balance sheet: %+v", bs)
	}

	// Cash flow.
	var cf struct {
		OpeningMinor int64 `json:"opening_minor"`
		InflowMinor  int64 `json:"inflow_minor"`
		OutflowMinor int64 `json:"outflow_minor"`
		ClosingMinor int64 `json:"closing_minor"`
		Rows         []struct {
			SourceType string `json:"source_type"`
			NetMinor   int64  `json:"net_minor"`
		}
	}
	expect(t, a.do("GET", "/accounts/reports/cash-flow?from="+day, tok, nil, &cf), 200, "cash flow")
	if cf.OpeningMinor != 0 || cf.InflowMinor != 60000 || cf.OutflowMinor != 3000 || cf.ClosingMinor != 57000 || len(cf.Rows) != 3 {
		t.Fatalf("cash flow: %+v", cf)
	}

	// Day book.
	var db struct {
		Entries     []struct{ Lines []struct{} }
		DebitMinor  int64 `json:"debit_minor"`
		CreditMinor int64 `json:"credit_minor"`
	}
	expect(t, a.do("GET", "/accounts/reports/day-book?from="+day+"&to="+day, tok, nil, &db), 200, "day book")
	if len(db.Entries) != 4 || db.DebitMinor != db.CreditMinor || db.DebitMinor != 66000 {
		t.Fatalf("day book: %d entries, %d/%d", len(db.Entries), db.DebitMinor, db.CreditMinor)
	}

	// Budgets.
	budget := map[string]any{"fiscal_year_id": fys[0].ID, "name": "School budget", "lines": []map[string]any{
		{"account_id": byCode["5200"].ID, "amount_minor": 36500}, {"account_id": byCode["4300"].ID, "amount_minor": 100000}}}
	var bd struct {
		ID         uuid.UUID
		TotalMinor int64 `json:"total_minor"`
		Lines      []struct{}
	}
	expect(t, a.do("POST", "/accounts/budgets", tok, budget, &bd), 201, "budget")
	if bd.TotalMinor != 136500 || len(bd.Lines) != 2 {
		t.Fatalf("budget: %+v", bd)
	}
	rec := a.do("POST", "/accounts/budgets", tok, budget, nil)
	expect(t, rec, 409, "dup budget")
	wantCode(t, rec.Body.String(), "budget_exists")
	expect(t, a.do("POST", "/accounts/budgets", tok, map[string]any{"fiscal_year_id": fys[0].ID, "name": "Bad",
		"lines": []map[string]any{{"account_id": byCode["5000"].ID, "amount_minor": 1}}}, nil), 422, "group line")
	expect(t, a.do("POST", "/accounts/budgets", tok, map[string]any{"fiscal_year_id": fys[0].ID, "name": "Bad",
		"lines": []map[string]any{{"account_id": cash.ID, "amount_minor": 1}}}, nil), 422, "asset line")
	var vr struct {
		Rows []struct {
			Code        string
			ActualMinor int64 `json:"actual_minor"`
			UsedPct     int64 `json:"used_pct"`
		}
		Expenses struct {
			ActualMinor int64 `json:"actual_minor"`
		}
		Income struct {
			ActualMinor int64 `json:"actual_minor"`
		}
		DaysGone int `json:"days_elapsed"`
	}
	expect(t, a.do("GET", "/accounts/budgets/"+bd.ID.String()+"/variance", tok, nil, &vr), 200, "variance")
	if vr.Expenses.ActualMinor != 3000 || vr.Income.ActualMinor != 10000 || vr.DaysGone < 1 || vr.Rows[1].UsedPct != 8 {
		t.Fatalf("variance: %+v", vr)
	}
	expect(t, a.do("PUT", "/accounts/budgets/"+bd.ID.String(), tok, map[string]any{"fiscal_year_id": fys[0].ID,
		"name": "School budget", "lines": []map[string]any{{"account_id": byCode["5200"].ID, "amount_minor": 1000}}}, &bd), 200, "edit budget")
	if bd.TotalMinor != 1000 {
		t.Fatalf("edited budget: %+v", bd)
	}

	// Bank reconciliation: statement shows the capital and the bill payment.
	type reconDTO struct {
		ID              uuid.UUID
		Status          string
		DifferenceMinor int64 `json:"difference_minor"`
		Lines           []struct {
			ID      uuid.UUID
			Cleared bool
		}
	}
	var rc reconDTO
	expect(t, a.do("POST", "/accounts/reconciliations", tok, map[string]any{"account_id": byCode["4300"].ID,
		"statement_date": day, "statement_balance_minor": 47000}, nil), 422, "not a money account")
	expect(t, a.do("POST", "/accounts/reconciliations", tok, map[string]any{"account_id": bank.ID,
		"statement_date": day, "statement_balance_minor": 47000}, &rc), 201, "start recon")
	if len(rc.Lines) != 2 || rc.DifferenceMinor != 47000 {
		t.Fatalf("recon: %+v", rc)
	}
	rec = a.do("POST", "/accounts/reconciliations", tok, map[string]any{"account_id": bank.ID,
		"statement_date": day, "statement_balance_minor": 1}, nil)
	expect(t, rec, 409, "second open")
	wantCode(t, rec.Body.String(), "reconciliation_open")
	rec = a.do("POST", "/accounts/reconciliations/"+rc.ID.String()+"/complete", tok, nil, nil)
	expect(t, rec, 422, "not balanced")
	wantCode(t, rec.Body.String(), "not_balanced")
	expect(t, a.do("POST", "/accounts/reconciliations/"+rc.ID.String()+"/items", tok, map[string]any{
		"clear": []uuid.UUID{byCode["3100"].ID}}, nil), 422, "foreign line")
	expect(t, a.do("POST", "/accounts/reconciliations/"+rc.ID.String()+"/items", tok, map[string]any{
		"clear": []uuid.UUID{rc.Lines[0].ID, rc.Lines[1].ID}}, &rc), 200, "tick")
	if rc.DifferenceMinor != 0 {
		t.Fatalf("after tick: %+v", rc)
	}
	expect(t, a.do("POST", "/accounts/reconciliations/"+rc.ID.String()+"/complete", tok, nil, &rc), 200, "complete")
	if rc.Status != "completed" {
		t.Fatalf("completed: %+v", rc)
	}
	expect(t, a.do("POST", "/accounts/reconciliations/"+rc.ID.String()+"/items", tok, map[string]any{
		"unclear": []uuid.UUID{rc.Lines[0].ID}}, nil), 409, "tick completed")
	rec = a.do("POST", "/accounts/reconciliations", tok, map[string]any{"account_id": bank.ID,
		"statement_date": day, "statement_balance_minor": 47000}, nil)
	expect(t, rec, 422, "same date")
	next, _ := time.Parse(time.DateOnly, day)
	var rc2 reconDTO
	expect(t, a.do("POST", "/accounts/reconciliations", tok, map[string]any{"account_id": bank.ID,
		"statement_date": next.AddDate(0, 0, 1).Format(time.DateOnly), "statement_balance_minor": 47000}, &rc2), 201, "next recon")
	if len(rc2.Lines) != 0 || rc2.DifferenceMinor != 0 {
		t.Fatalf("next recon: %+v", rc2)
	}
	expect(t, a.do("DELETE", "/accounts/reconciliations/"+rc2.ID.String(), tok, nil, nil), 204, "delete open")
	var list []reconDTO
	expect(t, a.do("GET", "/accounts/reconciliations?account_id="+bank.ID.String(), tok, nil, &list), 200, "list")
	if len(list) != 1 {
		t.Fatalf("list: %d", len(list))
	}
}
