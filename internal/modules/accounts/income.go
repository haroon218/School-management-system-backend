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
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Other income (D054): money received outside fees — hall rent, donations, scrap sales. A receipt posts at once
// (Dr bank or cash / Cr the income account), numbered INC- per branch; voiding reverses it on the next open day.

var errIncome = apperr.NotFound("Income receipt")

// Income is an other-income receipt.
type Income struct {
	ID                uuid.UUID `json:"id"`
	Number            string    `json:"number"`
	ReceivedOn        Date      `json:"received_on"`
	BranchID          uuid.UUID `json:"branch_id"`
	BranchName        string    `json:"branch_name"`
	IncomeAccountID   uuid.UUID `json:"income_account_id"`
	IncomeAccountCode string    `json:"income_account_code"`
	IncomeAccountName string    `json:"income_account_name"`
	MoneyAccountID    uuid.UUID `json:"money_account_id"`
	MoneyAccountName  string    `json:"money_account_name"`
	AmountMinor       int64     `json:"amount_minor"`
	ReceivedFrom      *string   `json:"received_from"`
	Reference         *string   `json:"reference"`
	Memo              *string   `json:"memo"`
	Status            string    `json:"status"`
	JournalNumber     *string   `json:"journal_number"`
	CreatedAt         time.Time `json:"created_at"`
}

type incomeRequest struct {
	BranchID        string  `json:"branch_id" validate:"required,uuid"`
	ReceivedOn      string  `json:"received_on" validate:"required,datetime=2006-01-02"`
	IncomeAccountID string  `json:"income_account_id" validate:"required,uuid"`
	MoneyAccountID  string  `json:"money_account_id" validate:"required,uuid"`
	AmountMinor     int64   `json:"amount_minor" validate:"min=1"`
	ReceivedFrom    *string `json:"received_from" validate:"omitempty,max=120"`
	Reference       *string `json:"reference" validate:"omitempty,max=60"`
	Memo            *string `json:"memo" validate:"omitempty,max=500"`
}

// IncomeFilter narrows the income list.
type IncomeFilter struct {
	BranchID  *uuid.UUID
	AccountID *uuid.UUID
	From, To  *time.Time
	Q         string
}

func toIncome(r sqlc.AxIncomesRow) Income {
	return Income{ID: r.ID, Number: r.Number, ReceivedOn: fromPG(r.ReceivedOn), BranchID: r.BranchID,
		BranchName: r.BranchName, IncomeAccountID: r.IncomeAccountID, IncomeAccountCode: r.IncomeAccountCode,
		IncomeAccountName: r.IncomeAccountName, MoneyAccountID: r.MoneyAccountID, MoneyAccountName: r.MoneyAccountName,
		AmountMinor: r.AmountMinor, ReceivedFrom: r.ReceivedFrom, Reference: r.Reference, Memo: r.Memo,
		Status: r.Status, JournalNumber: r.JournalNumber, CreatedAt: r.CreatedAt}
}

func (s *Service) income(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Income, error) {
	rows, err := q.AxIncomes(ctx, sqlc.AxIncomesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, OnlyID: &id, Lim: 1})
	if err != nil {
		return Income{}, err
	}
	if len(rows) == 0 {
		return Income{}, errIncome
	}
	return toIncome(rows[0]), nil
}

// Incomes lists receipts newest first, keyset-paginated by (date, id).
func (s *Service) Incomes(ctx context.Context, p *auth.Principal, f IncomeFilter, page httpx.PageParams) ([]Income, httpx.ListMeta, error) {
	arg := sqlc.AxIncomesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID,
		AccountID: f.AccountID, Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Q != "" {
		arg.Q = &f.Q
	}
	if f.From != nil {
		arg.FromDate = pgDate(*f.From)
	}
	if f.To != nil {
		arg.ToDate = pgDate(*f.To)
	}
	if page.Cursor != nil {
		arg.CursorDate, arg.CursorID = pgDate(page.Cursor.T), &page.Cursor.ID
	}
	out := []Income{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AxIncomes(ctx, arg)
		for _, r := range rows {
			out = append(out, toIncome(r))
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.ReceivedOn.Time, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// CreateIncome records and posts a receipt.
func (s *Service) CreateIncome(ctx context.Context, p *auth.Principal, in incomeRequest, m audit.Meta) (Income, error) {
	on, err := parseDate("received_on", in.ReceivedOn)
	if err != nil {
		return Income{}, err
	}
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Income{}, errBranch
	}
	var out Income
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		acct, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: uuid.MustParse(in.IncomeAccountID)})
		switch {
		case database.IsNoRows(err):
			return fieldErr("income_account_id", "not_found", "Choose an income account.")
		case err != nil:
			return err
		case acct.Type != TypeIncome || acct.IsGroup:
			return fieldErr("income_account_id", "not_income", "Choose an income account (not a group).")
		case !acct.IsActive:
			return fieldErr("income_account_id", "inactive", acct.Name+" is inactive.")
		}
		money, err := moneyAccount(ctx, q, p.TenantID, uuid.MustParse(in.MoneyAccountID), "money_account_id")
		if err != nil {
			return err
		}
		number, err := s.numbers.NextNumber(ctx, tx, p.TenantID, "income", &branchID)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		memo := trimPtr(in.Memo)
		if memo == nil {
			m := "Income " + number
			if from := trimPtr(in.ReceivedFrom); from != nil {
				m += " · " + *from
			}
			memo = &m
		}
		jid, _, err := s.Post(ctx, tx, p.TenantID, &p.UserID, entryIn{BranchID: branchID, Date: on, SourceType: "income",
			SourceID: &id, Memo: memo, Lines: []LineIn{
				{AccountID: money.ID, DebitMinor: in.AmountMinor}, {AccountID: acct.ID, CreditMinor: in.AmountMinor}}})
		if err != nil {
			return err
		}
		if err := q.AxInsertIncome(ctx, sqlc.AxInsertIncomeParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			Number: number, ReceivedOn: pgDate(on), IncomeAccountID: acct.ID, MoneyAccountID: money.ID,
			AmountMinor: in.AmountMinor, ReceivedFrom: trimPtr(in.ReceivedFrom), Reference: trimPtr(in.Reference),
			Memo: trimPtr(in.Memo), JournalEntryID: &jid, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.income(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.income.create", "income_receipt", id, &branchID, nil,
			map[string]any{"number": number, "amount_minor": in.AmountMinor, "account": acct.Name}, m)
	})
	return out, err
}

// VoidIncome reverses a receipt's posting on the next open day.
func (s *Service) VoidIncome(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Income, error) {
	var out Income
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		cur, err := q.AxLockIncome(ctx, sqlc.AxLockIncomeParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(cur.BranchID)) {
			return errIncome
		} else if err != nil {
			return err
		}
		if cur.Status != "posted" {
			return apperr.Conflict("invalid_status", "This receipt is already void.")
		}
		if err := s.ReverseAuto(ctx, tx, p.TenantID, &p.UserID, "income", id, "income", s.clock.Now(),
			"Void of income "+cur.Number); err != nil {
			return err
		}
		if err := q.AxVoidIncome(ctx, sqlc.AxVoidIncomeParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.income(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.income.void", "income_receipt", id, &cur.BranchID,
			map[string]any{"status": "posted"}, map[string]any{"status": "void"}, m)
	})
	return out, err
}
