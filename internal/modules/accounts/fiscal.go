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

// FiscalYear is an accounting year with its locked months.
type FiscalYear struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	StartDate     Date       `json:"start_date"`
	EndDate       Date       `json:"end_date"`
	Status        string     `json:"status"`
	LockedThrough Date       `json:"locked_through"`
	ClosedAt      *time.Time `json:"closed_at"`
	IsCurrent     bool       `json:"is_current"`
}

type fiscalYearRequest struct {
	Name      string `json:"name" validate:"required,max=40"`
	StartDate string `json:"start_date" validate:"required,datetime=2006-01-02"`
	EndDate   string `json:"end_date" validate:"required,datetime=2006-01-02"`
}

type lockRequest struct {
	// Through is the last locked day (a month end inside the year), or empty to unlock everything.
	Through string `json:"through" validate:"omitempty,datetime=2006-01-02"`
}

func toFiscalYear(y sqlc.FiscalYear, today time.Time) FiscalYear {
	return FiscalYear{ID: y.ID, Name: y.Name, StartDate: fromPG(y.StartDate), EndDate: fromPG(y.EndDate), Status: y.Status,
		LockedThrough: fromPG(y.LockedThrough), ClosedAt: y.ClosedAt,
		IsCurrent: !today.Before(y.StartDate.Time) && !today.After(y.EndDate.Time)}
}

// FiscalYears lists the years, newest first.
func (s *Service) FiscalYears(ctx context.Context, p *auth.Principal) ([]FiscalYear, error) {
	out := []FiscalYear{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.AcFiscalYears(ctx, p.TenantID)
		today := s.localToday(ctx, q, p.TenantID)
		for _, y := range rows {
			out = append(out, toFiscalYear(y, today))
		}
		return err
	})
	return out, err
}

func (s *Service) loadYear(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.FiscalYear, error) {
	y, err := q.AcLockFiscalYear(ctx, sqlc.AcLockFiscalYearParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return y, errFiscalYear
	}
	return y, err
}

// CreateFiscalYear adds a year of 1–18 months that starts on a 1st, ends on a month end and overlaps no other.
func (s *Service) CreateFiscalYear(ctx context.Context, p *auth.Principal, in fiscalYearRequest, m audit.Meta) (FiscalYear, error) {
	start, err := parseDate("start_date", in.StartDate)
	if err != nil {
		return FiscalYear{}, err
	}
	end, err := parseDate("end_date", in.EndDate)
	if err != nil {
		return FiscalYear{}, err
	}
	switch {
	case start.Day() != 1:
		return FiscalYear{}, fieldErr("start_date", "month_start", "A fiscal year starts on the 1st of a month.")
	case !end.Equal(monthEnd(end)):
		return FiscalYear{}, fieldErr("end_date", "month_end", "A fiscal year ends on the last day of a month.")
	case !end.After(start) || end.After(start.AddDate(0, 18, -1)):
		return FiscalYear{}, fieldErr("end_date", "range", "A fiscal year runs 1 to 18 months.")
	}
	var out FiscalYear
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		overlap, err := q.AcFiscalYearOverlaps(ctx, sqlc.AcFiscalYearOverlapsParams{TenantID: p.TenantID,
			StartDate: pgDate(start), EndDate: pgDate(end)})
		if err != nil {
			return err
		}
		if overlap {
			return apperr.Conflict("fiscal_year_overlap", "This overlaps another fiscal year.")
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.AcInsertFiscalYear(ctx, sqlc.AcInsertFiscalYearParams{ID: id, TenantID: p.TenantID,
			Name: in.Name, StartDate: pgDate(start), EndDate: pgDate(end), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		y, err := s.loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = toFiscalYear(y, s.localToday(ctx, q, p.TenantID))
		return s.audit(ctx, tx, p, "accounts.fiscal_year.create", "fiscal_year", id, nil, nil,
			map[string]any{"name": in.Name, "start_date": in.StartDate, "end_date": in.EndDate}, m)
	})
	return out, err
}

// LockThrough closes the books up to a month end (nothing can be posted on or before it) or, with an earlier
// day or none, reopens months. Locking needs every draft and pending voucher in those months decided first.
func (s *Service) LockThrough(ctx context.Context, p *auth.Principal, id uuid.UUID, in lockRequest, m audit.Meta) (FiscalYear, error) {
	var through *time.Time
	if in.Through != "" {
		t, err := parseDate("through", in.Through)
		if err != nil {
			return FiscalYear{}, err
		}
		if !t.Equal(monthEnd(t)) {
			return FiscalYear{}, fieldErr("through", "month_end", "Lock whole months: pick the last day of a month.")
		}
		through = &t
	}
	var out FiscalYear
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return apperr.Conflict("year_closed", y.Name+" is closed.")
		}
		arg := sqlc.AcSetLockParams{TenantID: p.TenantID, ID: id}
		if through != nil {
			if through.Before(y.StartDate.Time) || through.After(y.EndDate.Time) {
				return fieldErr("through", "range", "Pick a month inside "+y.Name+".")
			}
			if !y.LockedThrough.Valid || through.After(y.LockedThrough.Time) {
				n, err := q.AcOpenVouchers(ctx, sqlc.AcOpenVouchersParams{TenantID: p.TenantID,
					FromDate: y.StartDate, ToDate: pgDate(*through)})
				if err != nil {
					return err
				}
				if n > 0 {
					return apperr.Conflict("open_vouchers", "Approve, reject or delete the draft and pending vouchers in these months first.")
				}
			}
			arg.LockedThrough = pgDate(*through)
		}
		if err := q.AcSetLock(ctx, arg); err != nil {
			return err
		}
		ny, err := s.loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = toFiscalYear(ny, s.localToday(ctx, q, p.TenantID))
		return s.audit(ctx, tx, p, "accounts.fiscal_year.lock", "fiscal_year", id, nil,
			map[string]any{"locked_through": fromPG(y.LockedThrough)}, map[string]any{"locked_through": out.LockedThrough}, m)
	})
	return out, err
}

// CloseYear moves each branch's income and expense balances for the year into retained earnings with a closing
// journal on the last day, then locks and closes the year for good.
func (s *Service) CloseYear(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (FiscalYear, error) {
	var out FiscalYear
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return apperr.Conflict("year_closed", y.Name+" is already closed.")
		}
		if today := s.localToday(ctx, q, p.TenantID); !today.After(y.EndDate.Time) {
			return apperr.Rule("year_not_over", y.Name+" can be closed once it has ended.")
		}
		n, err := q.AcOpenVouchers(ctx, sqlc.AcOpenVouchersParams{TenantID: p.TenantID, FromDate: y.StartDate, ToDate: y.EndDate})
		if err != nil {
			return err
		}
		if n > 0 {
			return apperr.Conflict("open_vouchers", "Approve, reject or delete the draft and pending vouchers in this year first.")
		}
		re, err := q.AcAccountByKey(ctx, sqlc.AcAccountByKeyParams{TenantID: p.TenantID, SystemKey: ptr(KeyRetainedEarnings)})
		if err != nil {
			return apperr.Rule("no_retained_earnings", "The retained earnings account is missing from the chart.")
		}
		accts, err := q.AcAccounts(ctx, p.TenantID)
		if err != nil {
			return err
		}
		typ := map[uuid.UUID]string{}
		for _, a := range accts {
			typ[a.ID] = a.Type
		}
		branches, err := q.AcPostedBranches(ctx, sqlc.AcPostedBranchesParams{TenantID: p.TenantID, FromDate: y.StartDate, ToDate: y.EndDate})
		if err != nil {
			return err
		}
		var closings []string
		for _, b := range branches {
			bal, err := q.AcBalances(ctx, sqlc.AcBalancesParams{TenantID: p.TenantID, BranchID: &b,
				FromDate: y.StartDate, ToDate: y.EndDate})
			if err != nil {
				return err
			}
			lines := ClosingLines(bal, typ, re.ID)
			if len(lines) == 0 {
				continue
			}
			memo := "Closing " + y.Name
			_, number, err := s.Post(ctx, tx, p.TenantID, &p.UserID, entryIn{BranchID: b, Date: y.EndDate.Time,
				SourceType: "closing", SourceID: &y.ID, Memo: &memo, Lines: lines})
			if err != nil {
				return err
			}
			closings = append(closings, number)
		}
		if err := q.AcCloseYear(ctx, sqlc.AcCloseYearParams{ClosedBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		ny, err := s.loadYear(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = toFiscalYear(ny, s.localToday(ctx, q, p.TenantID))
		return s.audit(ctx, tx, p, "accounts.fiscal_year.close", "fiscal_year", id, nil, map[string]any{"status": "open"},
			map[string]any{"status": "closed", "closing_journals": closings}, m)
	})
	return out, err
}

func ptr[T any](v T) *T { return &v }

// ClosingLines zeroes every income and expense balance and puts the difference (the year's result) in retained
// earnings: a profit is credited, a loss debited. Nothing to close → no lines.
func ClosingLines(bal []sqlc.AcBalancesRow, typ map[uuid.UUID]string, retained uuid.UUID) []LineIn {
	var lines []LineIn
	var net int64 // debit − credit of the closing lines so far
	for _, b := range bal {
		t := typ[b.AccountID]
		if t != TypeIncome && t != TypeExpense {
			continue
		}
		d := b.DebitMinor - b.CreditMinor
		switch {
		case d > 0: // debit balance → credit it away
			lines = append(lines, LineIn{AccountID: b.AccountID, CreditMinor: d})
			net -= d
		case d < 0:
			lines = append(lines, LineIn{AccountID: b.AccountID, DebitMinor: -d})
			net -= d
		}
	}
	switch {
	case net > 0: // more debits than credits on the closing lines = profit
		lines = append(lines, LineIn{AccountID: retained, CreditMinor: net})
	case net < 0:
		lines = append(lines, LineIn{AccountID: retained, DebitMinor: -net})
	}
	if len(lines) < 2 {
		return nil
	}
	return lines
}
