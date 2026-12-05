//go:build integration

package app

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

type acctDTO struct {
	ID           uuid.UUID
	ParentID     *uuid.UUID `json:"parent_id"`
	Code         string
	Type         string
	IsGroup      bool    `json:"is_group"`
	SystemKey    *string `json:"system_key"`
	BalanceMinor int64   `json:"balance_minor"`
}

type journalDTO struct {
	ID         uuid.UUID
	Number     *string
	Status     string
	SourceType string                  `json:"source_type"`
	TotalMinor int64                   `json:"total_minor"`
	ReversalOf *struct{ ID uuid.UUID } `json:"reversal_of"`
	ReversedBy *struct{ ID uuid.UUID } `json:"reversed_by"`
	Lines      []struct {
		AccountID   uuid.UUID `json:"account_id"`
		DebitMinor  int64     `json:"debit_minor"`
		CreditMinor int64     `json:"credit_minor"`
	}
}

type fyDTO struct {
	ID            uuid.UUID
	Name          string
	StartDate     string `json:"start_date"`
	EndDate       string `json:"end_date"`
	Status        string
	LockedThrough *string `json:"locked_through"`
	IsCurrent     bool    `json:"is_current"`
}

func TestAccountingCore(t *testing.T) {
	a := newTestAPI(t)
	tok, _ := a.signup("acc-school", "owner@acc.test")
	var years []yearDTO
	expect(t, a.do("GET", "/academic-years", tok, nil, &years), 200, "years")
	branch := years[0].BranchID
	roles := a.roles(tok)
	acctTok, _ := a.inviteAndAccept(tok, "acct@acc.test", roles["accountant"].ID)
	teacherTok, _ := a.inviteAndAccept(tok, "teacher@acc.test", roles["teacher"].ID)

	expect(t, a.do("GET", "/accounts/chart", teacherTok, nil, nil), 403, "teacher chart")

	// Chart seeded on first use.
	var chart []acctDTO
	expect(t, a.do("GET", "/accounts/chart", acctTok, nil, &chart), 200, "chart")
	byKey := map[string]acctDTO{}
	for _, c := range chart {
		if c.SystemKey != nil {
			byKey[*c.SystemKey] = c
		}
	}
	cash, income, retained := byKey["cash"], byKey["other_income"], byKey["retained_earnings"]
	if len(chart) < 20 || cash.ID == uuid.Nil || income.ID == uuid.Nil || retained.ID == uuid.Nil || cash.Type != "asset" {
		t.Fatalf("chart: %d accounts, %+v", len(chart), byKey)
	}

	// Account rules.
	var petty acctDTO
	expect(t, a.do("POST", "/accounts/chart", acctTok, map[string]any{"parent_id": cash.ParentID, "code": "1019",
		"name": "Petty cash"}, &petty), 201, "add account")
	if petty.Type != "asset" || petty.IsGroup {
		t.Fatalf("petty: %+v", petty)
	}
	rec := a.do("POST", "/accounts/chart", acctTok, map[string]any{"parent_id": cash.ParentID, "code": "1019", "name": "Dup"}, nil)
	expect(t, rec, 409, "dup code")
	wantCode(t, rec.Body.String(), "account_code_taken")
	expect(t, a.do("POST", "/accounts/chart", acctTok, map[string]any{"parent_id": cash.ID, "code": "1099", "name": "Under leaf"}, nil), 422, "leaf parent")
	rec = a.do("PUT", "/accounts/chart/"+cash.ID.String(), acctTok, map[string]any{"code": cash.Code, "name": "Cash", "is_active": false,
		"parent_id": cash.ParentID}, nil)
	expect(t, rec, 409, "deactivate system")
	rec = a.do("DELETE", "/accounts/chart/"+cash.ID.String(), acctTok, nil, nil)
	expect(t, rec, 409, "delete system")
	wantCode(t, rec.Body.String(), "system_account")
	expect(t, a.do("DELETE", "/accounts/chart/"+petty.ID.String(), acctTok, nil, nil), 204, "delete petty")

	// Fiscal year seeded around today.
	var fys []fyDTO
	expect(t, a.do("GET", "/accounts/fiscal-years", acctTok, nil, &fys), 200, "fiscal years")
	if len(fys) != 1 || !fys[0].IsCurrent || !strings.HasSuffix(fys[0].StartDate, "-07-01") || fys[0].Status != "open" {
		t.Fatalf("fys: %+v", fys)
	}
	fy := fys[0]
	day := fy.StartDate

	lines := func(debit, credit uuid.UUID, amt int64) []map[string]any {
		return []map[string]any{{"account_id": debit, "debit_minor": amt}, {"account_id": credit, "credit_minor": amt}}
	}

	// Unbalanced and bad vouchers.
	expect(t, a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": []map[string]any{{"account_id": cash.ID, "debit_minor": 100}, {"account_id": income.ID, "credit_minor": 90}}}, nil), 422, "unbalanced")
	expect(t, a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": lines(*cash.ParentID, income.ID, 100)}, nil), 422, "group account")
	rec = a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": "1990-01-01",
		"lines": lines(cash.ID, income.ID, 100)}, nil)
	expect(t, rec, 422, "no fiscal year")
	wantCode(t, rec.Body.String(), "no_fiscal_year")

	// Draft → submit → approve.
	var v1 journalDTO
	expect(t, a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day, "memo": "Donation",
		"lines": lines(cash.ID, income.ID, 50000)}, &v1), 201, "draft")
	if v1.Status != "draft" || v1.Number != nil || v1.TotalMinor != 50000 || len(v1.Lines) != 2 {
		t.Fatalf("draft: %+v", v1)
	}
	expect(t, a.do("PUT", "/accounts/journals/"+v1.ID.String(), acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": lines(cash.ID, income.ID, 60000)}, &v1), 200, "edit draft")
	expect(t, a.do("POST", "/accounts/journals/"+v1.ID.String()+"/submit", acctTok, nil, &v1), 200, "submit")
	expect(t, a.do("POST", "/accounts/journals/"+v1.ID.String()+"/approve", acctTok, nil, nil), 403, "accountant approve")
	expect(t, a.do("PUT", "/accounts/journals/"+v1.ID.String(), acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": lines(cash.ID, income.ID, 1)}, nil), 409, "edit pending")
	expect(t, a.do("POST", "/accounts/journals/"+v1.ID.String()+"/approve", tok, nil, &v1), 200, "approve")
	if v1.Status != "posted" || v1.Number == nil || !strings.HasPrefix(*v1.Number, "VCH-") || v1.TotalMinor != 60000 {
		t.Fatalf("posted: %+v", v1)
	}
	expect(t, a.do("DELETE", "/accounts/journals/"+v1.ID.String(), acctTok, nil, nil), 409, "delete posted")

	// Submitted on create, then rejected.
	var v2 journalDTO
	expect(t, a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day, "submit": true,
		"lines": lines(cash.ID, income.ID, 700)}, &v2), 201, "submit on create")
	if v2.Status != "pending" {
		t.Fatalf("v2: %+v", v2)
	}
	expect(t, a.do("POST", "/accounts/journals/"+v2.ID.String()+"/reject", tok, map[string]any{"reason": " "}, nil), 422, "blank reason")
	expect(t, a.do("POST", "/accounts/journals/"+v2.ID.String()+"/reject", tok, map[string]any{"reason": "Wrong account"}, &v2), 200, "reject")
	if v2.Status != "rejected" {
		t.Fatalf("v2: %+v", v2)
	}

	// Reverse the posted voucher.
	var rev journalDTO
	expect(t, a.do("POST", "/accounts/journals/"+v1.ID.String()+"/reverse", tok, map[string]any{}, &rev), 201, "reverse")
	if rev.Status != "posted" || rev.SourceType != "reversal" || rev.ReversalOf == nil || rev.ReversalOf.ID != v1.ID ||
		rev.Lines[0].CreditMinor != 60000 {
		t.Fatalf("reversal: %+v", rev)
	}
	expect(t, a.do("GET", "/accounts/journals/"+v1.ID.String(), acctTok, nil, &v1), 200, "get v1")
	if v1.Status != "reversed" || v1.ReversedBy == nil || v1.ReversedBy.ID != rev.ID {
		t.Fatalf("reversed: %+v", v1)
	}
	expect(t, a.do("POST", "/accounts/journals/"+v1.ID.String()+"/reverse", tok, map[string]any{}, nil), 409, "reverse twice")

	// A posted voucher that stays.
	var v3 journalDTO
	expect(t, a.do("POST", "/accounts/journals", tok, map[string]any{"branch_id": branch, "date": day, "submit": true,
		"lines": lines(cash.ID, income.ID, 30000)}, &v3), 201, "v3")
	expect(t, a.do("POST", "/accounts/journals/"+v3.ID.String()+"/approve", tok, nil, &v3), 200, "approve v3")

	// Lists, ledger, trial balance.
	var posted []journalDTO
	expect(t, a.do("GET", "/accounts/journals?status=posted&account_id="+cash.ID.String(), acctTok, nil, &posted), 200, "list")
	if len(posted) != 2 {
		t.Fatalf("posted: %d", len(posted))
	}
	expect(t, a.do("GET", "/accounts/journals?status=bogus", acctTok, nil, nil), 400, "bad status")
	var page []journalDTO
	rec = a.do("GET", "/accounts/journals?limit=2", acctTok, nil, &page)
	expect(t, rec, 200, "page")
	if len(page) != 2 || !strings.Contains(rec.Body.String(), `"next_cursor":"`) {
		t.Fatalf("page: %d %s", len(page), rec.Body.String())
	}

	var ledger struct {
		OpeningMinor int64 `json:"opening_minor"`
		ClosingMinor int64 `json:"closing_minor"`
		Lines        []struct {
			BalanceMinor int64 `json:"balance_minor"`
		}
	}
	expect(t, a.do("GET", "/accounts/ledger?account_id="+cash.ID.String(), acctTok, nil, &ledger), 200, "ledger")
	if len(ledger.Lines) != 3 || ledger.ClosingMinor != 30000 || ledger.Lines[0].BalanceMinor != 60000 {
		t.Fatalf("ledger: %+v", ledger)
	}
	expect(t, a.do("GET", "/accounts/ledger", acctTok, nil, nil), 400, "ledger needs account")
	var tb struct {
		DebitMinor int64 `json:"debit_minor"`
		Balanced   bool
		Rows       []struct {
			Code              string
			ClosingDebitMinor int64 `json:"closing_debit_minor"`
		}
	}
	expect(t, a.do("GET", "/accounts/trial-balance", acctTok, nil, &tb), 200, "trial balance")
	if !tb.Balanced || tb.DebitMinor != 60000+60000+30000 || len(tb.Rows) != 2 {
		t.Fatalf("tb: %+v", tb)
	}

	// Locking: open vouchers block it; locked months refuse postings.
	start, _ := time.Parse(time.DateOnly, day)
	monthEnd := start.AddDate(0, 1, -1).Format(time.DateOnly)
	var draft journalDTO
	expect(t, a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": lines(cash.ID, income.ID, 5)}, &draft), 201, "draft in month")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+fy.ID.String()+"/lock", acctTok, map[string]any{"through": day}, nil), 422, "not month end")
	rec = a.do("POST", "/accounts/fiscal-years/"+fy.ID.String()+"/lock", acctTok, map[string]any{"through": monthEnd}, nil)
	expect(t, rec, 409, "open vouchers")
	wantCode(t, rec.Body.String(), "open_vouchers")
	expect(t, a.do("DELETE", "/accounts/journals/"+draft.ID.String(), acctTok, nil, nil), 204, "delete draft")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+fy.ID.String()+"/lock", acctTok, map[string]any{"through": monthEnd}, &fy), 200, "lock")
	if fy.LockedThrough == nil || *fy.LockedThrough != monthEnd {
		t.Fatalf("locked: %+v", fy)
	}
	rec = a.do("POST", "/accounts/journals", acctTok, map[string]any{"branch_id": branch, "date": day,
		"lines": lines(cash.ID, income.ID, 5)}, nil)
	expect(t, rec, 422, "locked")
	wantCode(t, rec.Body.String(), "period_locked")
	expect(t, a.do("POST", "/accounts/journals/"+v3.ID.String()+"/reverse", tok, map[string]any{"date": day}, nil), 422, "reverse into lock")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+fy.ID.String()+"/lock", acctTok, map[string]any{}, &fy), 200, "unlock")
	if fy.LockedThrough != nil {
		t.Fatalf("unlocked: %+v", fy)
	}

	// A past fiscal year: overlap rules, closing to retained earnings.
	prevStart := start.AddDate(-1, 0, 0)
	prevEnd := start.AddDate(0, 0, -1)
	expect(t, a.do("POST", "/accounts/fiscal-years", acctTok, map[string]any{"name": "Overlap",
		"start_date": prevStart.AddDate(0, 6, 0).Format(time.DateOnly), "end_date": start.AddDate(0, 5, -1).Format(time.DateOnly)}, nil), 409, "overlap")
	expect(t, a.do("POST", "/accounts/fiscal-years", acctTok, map[string]any{"name": "Bad",
		"start_date": prevStart.AddDate(0, 0, 3).Format(time.DateOnly), "end_date": prevEnd.Format(time.DateOnly)}, nil), 422, "not 1st")
	var prev fyDTO
	expect(t, a.do("POST", "/accounts/fiscal-years", acctTok, map[string]any{"name": "Last year",
		"start_date": prevStart.Format(time.DateOnly), "end_date": prevEnd.Format(time.DateOnly)}, &prev), 201, "prev year")
	var old journalDTO
	expect(t, a.do("POST", "/accounts/journals", tok, map[string]any{"branch_id": branch, "date": prevEnd.Format(time.DateOnly),
		"submit": true, "lines": lines(cash.ID, income.ID, 9000)}, &old), 201, "old voucher")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+prev.ID.String()+"/close", acctTok, nil, nil), 409, "close with pending")
	expect(t, a.do("POST", "/accounts/journals/"+old.ID.String()+"/approve", tok, nil, &old), 200, "approve old")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+fy.ID.String()+"/close", acctTok, nil, nil), 422, "close current")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+prev.ID.String()+"/close", teacherTok, nil, nil), 403, "teacher close")
	expect(t, a.do("POST", "/accounts/fiscal-years/"+prev.ID.String()+"/close", acctTok, nil, &prev), 200, "close")
	if prev.Status != "closed" {
		t.Fatalf("prev: %+v", prev)
	}
	var closing []journalDTO
	expect(t, a.do("GET", "/accounts/journals?source_type=closing", acctTok, nil, &closing), 200, "closing list")
	if len(closing) != 1 || closing[0].TotalMinor != 9000 || closing[0].Status != "posted" {
		t.Fatalf("closing: %+v", closing)
	}
	expect(t, a.do("GET", "/accounts/journals/"+closing[0].ID.String(), acctTok, nil, &closing[0]), 200, "closing entry")
	sawRetained := false
	for _, l := range closing[0].Lines {
		if l.AccountID == retained.ID && l.CreditMinor == 9000 {
			sawRetained = true
		}
	}
	if !sawRetained {
		t.Fatalf("closing lines: %+v", closing[0].Lines)
	}
	rec = a.do("POST", "/accounts/journals", tok, map[string]any{"branch_id": branch, "date": prevEnd.Format(time.DateOnly),
		"lines": lines(cash.ID, income.ID, 5)}, nil)
	expect(t, rec, 422, "closed year")
	wantCode(t, rec.Body.String(), "year_closed")

	// Opening balance carries across years in the current trial balance; income resets.
	expect(t, a.do("GET", "/accounts/trial-balance", acctTok, nil, &tb), 200, "trial balance after close")
	if !tb.Balanced {
		t.Fatalf("tb after close: %+v", tb)
	}
	expect(t, a.do("GET", "/accounts/chart", acctTok, nil, &chart), 200, "chart balances")
	for _, c := range chart {
		if c.ID == cash.ID && c.BalanceMinor != 39000 {
			t.Fatalf("cash balance %d", c.BalanceMinor)
		}
	}
}
