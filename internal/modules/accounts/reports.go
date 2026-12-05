package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Period is a report's date range and branch.
type Period struct {
	From, To time.Time
	BranchID *uuid.UUID
}

// resolve fills a missing range with the current fiscal year up to today.
func (s *Service) resolve(ctx context.Context, q *sqlc.Queries, p *auth.Principal, f *Period) error {
	today := s.localToday(ctx, q, p.TenantID)
	if f.To.IsZero() {
		f.To = today
	}
	if f.From.IsZero() {
		y, err := q.AcFiscalYearOn(ctx, sqlc.AcFiscalYearOnParams{TenantID: p.TenantID, OnDate: pgDate(f.To)})
		if err == nil {
			f.From = y.StartDate.Time
		} else {
			f.From, _, _ = FiscalYearFor(f.To, s.startMonth(ctx, q, p.TenantID))
		}
	}
	if f.From.After(f.To) {
		return fieldErr("from", "range", "The start date is after the end date.")
	}
	if f.BranchID != nil && !p.CanAccessBranch(*f.BranchID) {
		return apperr.NotFound("Branch")
	}
	return nil
}

// LedgerLine is one posting in an account's ledger with the running balance.
type LedgerLine struct {
	EntryID      uuid.UUID `json:"entry_id"`
	Number       *string   `json:"number"`
	Date         Date      `json:"date"`
	SourceType   string    `json:"source_type"`
	BranchName   string    `json:"branch_name"`
	Memo         *string   `json:"memo"`
	AccountCode  string    `json:"account_code"`
	DebitMinor   int64     `json:"debit_minor"`
	CreditMinor  int64     `json:"credit_minor"`
	BalanceMinor int64     `json:"balance_minor"`
}

// Ledger is the general ledger of one account (a group includes every account under it).
type Ledger struct {
	Account      Account      `json:"account"`
	From         Date         `json:"from"`
	To           Date         `json:"to"`
	OpeningMinor int64        `json:"opening_minor"`
	DebitMinor   int64        `json:"debit_minor"`
	CreditMinor  int64        `json:"credit_minor"`
	ClosingMinor int64        `json:"closing_minor"`
	Lines        []LedgerLine `json:"lines"`
	Truncated    bool         `json:"truncated"`
}

const ledgerLimit = 5000

// Ledger returns an account's postings in a period with opening, running and closing balances on its normal side.
func (s *Service) Ledger(ctx context.Context, p *auth.Principal, accountID uuid.UUID, f Period) (Ledger, error) {
	var out Ledger
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		chart, err := s.chart(ctx, q, p, ChartFilter{})
		if err != nil {
			return err
		}
		// The account and everything under it (the chart is depth-first, so descendants follow it).
		var ids []uuid.UUID
		code := map[uuid.UUID]string{}
		found := -1
		for i, a := range chart {
			if a.ID == accountID {
				found = i
				out.Account = a
				ids = append(ids, a.ID)
				code[a.ID] = a.Code
				continue
			}
			if found >= 0 {
				if a.Depth <= chart[found].Depth {
					break
				}
				ids = append(ids, a.ID)
				code[a.ID] = a.Code
			}
		}
		if found < 0 {
			return errAccount
		}
		typ := out.Account.Type
		before := f.From.AddDate(0, 0, -1)
		opening, err := q.AcBalances(ctx, sqlc.AcBalancesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, ToDate: pgDate(before)})
		if err != nil {
			return err
		}
		in := map[uuid.UUID]bool{}
		for _, id := range ids {
			in[id] = true
		}
		for _, b := range opening {
			if in[b.AccountID] {
				out.OpeningMinor += Balance(typ, b.DebitMinor, b.CreditMinor)
			}
		}
		rows, err := q.AcLedger(ctx, sqlc.AcLedgerParams{TenantID: p.TenantID, AccountIds: ids, FromDate: pgDate(f.From),
			ToDate: pgDate(f.To), BranchIds: p.BranchIDs, BranchID: f.BranchID})
		if err != nil {
			return err
		}
		if len(rows) > ledgerLimit {
			rows, out.Truncated = rows[:ledgerLimit], true
		}
		run := out.OpeningMinor
		out.Lines = make([]LedgerLine, 0, len(rows))
		for _, r := range rows {
			run += Balance(typ, r.DebitMinor, r.CreditMinor)
			memo := r.Memo
			if memo == nil {
				memo = r.EntryMemo
			}
			out.Lines = append(out.Lines, LedgerLine{EntryID: r.EntryID, Number: r.Number, Date: fromPG(r.Date),
				SourceType: r.SourceType, BranchName: r.BranchName, Memo: memo, AccountCode: code[r.AccountID],
				DebitMinor: r.DebitMinor, CreditMinor: r.CreditMinor, BalanceMinor: run})
			out.DebitMinor += r.DebitMinor
			out.CreditMinor += r.CreditMinor
		}
		out.ClosingMinor = out.OpeningMinor + Balance(typ, out.DebitMinor, out.CreditMinor)
		out.From, out.To = Date{f.From}, Date{f.To}
		return nil
	})
	return out, err
}

// TrialRow is one posting account on the trial balance: its balance at the end of the period on the debit or
// credit side, plus the period's movement.
type TrialRow struct {
	AccountID     uuid.UUID `json:"account_id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	Type          string    `json:"type"`
	OpeningMinor  int64     `json:"opening_minor"` // debit − credit before the period
	DebitMinor    int64     `json:"debit_minor"`   // movement in the period
	CreditMinor   int64     `json:"credit_minor"`
	ClosingDebit  int64     `json:"closing_debit_minor"`
	ClosingCredit int64     `json:"closing_credit_minor"`
}

// TrialBalance lists every posting account with a balance or movement; closing debits equal closing credits.
type TrialBalance struct {
	From          Date       `json:"from"`
	To            Date       `json:"to"`
	Rows          []TrialRow `json:"rows"`
	DebitMinor    int64      `json:"debit_minor"`
	CreditMinor   int64      `json:"credit_minor"`
	ClosingDebit  int64      `json:"closing_debit_minor"`
	ClosingCredit int64      `json:"closing_credit_minor"`
	Balanced      bool       `json:"balanced"`
}

// TrialBalance returns the trial balance for a period (default: this fiscal year to date).
func (s *Service) TrialBalance(ctx context.Context, p *auth.Principal, f Period) (TrialBalance, error) {
	var out TrialBalance
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.resolve(ctx, q, p, &f); err != nil {
			return err
		}
		accts, err := q.AcAccounts(ctx, p.TenantID)
		if err != nil {
			return err
		}
		before, err := q.AcBalances(ctx, sqlc.AcBalancesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, ToDate: pgDate(f.From.AddDate(0, 0, -1))})
		if err != nil {
			return err
		}
		during, err := q.AcBalances(ctx, sqlc.AcBalancesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: f.BranchID, FromDate: pgDate(f.From), ToDate: pgDate(f.To)})
		if err != nil {
			return err
		}
		open := map[uuid.UUID]int64{}
		for _, b := range before {
			open[b.AccountID] = b.DebitMinor - b.CreditMinor
		}
		move := map[uuid.UUID]sqlc.AcBalancesRow{}
		for _, b := range during {
			move[b.AccountID] = b
		}
		out.Rows = []TrialRow{}
		for _, a := range accts {
			mv, o := move[a.ID], open[a.ID]
			if a.IsGroup || (o == 0 && mv.DebitMinor == 0 && mv.CreditMinor == 0) {
				continue
			}
			r := TrialRow{AccountID: a.ID, Code: a.Code, Name: a.Name, Type: a.Type, OpeningMinor: o,
				DebitMinor: mv.DebitMinor, CreditMinor: mv.CreditMinor}
			if c := o + mv.DebitMinor - mv.CreditMinor; c >= 0 {
				r.ClosingDebit = c
			} else {
				r.ClosingCredit = -c
			}
			out.Rows = append(out.Rows, r)
			out.DebitMinor += r.DebitMinor
			out.CreditMinor += r.CreditMinor
			out.ClosingDebit += r.ClosingDebit
			out.ClosingCredit += r.ClosingCredit
		}
		out.Balanced = out.DebitMinor == out.CreditMinor && out.ClosingDebit == out.ClosingCredit
		out.From, out.To = Date{f.From}, Date{f.To}
		return nil
	})
	return out, err
}
