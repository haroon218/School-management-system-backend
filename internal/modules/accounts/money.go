package accounts

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

var errVendor = apperr.NotFound("Vendor")

// ── Bank and cash accounts (D054) ──

// MoneyAccount is a ledger account that holds money: a till or a bank account.
type MoneyAccount struct {
	ID            uuid.UUID `json:"id"`
	Code          string    `json:"code"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	BankName      *string   `json:"bank_name"`
	AccountNumber *string   `json:"account_number"`
	IsActive      bool      `json:"is_active"`
	BuiltIn       bool      `json:"built_in"`
	BalanceMinor  int64     `json:"balance_minor"`
}

type moneyRequest struct {
	Name          string  `json:"name" validate:"required,max=120"`
	Kind          string  `json:"kind" validate:"required,oneof=cash bank"`
	BankName      *string `json:"bank_name" validate:"omitempty,max=120"`
	AccountNumber *string `json:"account_number" validate:"omitempty,max=40"`
	IsActive      *bool   `json:"is_active"`
}

// MoneyAccounts lists bank and cash accounts with their balances (one branch's postings, or all).
func (s *Service) MoneyAccounts(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) ([]MoneyAccount, error) {
	out := []MoneyAccount{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = moneyAccounts(ctx, q, p.TenantID, branchID)
		return err
	})
	return out, err
}

func moneyAccounts(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, branchID *uuid.UUID) ([]MoneyAccount, error) {
	rows, err := q.AxMoneyAccounts(ctx, sqlc.AxMoneyAccountsParams{TenantID: tenantID, BranchID: branchID})
	out := make([]MoneyAccount, len(rows))
	for i, r := range rows {
		out[i] = MoneyAccount{ID: r.ID, Code: r.Code, Name: r.Name, Kind: r.MoneyKind, BankName: r.BankName,
			AccountNumber: r.AccountNumber, IsActive: r.IsActive, BuiltIn: r.SystemKey != nil, BalanceMinor: r.BalanceMinor}
	}
	return out, err
}

// SaveMoneyAccount adds a bank or cash account under "Cash and bank" (next free code) or edits one.
func (s *Service) SaveMoneyAccount(ctx context.Context, p *auth.Principal, id *uuid.UUID, in moneyRequest, m audit.Meta) (MoneyAccount, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return MoneyAccount{}, fieldErr("name", "required", "Enter a name.")
	}
	bank, number := trimPtr(in.BankName), trimPtr(in.AccountNumber)
	if in.Kind == "cash" {
		bank, number = nil, nil
	}
	var out MoneyAccount
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		active := in.IsActive == nil || *in.IsActive
		var aid uuid.UUID
		if id == nil {
			cash, err := s.systemAccount(ctx, q, p.TenantID, KeyCash)
			if err != nil {
				return err
			}
			c, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: cash})
			if err != nil {
				return err
			}
			code, err := nextChildCode(ctx, q, p.TenantID, c.ParentID, c.Code)
			if err != nil {
				return err
			}
			aid = uuid.Must(uuid.NewV7())
			if err := q.AcInsertAccount(ctx, sqlc.AcInsertAccountParams{ID: aid, TenantID: p.TenantID, ParentID: c.ParentID,
				Code: code, Name: name, Type: TypeAsset}); err != nil {
				return err
			}
		} else {
			aid = *id
			a, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: aid})
			if database.IsNoRows(err) || (err == nil && a.MoneyKind == nil) {
				return errAccount
			} else if err != nil {
				return err
			}
			if a.SystemKey != nil && !active {
				return apperr.Conflict("system_account", "Built-in accounts can't be deactivated.")
			}
			if err := q.AcUpdateAccount(ctx, sqlc.AcUpdateAccountParams{ParentID: a.ParentID, Code: a.Code, Name: name,
				IsGroup: false, IsActive: active, Description: a.Description, TenantID: p.TenantID, ID: aid}); err != nil {
				return err
			}
		}
		kind := in.Kind
		if err := q.AxSetMoney(ctx, sqlc.AxSetMoneyParams{MoneyKind: &kind, BankName: bank, AccountNumber: number,
			TenantID: p.TenantID, ID: aid}); err != nil {
			return err
		}
		list, err := moneyAccounts(ctx, q, p.TenantID, nil)
		if err != nil {
			return err
		}
		for _, a := range list {
			if a.ID == aid {
				out = a
			}
		}
		return s.audit(ctx, tx, p, "accounts.money_account.save", "account", aid, nil, nil, out, m)
	})
	if _, dup := database.IsUniqueViolation(err); dup {
		return out, apperr.Conflict("account_code_taken", "Another account already uses this code.")
	}
	return out, err
}

// nextChildCode is the next code after the siblings' highest numeric one (1110, 1120 → 1130).
func nextChildCode(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, parent *uuid.UUID, fallback string) (string, error) {
	if parent == nil {
		return fallback + "-1", nil
	}
	codes, err := q.AxChildCodes(ctx, sqlc.AxChildCodesParams{TenantID: tenantID, ParentID: parent})
	if err != nil {
		return "", err
	}
	high := 0
	taken := map[string]bool{}
	for _, c := range codes {
		taken[c] = true
		if n, err := strconv.Atoi(c); err == nil && n > high {
			high = n
		}
	}
	if high == 0 {
		high, _ = strconv.Atoi(fallback)
	}
	for n := high + 10; ; n++ {
		if c := strconv.Itoa(n); !taken[c] {
			if _, err := q.AcAccountByCode(ctx, sqlc.AcAccountByCodeParams{TenantID: tenantID, Code: c}); database.IsNoRows(err) {
				return c, nil
			} else if err != nil {
				return "", err
			}
		}
	}
}

// moneyAccount checks an account takes money in or out.
func moneyAccount(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID, field string) (sqlc.AcAccountRow, error) {
	a, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: tenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && a.MoneyKind == nil) {
		return a, fieldErr(field, "not_money", "Choose a bank or cash account.")
	} else if err != nil {
		return a, err
	}
	if !a.IsActive {
		return a, fieldErr(field, "inactive", a.Name+" is inactive.")
	}
	return a, nil
}

// ── Vendors ──

// Vendor is a supplier the school pays.
type Vendor struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Contact          *string   `json:"contact"`
	Phone            *string   `json:"phone"`
	Email            *string   `json:"email"`
	TaxNumber        *string   `json:"tax_number"`
	Address          *string   `json:"address"`
	IsActive         bool      `json:"is_active"`
	OutstandingMinor int64     `json:"outstanding_minor"`
}

type vendorRequest struct {
	Name      string  `json:"name" validate:"required,max=120"`
	Contact   *string `json:"contact" validate:"omitempty,max=120"`
	Phone     *string `json:"phone" validate:"omitempty,max=30"`
	Email     *string `json:"email" validate:"omitempty,email,max=254"`
	TaxNumber *string `json:"tax_number" validate:"omitempty,max=40"`
	Address   *string `json:"address" validate:"omitempty,max=300"`
	IsActive  *bool   `json:"is_active"`
}

// Vendors lists suppliers with what the school still owes each.
func (s *Service) Vendors(ctx context.Context, p *auth.Principal, search string, active *bool) ([]Vendor, error) {
	out := []Vendor{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var qq *string
		if search = strings.TrimSpace(search); search != "" {
			qq = &search
		}
		rows, err := q.AxVendors(ctx, sqlc.AxVendorsParams{TenantID: p.TenantID, Q: qq, Active: active})
		for _, r := range rows {
			out = append(out, Vendor{ID: r.ID, Name: r.Name, Contact: r.Contact, Phone: r.Phone, Email: r.Email,
				TaxNumber: r.TaxNumber, Address: r.Address, IsActive: r.IsActive, OutstandingMinor: r.OutstandingMinor})
		}
		return err
	})
	return out, err
}

// SaveVendor adds or edits a vendor; names are unique (409 vendor_exists).
func (s *Service) SaveVendor(ctx context.Context, p *auth.Principal, id *uuid.UUID, in vendorRequest, m audit.Meta) (Vendor, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Vendor{}, fieldErr("name", "required", "Enter a name.")
	}
	var out Vendor
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		vid := uuid.Must(uuid.NewV7())
		if id == nil {
			if err := q.AxInsertVendor(ctx, sqlc.AxInsertVendorParams{ID: vid, TenantID: p.TenantID, Name: name,
				Contact: trimPtr(in.Contact), Phone: trimPtr(in.Phone), Email: trimPtr(in.Email),
				TaxNumber: trimPtr(in.TaxNumber), Address: trimPtr(in.Address)}); err != nil {
				return err
			}
		} else {
			vid = *id
			if _, err := q.AxVendor(ctx, sqlc.AxVendorParams{TenantID: p.TenantID, ID: vid}); database.IsNoRows(err) {
				return errVendor
			} else if err != nil {
				return err
			}
			if err := q.AxUpdateVendor(ctx, sqlc.AxUpdateVendorParams{Name: name, Contact: trimPtr(in.Contact),
				Phone: trimPtr(in.Phone), Email: trimPtr(in.Email), TaxNumber: trimPtr(in.TaxNumber),
				Address: trimPtr(in.Address), IsActive: in.IsActive == nil || *in.IsActive, TenantID: p.TenantID, ID: vid}); err != nil {
				return err
			}
		}
		rows, err := q.AxVendors(ctx, sqlc.AxVendorsParams{TenantID: p.TenantID})
		for _, r := range rows {
			if r.ID == vid {
				out = Vendor{ID: r.ID, Name: r.Name, Contact: r.Contact, Phone: r.Phone, Email: r.Email,
					TaxNumber: r.TaxNumber, Address: r.Address, IsActive: r.IsActive, OutstandingMinor: r.OutstandingMinor}
			}
		}
		if err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.vendor.save", "vendor", vid, nil, nil, out, m)
	})
	if _, dup := database.IsUniqueViolation(err); dup {
		return out, apperr.Conflict("vendor_exists", "A vendor with this name already exists.")
	}
	return out, err
}
