package accounts

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Numbers gives posted journals a gap-free voucher number from School Setup (D019).
type Numbers interface {
	NextNumber(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind string, branchID *uuid.UUID) (string, error)
}

// Service is the general ledger.
type Service struct {
	db      *pgxpool.Pool
	clock   clock.Clock
	numbers Numbers
	// approvals runs bill and voucher workflows (H1); nil = single-step approval.
	approvals approval.Gate
}

var (
	errAccount    = apperr.NotFound("Account")
	errFiscalYear = apperr.NotFound("Fiscal year")
	errJournal    = apperr.NotFound("Journal")
	errBranch     = apperr.NotFound("Branch")
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

// Date is a calendar date serialised as YYYY-MM-DD (null when zero).
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD or null.
func (d Date) MarshalJSON() ([]byte, error) {
	if d.IsZero() {
		return []byte("null"), nil
	}
	return json.Marshal(d.Format(time.DateOnly))
}

func fromPG(d pgtype.Date) Date {
	if !d.Valid {
		return Date{}
	}
	return Date{d.Time}
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func trimPtr(s *string) *string {
	if s == nil {
		return nil
	}
	t := strings.TrimSpace(*s)
	if t == "" {
		return nil
	}
	return &t
}

func parseDate(field, v string) (time.Time, error) {
	t, err := time.Parse(time.DateOnly, v)
	if err != nil {
		return t, fieldErr(field, "date", "Must be a date (YYYY-MM-DD).")
	}
	return t, nil
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := s.ensureSetup(ctx, q, p.TenantID, &p.UserID); err != nil {
			return err
		}
		return fn(ctx, tx, q)
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

// localToday is the school's local date.
func (s *Service) localToday(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	now := s.clock.Now()
	if tz, err := q.AcTenantZone(ctx, tenantID); err == nil {
		if loc, err := time.LoadLocation(tz); err == nil {
			now = now.In(loc)
		}
	}
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (s *Service) startMonth(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) int {
	raw, err := q.AcSetting(ctx, sqlc.AcSettingParams{TenantID: tenantID, Key: "accounts.fiscal_year_start_month"})
	var m int
	if err != nil || json.Unmarshal(raw, &m) != nil || m < 1 || m > 12 {
		return 7
	}
	return m
}

// ensureSetup seeds the default chart and the current fiscal year the first time accounting is used (D052).
func (s *Service) ensureSetup(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, by *uuid.UUID) error {
	n, err := q.AcCountAccounts(ctx, tenantID)
	if err != nil || n > 0 {
		return err
	}
	ids := map[string]uuid.UUID{}
	for _, a := range defaultChart {
		id := uuid.Must(uuid.NewV7())
		ids[a.code] = id
		arg := sqlc.AcInsertAccountParams{ID: id, TenantID: tenantID, Code: a.code, Name: a.name, Type: a.typ, IsGroup: a.group}
		if a.parent != "" {
			pid := ids[a.parent]
			arg.ParentID = &pid
		}
		if a.key != "" {
			k := a.key
			arg.SystemKey = &k
		}
		if err := q.AcInsertAccount(ctx, arg); err != nil {
			return err
		}
		if a.key == KeyCash || a.key == KeyBank {
			if err := q.AxSetMoney(ctx, sqlc.AxSetMoneyParams{MoneyKind: &a.key, TenantID: tenantID, ID: id}); err != nil {
				return err
			}
		}
	}
	years, err := q.AcFiscalYears(ctx, tenantID)
	if err != nil || len(years) > 0 {
		return err
	}
	start, end, name := FiscalYearFor(s.localToday(ctx, q, tenantID), s.startMonth(ctx, q, tenantID))
	return q.AcInsertFiscalYear(ctx, sqlc.AcInsertFiscalYearParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
		Name: name, StartDate: pgDate(start), EndDate: pgDate(end), CreatedBy: by})
}

// ── Chart of accounts ──

// Account is a chart entry with its posted totals (groups include their children).
type Account struct {
	ID           uuid.UUID  `json:"id"`
	ParentID     *uuid.UUID `json:"parent_id"`
	Code         string     `json:"code"`
	Name         string     `json:"name"`
	Type         string     `json:"type"`
	IsGroup      bool       `json:"is_group"`
	SystemKey    *string    `json:"system_key"`
	IsActive     bool       `json:"is_active"`
	Description  *string    `json:"description"`
	Depth        int        `json:"depth"`
	Used         bool       `json:"used"`
	DebitMinor   int64      `json:"debit_minor"`
	CreditMinor  int64      `json:"credit_minor"`
	BalanceMinor int64      `json:"balance_minor"` // on the account's normal side
	MoneyKind    *string    `json:"money_kind"`    // cash | bank for bank and cash accounts (D054)
}

type accountRequest struct {
	ParentID    *string `json:"parent_id" validate:"omitempty,uuid"`
	Code        string  `json:"code" validate:"required,max=20"`
	Name        string  `json:"name" validate:"required,max=120"`
	Type        string  `json:"type" validate:"omitempty,oneof=asset liability equity income expense"`
	IsGroup     bool    `json:"is_group"`
	IsActive    *bool   `json:"is_active"`
	Description *string `json:"description" validate:"omitempty,max=300"`
}

// ChartFilter narrows the balances shown on the chart.
type ChartFilter struct {
	BranchID *uuid.UUID
	AsOf     *time.Time
}

func (s *Service) chart(ctx context.Context, q *sqlc.Queries, p *auth.Principal, f ChartFilter) ([]Account, error) {
	rows, err := q.AcAccounts(ctx, p.TenantID)
	if err != nil {
		return nil, err
	}
	arg := sqlc.AcBalancesParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID}
	if f.AsOf != nil {
		d := pgDate(*f.AsOf)
		arg.ToDate = d
	}
	bal, err := q.AcBalances(ctx, arg)
	if err != nil {
		return nil, err
	}
	totals := map[uuid.UUID]sqlc.AcBalancesRow{}
	for _, b := range bal {
		totals[b.AccountID] = b
	}
	nodes := make([]Node, len(rows))
	byID := map[uuid.UUID]sqlc.AcAccountsRow{}
	for i, r := range rows {
		byID[r.ID] = r
		t := totals[r.ID]
		nodes[i] = Node{ID: r.ID, ParentID: r.ParentID, Code: r.Code, Type: r.Type, IsGroup: r.IsGroup,
			DebitMinor: t.DebitMinor, CreditMinor: t.CreditMinor}
	}
	out := make([]Account, 0, len(rows))
	for _, n := range Rollup(nodes) {
		r := byID[n.ID]
		out = append(out, Account{ID: r.ID, ParentID: r.ParentID, Code: r.Code, Name: r.Name, Type: r.Type,
			IsGroup: r.IsGroup, SystemKey: r.SystemKey, IsActive: r.IsActive, Description: r.Description, Depth: n.Depth, MoneyKind: r.MoneyKind,
			Used: r.Used, DebitMinor: n.DebitMinor, CreditMinor: n.CreditMinor,
			BalanceMinor: Balance(r.Type, n.DebitMinor, n.CreditMinor)})
	}
	return out, nil
}

// Chart lists the chart of accounts as a depth-first tree with balances.
func (s *Service) Chart(ctx context.Context, p *auth.Principal, f ChartFilter) ([]Account, error) {
	var out []Account
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.chart(ctx, q, p, f)
		return err
	})
	return out, err
}

func validCode(c string) bool {
	if c == "" || len(c) > 20 {
		return false
	}
	for _, r := range c {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-') {
			return false
		}
	}
	return true
}

// SaveAccount adds (id nil) or edits an account. A child takes its parent's type and the parent must be a group.
func (s *Service) SaveAccount(ctx context.Context, p *auth.Principal, id *uuid.UUID, in accountRequest, m audit.Meta) (Account, error) {
	code := strings.ToUpper(strings.TrimSpace(in.Code))
	if !validCode(code) {
		return Account{}, fieldErr("code", "format", "Use up to 20 letters, digits, dots or dashes.")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Account{}, fieldErr("name", "required", "Enter a name.")
	}
	var out Account
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var parent *sqlc.AcAccountRow
		if in.ParentID != nil {
			pr, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: uuid.MustParse(*in.ParentID)})
			if database.IsNoRows(err) {
				return fieldErr("parent_id", "not_found", "The parent account doesn't exist.")
			} else if err != nil {
				return err
			}
			if !pr.IsGroup {
				return fieldErr("parent_id", "not_group", "Only a group account can have accounts under it.")
			}
			parent = &pr
		}
		typ := in.Type
		if parent != nil {
			typ = parent.Type
		} else if typ == "" {
			return fieldErr("type", "required", "Choose a type for a top-level account.")
		}
		var before *sqlc.AcAccountRow
		if id != nil {
			cur, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: *id})
			if database.IsNoRows(err) {
				return errAccount
			} else if err != nil {
				return err
			}
			before = &cur
			if typ != cur.Type {
				return apperr.Conflict("type_change", "An account can't move to a different type.")
			}
			switch {
			case !cur.IsGroup && in.IsGroup && (cur.Used || cur.SystemKey != nil):
				return apperr.Conflict("group_change", "An account with journal lines can't become a group.")
			case cur.IsGroup && !in.IsGroup && s.hasChildren(ctx, q, p.TenantID, *id):
				return apperr.Conflict("group_change", "Move the accounts under this group first.")
			}
			if cur.SystemKey != nil && in.IsActive != nil && !*in.IsActive {
				return apperr.Conflict("system_account", "Built-in accounts can't be deactivated.")
			}
			// No cycles: the new parent can't be the account or one of its descendants.
			for a := parent; a != nil; {
				if a.ID == *id {
					return fieldErr("parent_id", "cycle", "An account can't sit under itself.")
				}
				if a.ParentID == nil {
					break
				}
				next, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: *a.ParentID})
				if err != nil {
					break
				}
				a = &next
			}
		}
		var pid *uuid.UUID
		if parent != nil {
			pid = &parent.ID
		}
		active := true
		if in.IsActive != nil {
			active = *in.IsActive
		}
		var err error
		target := uuid.Must(uuid.NewV7())
		if before == nil {
			err = q.AcInsertAccount(ctx, sqlc.AcInsertAccountParams{ID: target, TenantID: p.TenantID, ParentID: pid,
				Code: code, Name: name, Type: typ, IsGroup: in.IsGroup, Description: trimPtr(in.Description)})
		} else {
			target = *id
			err = q.AcUpdateAccount(ctx, sqlc.AcUpdateAccountParams{ParentID: pid, Code: code, Name: name,
				IsGroup: in.IsGroup, IsActive: active, Description: trimPtr(in.Description), TenantID: p.TenantID, ID: target})
		}
		if _, dup := database.IsUniqueViolation(err); dup {
			return apperr.Conflict("account_code_taken", "Another account already uses this code.")
		} else if err != nil {
			return err
		}
		chart, err := s.chart(ctx, q, p, ChartFilter{})
		if err != nil {
			return err
		}
		for _, a := range chart {
			if a.ID == target {
				out = a
			}
		}
		action := "accounts.account.create"
		var prev any
		if before != nil {
			action, prev = "accounts.account.update", map[string]any{"code": before.Code, "name": before.Name,
				"parent_id": before.ParentID, "is_active": before.IsActive}
		}
		return s.audit(ctx, tx, p, action, "account", target, nil, prev,
			map[string]any{"code": code, "name": name, "type": typ, "parent_id": pid, "is_group": in.IsGroup, "is_active": active}, m)
	})
	return out, err
}

func (s *Service) hasChildren(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID) bool {
	rows, err := q.AcAccounts(ctx, tenantID)
	if err != nil {
		return true
	}
	for _, r := range rows {
		if r.ParentID != nil && *r.ParentID == id {
			return true
		}
	}
	return false
}

// DeleteAccount removes an unused, non-system account with nothing under it.
func (s *Service) DeleteAccount(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) {
			return errAccount
		} else if err != nil {
			return err
		}
		switch {
		case a.SystemKey != nil:
			return apperr.Conflict("system_account", "Built-in accounts can't be deleted.")
		case a.Used:
			return apperr.Conflict("account_in_use", "This account has journal lines; deactivate it instead.")
		case s.hasChildren(ctx, q, p.TenantID, id):
			return apperr.Conflict("account_has_children", "Move or delete the accounts under it first.")
		}
		if err := q.AcDeleteAccount(ctx, sqlc.AcDeleteAccountParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.account.delete", "account", id, nil,
			map[string]any{"code": a.Code, "name": a.Name}, nil, m)
	})
}
