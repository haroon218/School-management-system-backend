package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Financial statements (D055), computed from posted journals: profit and loss (closing entries left out),
// balance sheet (with the year's surplus not yet closed shown under equity), cash flow by source (direct
// method over bank and cash accounts) and the day book.

// StatementRow is an account in a statement section; groups carry their accounts' totals.
type StatementRow struct {
	AccountID   uuid.UUID  `json:"account_id"`
	ParentID    *uuid.UUID `json:"parent_id"`
	Code        string     `json:"code"`
	Name        string     `json:"name"`
	IsGroup     bool       `json:"is_group"`
	Depth       int        `json:"depth"`
	AmountMinor int64      `json:"amount_minor"`
}

// StatementSection is one account type in a statement.
type StatementSection struct {
	Type       string         `json:"type"`
	Rows       []StatementRow `json:"rows"`
	TotalMinor int64          `json:"total_minor"`
}

// ProfitLoss is the income statement for a period.
type ProfitLoss struct {
	From     Date             `json:"from"`
	To       Date             `json:"to"`
	Income   StatementSection `json:"income"`
	Expenses StatementSection `json:"expenses"`
	// NetMinor is income less expenses: a surplus when positive.
	NetMinor int64 `json:"net_minor"`
}

// BalanceSheet is the position on a date.
type BalanceSheet struct {
	AsOf        Date             `json:"as_of"`
	Assets      StatementSection `json:"assets"`
	Liabilities StatementSection `json:"liabilities"`
	Equity      StatementSection `json:"equity"`
	// SurplusMinor is income less expenses not yet closed into retained earnings (part of equity).
	SurplusMinor int64 `json:"surplus_minor"`
	// LiabilitiesAndEquityMinor = liabilities + equity + surplus; equals assets when the books balance.
	LiabilitiesAndEquityMinor int64 `json:"liabilities_and_equity_minor"`
	Balanced                  bool  `json:"balanced"`
}

// CashFlowRow is money in and out of bank and cash accounts from one kind of entry.
type CashFlowRow struct {
	SourceType   string `json:"source_type"`
	InflowMinor  int64  `json:"inflow_minor"`
	OutflowMinor int64  `json:"outflow_minor"`
	NetMinor     int64  `json:"net_minor"`
	Entries      int32  `json:"entries"`
}

// CashFlow is the movement of bank and cash in a period.
type CashFlow struct {
	From         Date          `json:"from"`
	To           Date          `json:"to"`
	OpeningMinor int64         `json:"opening_minor"`
	Rows         []CashFlowRow `json:"rows"`
	InflowMinor  int64         `json:"inflow_minor"`
	OutflowMinor int64         `json:"outflow_minor"`
	ClosingMinor int64         `json:"closing_minor"`
}

// DayBookEntry is a posted entry with its lines.
type DayBookEntry struct {
	ID         uuid.UUID     `json:"id"`
	Number     *string       `json:"number"`
	Date       Date          `json:"date"`
	SourceType string        `json:"source_type"`
	Memo       *string       `json:"memo"`
	BranchName string        `json:"branch_name"`
	Status     string        `json:"status"`
	TotalMinor int64         `json:"total_minor"`
	Lines      []DayBookLine `json:"lines"`
}

// DayBookLine is a line of a day-book entry.
type DayBookLine struct {
	AccountCode string  `json:"account_code"`
	AccountName string  `json:"account_name"`
	Memo        *string `json:"memo"`
	DebitMinor  int64   `json:"debit_minor"`
	CreditMinor int64   `json:"credit_minor"`
}

// DayBook lists every posted entry in a range, oldest first.
type DayBook struct {
	From        Date           `json:"from"`
	To          Date           `json:"to"`
	Entries     []DayBookEntry `json:"entries"`
	DebitMinor  int64          `json:"debit_minor"`
	CreditMinor int64          `json:"credit_minor"`
	Truncated   bool           `json:"truncated"`
}

// sections turns per-account totals into statement sections of the given types: depth-first rows with group
// roll-ups, on each type's normal side, leaving out accounts with nothing on them.
func sections(accts []sqlc.AcAccountsRow, bal []sqlc.RpBalancesRow, types ...string) map[string]StatementSection {
	totals := map[uuid.UUID]sqlc.RpBalancesRow{}
	for _, b := range bal {
		totals[b.AccountID] = b
	}
	byID := map[uuid.UUID]sqlc.AcAccountsRow{}
	nodes := make([]Node, len(accts))
	for i, a := range accts {
		byID[a.ID] = a
		t := totals[a.ID]
		nodes[i] = Node{ID: a.ID, ParentID: a.ParentID, Code: a.Code, Type: a.Type, IsGroup: a.IsGroup,
			DebitMinor: t.DebitMinor, CreditMinor: t.CreditMinor}
	}
	out := map[string]StatementSection{}
	for _, t := range types {
		out[t] = StatementSection{Type: t, Rows: []StatementRow{}}
	}
	for _, n := range Rollup(nodes) {
		sec, ok := out[n.Type]
		if !ok || (n.DebitMinor == 0 && n.CreditMinor == 0) {
			continue
		}
		a := byID[n.ID]
		amt := Balance(n.Type, n.DebitMinor, n.CreditMinor)
		sec.Rows = append(sec.Rows, StatementRow{AccountID: a.ID, ParentID: a.ParentID, Code: a.Code, Name: a.Name,
			IsGroup: a.IsGroup, Depth: n.Depth, AmountMinor: amt})
		if !a.IsGroup {
			sec.TotalMinor += amt
		}
		out[n.Type] = sec
	}
	return out
}

func (s *Service) balances(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branch *uuid.UUID,
	from *time.Time, to time.Time, skipClosing bool) ([]sqlc.RpBalancesRow, error) {
	arg := sqlc.RpBalancesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: branch, ToDate: pgDate(to),
		SkipClosing: skipClosing}
	if from != nil {
		arg.FromDate = pgDate(*from)
	}
	return q.RpBalances(ctx, arg)
}

// ProfitLoss is income and expenses for a period (default: this fiscal year to date).
func (s *Service) ProfitLoss(ctx context.Context, p *auth.Principal, f Period) (ProfitLoss, error) {
	var out ProfitLoss
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		accts, err := q.AcAccounts(ctx, p.TenantID)
		if err != nil {
			return err
		}
		bal, err := s.balances(ctx, q, p, f.BranchID, &f.From, f.To, true)
		if err != nil {
			return err
		}
		sec := sections(accts, bal, TypeIncome, TypeExpense)
		out = ProfitLoss{From: Date{f.From}, To: Date{f.To}, Income: sec[TypeIncome], Expenses: sec[TypeExpense]}
		out.NetMinor = out.Income.TotalMinor - out.Expenses.TotalMinor
		return nil
	})
	return out, err
}

// BalanceSheet is assets, liabilities and equity on a day (default today).
func (s *Service) BalanceSheet(ctx context.Context, p *auth.Principal, asOf *time.Time, branch *uuid.UUID) (BalanceSheet, error) {
	var out BalanceSheet
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		f := Period{BranchID: branch}
		if asOf != nil {
			f.To = *asOf
		}
		f.From = time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		accts, err := q.AcAccounts(ctx, p.TenantID)
		if err != nil {
			return err
		}
		bal, err := s.balances(ctx, q, p, branch, nil, f.To, false)
		if err != nil {
			return err
		}
		sec := sections(accts, bal, TypeAsset, TypeLiability, TypeEquity, TypeIncome, TypeExpense)
		out = BalanceSheet{AsOf: Date{f.To}, Assets: sec[TypeAsset], Liabilities: sec[TypeLiability],
			Equity: sec[TypeEquity], SurplusMinor: sec[TypeIncome].TotalMinor - sec[TypeExpense].TotalMinor}
		out.LiabilitiesAndEquityMinor = out.Liabilities.TotalMinor + out.Equity.TotalMinor + out.SurplusMinor
		out.Balanced = out.Assets.TotalMinor == out.LiabilitiesAndEquityMinor
		return nil
	})
	return out, err
}

// CashFlow is money into and out of bank and cash by kind of entry for a period; transfers between bank and
// cash accounts net to nothing and drop out.
func (s *Service) CashFlow(ctx context.Context, p *auth.Principal, f Period) (CashFlow, error) {
	var out CashFlow
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		opening, err := q.RpMoneyBalance(ctx, sqlc.RpMoneyBalanceParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, ToDate: pgDate(f.From.AddDate(0, 0, -1))})
		if err != nil {
			return err
		}
		rows, err := q.RpCashMoves(ctx, sqlc.RpCashMovesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, FromDate: pgDate(f.From), ToDate: pgDate(f.To)})
		if err != nil {
			return err
		}
		out = CashFlow{From: Date{f.From}, To: Date{f.To}, OpeningMinor: opening, Rows: []CashFlowRow{}}
		for _, r := range rows {
			if r.Entries == 0 {
				continue
			}
			out.Rows = append(out.Rows, CashFlowRow{SourceType: r.SourceType, InflowMinor: r.InflowMinor,
				OutflowMinor: r.OutflowMinor, NetMinor: r.InflowMinor - r.OutflowMinor, Entries: r.Entries})
			out.InflowMinor += r.InflowMinor
			out.OutflowMinor += r.OutflowMinor
		}
		out.ClosingMinor = opening + out.InflowMinor - out.OutflowMinor
		return nil
	})
	return out, err
}

const dayBookLimit = 5000

// DayBook lists posted entries with their lines for a range (default today).
func (s *Service) DayBook(ctx context.Context, p *auth.Principal, f Period) (DayBook, error) {
	var out DayBook
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if f.From.IsZero() && !f.To.IsZero() {
			f.From = f.To
		}
		if f.To.IsZero() && f.From.IsZero() {
			f.From = s.localToday(ctx, q, p.TenantID)
		}
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		rows, err := q.RpDayBook(ctx, sqlc.RpDayBookParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, FromDate: pgDate(f.From), ToDate: pgDate(f.To)})
		if err != nil {
			return err
		}
		out = DayBook{From: Date{f.From}, To: Date{f.To}, Entries: []DayBookEntry{}}
		if len(rows) > dayBookLimit {
			rows, out.Truncated = rows[:dayBookLimit], true
		}
		for _, r := range rows {
			n := len(out.Entries)
			if n == 0 || out.Entries[n-1].ID != r.EntryID {
				out.Entries = append(out.Entries, DayBookEntry{ID: r.EntryID, Number: r.Number, Date: fromPG(r.Date),
					SourceType: r.SourceType, Memo: r.EntryMemo, BranchName: r.BranchName, Status: r.Status,
					TotalMinor: r.TotalMinor, Lines: []DayBookLine{}})
				n++
			}
			e := &out.Entries[n-1]
			e.Lines = append(e.Lines, DayBookLine{AccountCode: r.AccountCode, AccountName: r.AccountName, Memo: r.Memo,
				DebitMinor: r.DebitMinor, CreditMinor: r.CreditMinor})
			out.DebitMinor += r.DebitMinor
			out.CreditMinor += r.CreditMinor
		}
		if out.Truncated && len(out.Entries) > 1 { // drop the cut-off entry so totals stay balanced
			last := out.Entries[len(out.Entries)-1]
			for _, l := range last.Lines {
				out.DebitMinor -= l.DebitMinor
				out.CreditMinor -= l.CreditMinor
			}
			out.Entries = out.Entries[:len(out.Entries)-1]
		}
		return nil
	})
	return out, err
}
