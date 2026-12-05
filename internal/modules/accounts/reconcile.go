package accounts

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Bank reconciliation (D055): for a bank or cash account and a statement (date, closing balance), tick the
// posted lines the statement shows. Opening is the last completed statement's balance; cleared balance is
// opening + ticked debits − ticked credits; it can be completed when that equals the statement balance.
// Lines left unticked carry forward to the next reconciliation (outstanding cheques, deposits in transit).

var errReconciliation = apperr.NotFound("Reconciliation")

// Reconciliation is a reconciliation's header.
type Reconciliation struct {
	ID                    uuid.UUID  `json:"id"`
	AccountID             uuid.UUID  `json:"account_id"`
	AccountCode           string     `json:"account_code"`
	AccountName           string     `json:"account_name"`
	StatementDate         Date       `json:"statement_date"`
	StatementBalanceMinor int64      `json:"statement_balance_minor"`
	OpeningBalanceMinor   int64      `json:"opening_balance_minor"`
	Status                string     `json:"status"`
	ClearedCount          int32      `json:"cleared_count"`
	CompletedAt           *time.Time `json:"completed_at"`
	CreatedAt             time.Time  `json:"created_at"`
}

// ReconLine is a posted line on the account up to the statement date.
type ReconLine struct {
	ID          uuid.UUID `json:"id"`
	EntryID     uuid.UUID `json:"entry_id"`
	Number      *string   `json:"number"`
	Date        Date      `json:"date"`
	SourceType  string    `json:"source_type"`
	Memo        *string   `json:"memo"`
	DebitMinor  int64     `json:"debit_minor"`
	CreditMinor int64     `json:"credit_minor"`
	Cleared     bool      `json:"cleared"`
}

// ReconciliationDetail is a reconciliation with its lines and the sums.
type ReconciliationDetail struct {
	Reconciliation
	Lines              []ReconLine `json:"lines"`
	ClearedDebitMinor  int64       `json:"cleared_debit_minor"`
	ClearedCreditMinor int64       `json:"cleared_credit_minor"`
	ClearedBalance     int64       `json:"cleared_balance_minor"`
	DifferenceMinor    int64       `json:"difference_minor"`
	// Outstanding lines on the books but not on the statement.
	UnclearedDebitMinor  int64 `json:"uncleared_debit_minor"`
	UnclearedCreditMinor int64 `json:"uncleared_credit_minor"`
	Truncated            bool  `json:"truncated"`
}

type reconRequest struct {
	AccountID             string `json:"account_id" validate:"omitempty,uuid"`
	StatementDate         string `json:"statement_date" validate:"required,datetime=2006-01-02"`
	StatementBalanceMinor int64  `json:"statement_balance_minor"`
}

type reconItemsRequest struct {
	Clear   []string `json:"clear" validate:"max=5000,dive,uuid"`
	Unclear []string `json:"unclear" validate:"max=5000,dive,uuid"`
}

func toRecon(r sqlc.RcListRow) Reconciliation {
	return Reconciliation{ID: r.ID, AccountID: r.AccountID, AccountCode: r.AccountCode, AccountName: r.AccountName,
		StatementDate: fromPG(r.StatementDate), StatementBalanceMinor: r.StatementBalanceMinor,
		OpeningBalanceMinor: r.OpeningBalanceMinor, Status: r.Status, ClearedCount: r.ClearedCount,
		CompletedAt: r.CompletedAt, CreatedAt: r.CreatedAt}
}

// Reconciliations lists reconciliations, latest statement first.
func (s *Service) Reconciliations(ctx context.Context, p *auth.Principal, accountID *uuid.UUID) ([]Reconciliation, error) {
	out := []Reconciliation{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RcList(ctx, sqlc.RcListParams{TenantID: p.TenantID, AccountID: accountID})
		for _, r := range rows {
			out = append(out, toRecon(r))
		}
		return err
	})
	return out, err
}

func (s *Service) reconciliation(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (ReconciliationDetail, error) {
	r, err := q.RcGet(ctx, sqlc.RcGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return ReconciliationDetail{}, errReconciliation
	} else if err != nil {
		return ReconciliationDetail{}, err
	}
	out := ReconciliationDetail{Reconciliation: Reconciliation{ID: r.ID, AccountID: r.AccountID,
		AccountCode: r.AccountCode, AccountName: r.AccountName, StatementDate: fromPG(r.StatementDate),
		StatementBalanceMinor: r.StatementBalanceMinor, OpeningBalanceMinor: r.OpeningBalanceMinor, Status: r.Status,
		CompletedAt: r.CompletedAt, CreatedAt: r.CreatedAt}, Lines: []ReconLine{}}
	lines, err := q.RcLines(ctx, sqlc.RcLinesParams{TenantID: p.TenantID, AccountID: r.AccountID,
		StatementDate: r.StatementDate, ReconciliationID: id})
	if err != nil {
		return out, err
	}
	if len(lines) > ledgerLimit {
		lines, out.Truncated = lines[:ledgerLimit], true
	}
	for _, l := range lines {
		// A completed reconciliation shows only what it cleared.
		if r.Status == "completed" && !l.Cleared {
			continue
		}
		out.Lines = append(out.Lines, ReconLine{ID: l.ID, EntryID: l.EntryID, Number: l.Number, Date: fromPG(l.Date),
			SourceType: l.SourceType, Memo: l.Memo, DebitMinor: l.DebitMinor, CreditMinor: l.CreditMinor, Cleared: l.Cleared})
		if l.Cleared {
			out.ClearedCount++
			out.ClearedDebitMinor += l.DebitMinor
			out.ClearedCreditMinor += l.CreditMinor
		} else {
			out.UnclearedDebitMinor += l.DebitMinor
			out.UnclearedCreditMinor += l.CreditMinor
		}
	}
	out.ClearedBalance = r.OpeningBalanceMinor + out.ClearedDebitMinor - out.ClearedCreditMinor
	out.DifferenceMinor = r.StatementBalanceMinor - out.ClearedBalance
	return out, nil
}

// Reconciliation returns a reconciliation with its lines.
func (s *Service) Reconciliation(ctx context.Context, p *auth.Principal, id uuid.UUID) (ReconciliationDetail, error) {
	var out ReconciliationDetail
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.reconciliation(ctx, q, p, id)
		return err
	})
	return out, err
}

// lastCompleted is the account's latest completed reconciliation, if any.
func lastCompleted(ctx context.Context, q *sqlc.Queries, tenantID, accountID uuid.UUID) (*sqlc.BankReconciliation, error) {
	r, err := q.RcLastCompleted(ctx, sqlc.RcLastCompletedParams{TenantID: tenantID, AccountID: accountID})
	if database.IsNoRows(err) {
		return nil, nil
	}
	return &r, err
}

// StartReconciliation opens a reconciliation for a statement (one open per account; 409 reconciliation_open).
func (s *Service) StartReconciliation(ctx context.Context, p *auth.Principal, in reconRequest, m audit.Meta) (ReconciliationDetail, error) {
	if in.AccountID == "" {
		return ReconciliationDetail{}, fieldErr("account_id", "required", "Choose a bank or cash account.")
	}
	date, err := parseDate("statement_date", in.StatementDate)
	if err != nil {
		return ReconciliationDetail{}, err
	}
	var out ReconciliationDetail
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		acct, err := moneyAccount(ctx, q, p.TenantID, uuid.MustParse(in.AccountID), "account_id")
		if err != nil {
			return err
		}
		last, err := lastCompleted(ctx, q, p.TenantID, acct.ID)
		if err != nil {
			return err
		}
		var opening int64
		if last != nil {
			if !date.After(last.StatementDate.Time) {
				return fieldErr("statement_date", "not_after_last",
					"Choose a date after the last reconciled statement ("+last.StatementDate.Time.Format(time.DateOnly)+").")
			}
			opening = last.StatementBalanceMinor
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.RcInsert(ctx, sqlc.RcInsertParams{ID: id, TenantID: p.TenantID, AccountID: acct.ID,
			StatementDate: pgDate(date), StatementBalanceMinor: in.StatementBalanceMinor, OpeningBalanceMinor: opening,
			CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.reconciliation(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.reconciliation.start", "bank_reconciliation", id, nil, nil,
			map[string]any{"account": acct.Name, "statement_date": in.StatementDate,
				"statement_balance_minor": in.StatementBalanceMinor}, m)
	})
	if _, dup := database.IsUniqueViolation(err); dup {
		return out, apperr.Conflict("reconciliation_open", "This account already has an open reconciliation.")
	}
	return out, err
}

func (s *Service) lockOpenRecon(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, verb string) (sqlc.BankReconciliation, error) {
	r, err := q.RcLock(ctx, sqlc.RcLockParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return r, errReconciliation
	} else if err != nil {
		return r, err
	}
	if r.Status != "open" {
		return r, apperr.Conflict("invalid_status", "A completed reconciliation can't be "+verb+".")
	}
	return r, nil
}

// UpdateReconciliation changes the statement date or balance; lines after a new date drop out.
func (s *Service) UpdateReconciliation(ctx context.Context, p *auth.Principal, id uuid.UUID, in reconRequest, m audit.Meta) (ReconciliationDetail, error) {
	date, err := parseDate("statement_date", in.StatementDate)
	if err != nil {
		return ReconciliationDetail{}, err
	}
	var out ReconciliationDetail
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockOpenRecon(ctx, q, p, id, "changed")
		if err != nil {
			return err
		}
		last, err := lastCompleted(ctx, q, p.TenantID, cur.AccountID)
		if err != nil {
			return err
		}
		if last != nil && !date.After(last.StatementDate.Time) {
			return fieldErr("statement_date", "not_after_last", "Choose a date after the last reconciled statement.")
		}
		if err := q.RcUpdate(ctx, sqlc.RcUpdateParams{StatementDate: pgDate(date),
			StatementBalanceMinor: in.StatementBalanceMinor, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := q.RcUnclearAfter(ctx, sqlc.RcUnclearAfterParams{TenantID: p.TenantID, ReconciliationID: id,
			StatementDate: pgDate(date)}); err != nil {
			return err
		}
		if out, err = s.reconciliation(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.reconciliation.update", "bank_reconciliation", id, nil,
			map[string]any{"statement_date": fromPG(cur.StatementDate), "statement_balance_minor": cur.StatementBalanceMinor},
			map[string]any{"statement_date": in.StatementDate, "statement_balance_minor": in.StatementBalanceMinor}, m)
	})
	return out, err
}

func parseIDs(field string, in []string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(in))
	for _, s := range in {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, fieldErr(field, "invalid", "Line ids must be UUIDs.")
		}
		out = append(out, id)
	}
	return out, nil
}

// TickReconciliation clears and unclears lines; each must be a posted line on the account up to the statement
// date that no other reconciliation cleared (409 line_cleared).
func (s *Service) TickReconciliation(ctx context.Context, p *auth.Principal, id uuid.UUID, in reconItemsRequest) (ReconciliationDetail, error) {
	clear, err := parseIDs("clear", in.Clear)
	if err != nil {
		return ReconciliationDetail{}, err
	}
	unclear, err := parseIDs("unclear", in.Unclear)
	if err != nil {
		return ReconciliationDetail{}, err
	}
	var out ReconciliationDetail
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockOpenRecon(ctx, q, p, id, "changed")
		if err != nil {
			return err
		}
		if len(clear) > 0 {
			rows, err := q.RcLineAccounts(ctx, sqlc.RcLineAccountsParams{TenantID: p.TenantID, Ids: clear})
			if err != nil {
				return err
			}
			if len(rows) != len(clear) {
				return fieldErr("clear", "not_found", "Some lines weren't found.")
			}
			for _, r := range rows {
				if r.AccountID != cur.AccountID || r.Date.Time.After(cur.StatementDate.Time) ||
					(r.Status != "posted" && r.Status != "reversed") {
					return fieldErr("clear", "not_on_statement", "Only posted lines on this account up to the statement date can be cleared.")
				}
			}
			other, err := q.RcClearedOther(ctx, sqlc.RcClearedOtherParams{TenantID: p.TenantID, ReconciliationID: id, LineIds: clear})
			if err != nil {
				return err
			}
			if len(other) > 0 {
				return apperr.Conflict("line_cleared", "A line was already cleared in another reconciliation.")
			}
			if err := q.RcClear(ctx, sqlc.RcClearParams{TenantID: p.TenantID, ReconciliationID: id, LineIds: clear}); err != nil {
				return err
			}
		}
		if len(unclear) > 0 {
			if err := q.RcUnclear(ctx, sqlc.RcUnclearParams{TenantID: p.TenantID, ReconciliationID: id, LineIds: unclear}); err != nil {
				return err
			}
		}
		out, err = s.reconciliation(ctx, q, p, id)
		return err
	})
	return out, err
}

// CompleteReconciliation closes a reconciliation once the cleared balance equals the statement (422 not_balanced).
func (s *Service) CompleteReconciliation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (ReconciliationDetail, error) {
	var out ReconciliationDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.lockOpenRecon(ctx, q, p, id, "completed"); err != nil {
			return err
		}
		cur, err := s.reconciliation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if cur.DifferenceMinor != 0 {
			return apperr.Rule("not_balanced", "The cleared balance doesn't match the statement yet.")
		}
		if err := q.RcComplete(ctx, sqlc.RcCompleteParams{CompletedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.reconciliation(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.reconciliation.complete", "bank_reconciliation", id, nil,
			map[string]any{"status": "open"}, map[string]any{"status": "completed", "cleared": out.ClearedCount}, m)
	})
	return out, err
}

// DeleteReconciliation discards an open reconciliation and its ticks.
func (s *Service) DeleteReconciliation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := s.lockOpenRecon(ctx, q, p, id, "deleted")
		if err != nil {
			return err
		}
		if err := q.RcDelete(ctx, sqlc.RcDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.reconciliation.delete", "bank_reconciliation", id, nil,
			map[string]any{"statement_date": fromPG(cur.StatementDate)}, nil, m)
	})
}
