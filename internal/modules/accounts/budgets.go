package accounts

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Budgets (D055): an annual amount per income or expense account for a fiscal year, for the whole school or
// one branch. Variance compares actuals (closing entries left out) with the budget pro-rated by days elapsed.

var errBudget = apperr.NotFound("Budget")

// Budget is a budget's header.
type Budget struct {
	ID             uuid.UUID  `json:"id"`
	FiscalYearID   uuid.UUID  `json:"fiscal_year_id"`
	FiscalYearName string     `json:"fiscal_year_name"`
	BranchID       *uuid.UUID `json:"branch_id"`
	BranchName     *string    `json:"branch_name"`
	Name           string     `json:"name"`
	Notes          *string    `json:"notes"`
	TotalMinor     int64      `json:"total_minor"`
	LineCount      int32      `json:"line_count"`
	CreatedAt      time.Time  `json:"created_at"`
}

// BudgetLine is one account's annual amount.
type BudgetLine struct {
	AccountID   uuid.UUID `json:"account_id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Type        string    `json:"type"`
	AmountMinor int64     `json:"amount_minor"`
}

// BudgetDetail is a budget with its lines.
type BudgetDetail struct {
	Budget
	Lines []BudgetLine `json:"lines"`
}

type budgetLineRequest struct {
	AccountID   string `json:"account_id" validate:"required,uuid"`
	AmountMinor int64  `json:"amount_minor" validate:"min=0"`
}

type budgetRequest struct {
	FiscalYearID string              `json:"fiscal_year_id" validate:"required,uuid"`
	BranchID     *string             `json:"branch_id" validate:"omitempty,uuid"`
	Name         string              `json:"name" validate:"required,max=120"`
	Notes        *string             `json:"notes" validate:"omitempty,max=500"`
	Lines        []budgetLineRequest `json:"lines" validate:"max=500,dive"`
}

// VarianceRow is one budget line against actuals.
type VarianceRow struct {
	BudgetLine
	BudgetToDateMinor int64 `json:"budget_to_date_minor"`
	ActualMinor       int64 `json:"actual_minor"`
	// VarianceMinor is favourable when positive: spent less (expense) or earned more (income) than budgeted to date.
	VarianceMinor int64 `json:"variance_minor"`
	// UsedPct is actual as a whole percentage of the annual budget (0 when nothing is budgeted).
	UsedPct int64 `json:"used_pct"`
}

// VarianceTotals sums a type's rows.
type VarianceTotals struct {
	BudgetMinor       int64 `json:"budget_minor"`
	BudgetToDateMinor int64 `json:"budget_to_date_minor"`
	ActualMinor       int64 `json:"actual_minor"`
	VarianceMinor     int64 `json:"variance_minor"`
}

// Variance is a budget against actuals from the year's start to a day.
type Variance struct {
	Budget   Budget         `json:"budget"`
	From     Date           `json:"from"`
	To       Date           `json:"to"`
	DaysGone int            `json:"days_elapsed"`
	Days     int            `json:"days_in_year"`
	Rows     []VarianceRow  `json:"rows"`
	Income   VarianceTotals `json:"income"`
	Expenses VarianceTotals `json:"expenses"`
}

func toBudget(r sqlc.BgBudgetsRow) Budget {
	return Budget{ID: r.ID, FiscalYearID: r.FiscalYearID, FiscalYearName: r.FiscalYearName, BranchID: r.BranchID,
		BranchName: r.BranchName, Name: r.Name, Notes: r.Notes, TotalMinor: r.TotalMinor, LineCount: r.LineCount,
		CreatedAt: r.CreatedAt}
}

// Budgets lists budgets, newest fiscal year first.
func (s *Service) Budgets(ctx context.Context, p *auth.Principal, fiscalYearID *uuid.UUID) ([]Budget, error) {
	out := []Budget{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.BgBudgets(ctx, sqlc.BgBudgetsParams{TenantID: p.TenantID, FiscalYearID: fiscalYearID})
		for _, r := range rows {
			if r.BranchID == nil || p.CanAccessBranch(*r.BranchID) {
				out = append(out, toBudget(r))
			}
		}
		return err
	})
	return out, err
}

func (s *Service) budget(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (BudgetDetail, sqlc.BgBudgetRow, error) {
	b, err := q.BgBudget(ctx, sqlc.BgBudgetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && b.BranchID != nil && !p.CanAccessBranch(*b.BranchID)) {
		return BudgetDetail{}, b, errBudget
	} else if err != nil {
		return BudgetDetail{}, b, err
	}
	lines, err := q.BgLines(ctx, sqlc.BgLinesParams{TenantID: p.TenantID, BudgetID: id})
	out := BudgetDetail{Budget: Budget{ID: b.ID, FiscalYearID: b.FiscalYearID, FiscalYearName: b.FiscalYearName,
		BranchID: b.BranchID, BranchName: b.BranchName, Name: b.Name, Notes: b.Notes, CreatedAt: b.CreatedAt,
		LineCount: int32(len(lines))}, Lines: []BudgetLine{}} //nolint:gosec // ≤ 500
	for _, l := range lines {
		out.Lines = append(out.Lines, BudgetLine(l))
		out.TotalMinor += l.AmountMinor
	}
	return out, b, err
}

// Budget returns a budget with its lines.
func (s *Service) Budget(ctx context.Context, p *auth.Principal, id uuid.UUID) (BudgetDetail, error) {
	var out BudgetDetail
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, _, err = s.budget(ctx, q, p, id)
		return err
	})
	return out, err
}

// checkBudget validates the year, branch and lines (income or expense posting accounts, each once).
func checkBudget(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in budgetRequest) (uuid.UUID, *uuid.UUID, error) {
	fy := uuid.MustParse(in.FiscalYearID)
	if _, err := q.AcLockFiscalYear(ctx, sqlc.AcLockFiscalYearParams{TenantID: p.TenantID, ID: fy}); database.IsNoRows(err) {
		return fy, nil, fieldErr("fiscal_year_id", "not_found", "Choose a fiscal year.")
	} else if err != nil {
		return fy, nil, err
	}
	var branch *uuid.UUID
	if in.BranchID != nil && *in.BranchID != "" {
		b := uuid.MustParse(*in.BranchID)
		if !p.CanAccessBranch(b) {
			return fy, nil, errBranch
		}
		branch = &b
	}
	seen := map[string]bool{}
	for i, l := range in.Lines {
		field := "lines[" + strconv.Itoa(i) + "].account_id"
		if seen[l.AccountID] {
			return fy, nil, fieldErr(field, "duplicate", "Each account appears once in a budget.")
		}
		seen[l.AccountID] = true
		a, err := q.AcAccount(ctx, sqlc.AcAccountParams{TenantID: p.TenantID, ID: uuid.MustParse(l.AccountID)})
		if database.IsNoRows(err) {
			return fy, nil, fieldErr(field, "not_found", "Choose an account.")
		} else if err != nil {
			return fy, nil, err
		}
		if (a.Type != TypeIncome && a.Type != TypeExpense) || a.IsGroup {
			return fy, nil, fieldErr(field, "not_budgetable", "Budget income and expense accounts (not groups).")
		}
	}
	return fy, branch, nil
}

// SaveBudget creates or replaces a budget; names are unique within a fiscal year (409 budget_exists).
func (s *Service) SaveBudget(ctx context.Context, p *auth.Principal, id *uuid.UUID, in budgetRequest, m audit.Meta) (BudgetDetail, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return BudgetDetail{}, fieldErr("name", "required", "Enter a name.")
	}
	var out BudgetDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		fy, branch, err := checkBudget(ctx, q, p, in)
		if err != nil {
			return err
		}
		bid := uuid.Must(uuid.NewV7())
		if id == nil {
			err = q.BgInsertBudget(ctx, sqlc.BgInsertBudgetParams{ID: bid, TenantID: p.TenantID, FiscalYearID: fy,
				BranchID: branch, Name: name, Notes: trimPtr(in.Notes), CreatedBy: &p.UserID})
		} else {
			bid = *id
			if _, _, err := s.budget(ctx, q, p, bid); err != nil {
				return err
			}
			err = q.BgUpdateBudget(ctx, sqlc.BgUpdateBudgetParams{FiscalYearID: fy, BranchID: branch, Name: name,
				Notes: trimPtr(in.Notes), TenantID: p.TenantID, ID: bid})
			if err == nil {
				err = q.BgDeleteLines(ctx, sqlc.BgDeleteLinesParams{TenantID: p.TenantID, BudgetID: bid})
			}
		}
		if err != nil {
			return err
		}
		for _, l := range in.Lines {
			if err := q.BgInsertLine(ctx, sqlc.BgInsertLineParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				BudgetID: bid, AccountID: uuid.MustParse(l.AccountID), AmountMinor: l.AmountMinor}); err != nil {
				return err
			}
		}
		if out, _, err = s.budget(ctx, q, p, bid); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.budget.save", "budget", bid, branch, nil,
			map[string]any{"name": name, "total_minor": out.TotalMinor, "lines": len(out.Lines)}, m)
	})
	if _, dup := database.IsUniqueViolation(err); dup {
		return out, apperr.Conflict("budget_exists", "A budget with this name already exists for that year.")
	}
	return out, err
}

// DeleteBudget removes a budget.
func (s *Service) DeleteBudget(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		b, _, err := s.budget(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.BgDeleteBudget(ctx, sqlc.BgDeleteBudgetParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "accounts.budget.delete", "budget", id, b.BranchID,
			map[string]any{"name": b.Name, "total_minor": b.TotalMinor}, nil, m)
	})
}

// BudgetVariance compares a budget with actuals from the year's start to a day (default today, within the year).
func (s *Service) BudgetVariance(ctx context.Context, p *auth.Principal, id uuid.UUID, to *time.Time) (Variance, error) {
	var out Variance
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		b, row, err := s.budget(ctx, q, p, id)
		if err != nil {
			return err
		}
		start, end := row.StartDate.Time, row.EndDate.Time
		day := s.localToday(ctx, q, p.TenantID)
		if to != nil {
			day = *to
		}
		if day.After(end) {
			day = end
		}
		days := int(end.Sub(start).Hours()/24) + 1
		gone := 0
		if !day.Before(start) {
			gone = int(day.Sub(start).Hours()/24) + 1
		}
		var bal []sqlc.RpBalancesRow
		if gone > 0 {
			if bal, err = s.balances(ctx, q, p, b.BranchID, &start, day, true); err != nil {
				return err
			}
		}
		actual := map[uuid.UUID]sqlc.RpBalancesRow{}
		for _, r := range bal {
			actual[r.AccountID] = r
		}
		out = Variance{Budget: b.Budget, From: Date{start}, To: Date{day}, DaysGone: gone, Days: days, Rows: []VarianceRow{}}
		for _, l := range b.Lines {
			a := actual[l.AccountID]
			r := VarianceRow{BudgetLine: l, BudgetToDateMinor: l.AmountMinor * int64(gone) / int64(days),
				ActualMinor: Balance(l.Type, a.DebitMinor, a.CreditMinor)}
			if l.Type == TypeExpense {
				r.VarianceMinor = r.BudgetToDateMinor - r.ActualMinor
			} else {
				r.VarianceMinor = r.ActualMinor - r.BudgetToDateMinor
			}
			if l.AmountMinor > 0 {
				r.UsedPct = r.ActualMinor * 100 / l.AmountMinor
			}
			t := &out.Expenses
			if l.Type == TypeIncome {
				t = &out.Income
			}
			t.BudgetMinor += l.AmountMinor
			t.BudgetToDateMinor += r.BudgetToDateMinor
			t.ActualMinor += r.ActualMinor
			t.VarianceMinor += r.VarianceMinor
			out.Rows = append(out.Rows, r)
		}
		return nil
	})
	return out, err
}
