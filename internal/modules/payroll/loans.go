package payroll

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Loans, salary advances, income tax slabs and the yearly tax certificate (3.5, D051).

var errLoan = apperr.NotFound("Loan")

// Recovery is one month's instalment taken from a payslip.
type Recovery struct {
	Period      string `json:"period"`
	AmountMinor int64  `json:"amount_minor"`
	RunStatus   string `json:"run_status"`
}

// Loan is a staff loan or salary advance with its running balance.
type Loan struct {
	ID               uuid.UUID  `json:"id"`
	EmployeeID       uuid.UUID  `json:"employee_id"`
	EmployeeName     string     `json:"employee_name"`
	EmployeeCode     string     `json:"employee_code"`
	Kind             string     `json:"kind"` // loan | advance
	PrincipalMinor   int64      `json:"principal_minor"`
	InstallmentMinor int64      `json:"installment_minor"`
	StartPeriod      string     `json:"start_period"` // YYYY-MM
	Reason           *string    `json:"reason"`
	Status           string     `json:"status"` // active | completed | cancelled
	RecoveredMinor   int64      `json:"recovered_minor"`
	OutstandingMinor int64      `json:"outstanding_minor"`
	CreatedAt        time.Time  `json:"created_at"`
	CancelledAt      *time.Time `json:"cancelled_at"`
	Recoveries       []Recovery `json:"recoveries,omitempty"`
}

type loanRequest struct {
	EmployeeID       string  `json:"employee_id" validate:"required,uuid"`
	Kind             string  `json:"kind" validate:"required,oneof=loan advance"`
	PrincipalMinor   int64   `json:"principal_minor" validate:"required,gt=0,lte=100000000000"`
	InstallmentMinor int64   `json:"installment_minor" validate:"gte=0"`
	StartPeriod      string  `json:"start_period" validate:"required,datetime=2006-01"`
	Reason           *string `json:"reason" validate:"omitempty,max=300"`
}

func loanOut(id, empID uuid.UUID, name, code, kind string, principal, inst int64, start time.Time, reason *string,
	status string, cancelled *time.Time, created time.Time, recovered int64) Loan {
	l := Loan{ID: id, EmployeeID: empID, EmployeeName: name, EmployeeCode: code, Kind: kind, PrincipalMinor: principal,
		InstallmentMinor: inst, StartPeriod: periodKey(start), Reason: reason, Status: status, RecoveredMinor: recovered,
		OutstandingMinor: max(0, principal-recovered), CreatedAt: created, CancelledAt: cancelled}
	if status == "active" && l.OutstandingMinor == 0 {
		l.Status = "completed"
	}
	return l
}

// Loans lists loans and advances of visible staff, optionally one employee's, newest first.
func (s *Service) Loans(ctx context.Context, p *auth.Principal, employeeID *uuid.UUID, status string) ([]Loan, error) {
	out := []Loan{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.PlLoans(ctx, sqlc.PlLoansParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, EmployeeID: employeeID})
		for _, r := range rows {
			l := loanOut(r.ID, r.EmployeeID, r.EmployeeName, r.EmployeeCode, r.Kind, r.PrincipalMinor, r.InstallmentMinor,
				r.StartPeriod.Time, r.Reason, r.Status, r.CancelledAt, r.CreatedAt, r.RecoveredMinor)
			if status == "" || l.Status == status {
				out = append(out, l)
			}
		}
		return err
	})
	return out, err
}

func (s *Service) loan(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Loan, uuid.UUID, error) {
	r, err := q.PlLoan(ctx, sqlc.PlLoanParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return Loan{}, uuid.Nil, errLoan
	} else if err != nil {
		return Loan{}, uuid.Nil, err
	}
	l := loanOut(r.ID, r.EmployeeID, r.EmployeeName, r.EmployeeCode, r.Kind, r.PrincipalMinor, r.InstallmentMinor,
		r.StartPeriod.Time, r.Reason, r.Status, r.CancelledAt, r.CreatedAt, r.RecoveredMinor)
	rec, err := q.PlRecoveries(ctx, sqlc.PlRecoveriesParams{TenantID: p.TenantID, LoanID: id})
	l.Recoveries = []Recovery{}
	for _, x := range rec {
		l.Recoveries = append(l.Recoveries, Recovery{Period: periodKey(x.Period.Time), AmountMinor: x.AmountMinor, RunStatus: x.RunStatus})
	}
	return l, r.BranchID, err
}

// Loan returns a loan with its recoveries.
func (s *Service) Loan(ctx context.Context, p *auth.Principal, id uuid.UUID) (Loan, error) {
	var out Loan
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, _, err = s.loan(ctx, q, p, id)
		return err
	})
	return out, err
}

// CreateLoan records a loan (recovered in monthly instalments) or an advance (recovered in full from one payslip).
func (s *Service) CreateLoan(ctx context.Context, p *auth.Principal, in loanRequest, m audit.Meta) (Loan, error) {
	start, err := time.Parse("2006-01", in.StartPeriod)
	if err != nil {
		return Loan{}, fieldErr("start_period", "format", "Use YYYY-MM.")
	}
	inst := in.InstallmentMinor
	if in.Kind == "advance" {
		inst = in.PrincipalMinor
	} else if inst <= 0 {
		return Loan{}, fieldErr("installment_minor", "required", "Enter the monthly instalment.")
	} else if inst > in.PrincipalMinor {
		return Loan{}, fieldErr("installment_minor", "lte", "The instalment can't be more than the amount.")
	}
	empID := uuid.MustParse(in.EmployeeID)
	var out Loan
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, empID)
		if err != nil {
			return err
		}
		if e.ExitDate.Valid && e.ExitDate.Time.Before(start) {
			return apperr.Rule("employee_left", "This employee leaves before the first instalment is due.")
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.PlInsertLoan(ctx, sqlc.PlInsertLoanParams{ID: id, TenantID: p.TenantID, EmployeeID: empID,
			Kind: in.Kind, PrincipalMinor: in.PrincipalMinor, InstallmentMinor: inst, StartPeriod: pgDate(start),
			Reason: trimPtr(in.Reason), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, _, err = s.loan(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: e.BranchID, At: &out.CreatedAt, SourceType: srcPayroll,
			SourceID: &id, Memo: loanMemo(in.Kind, "paid to", e.FullName), Lines: []GLLine{
				{Key: acctStaffLoans, DebitMinor: in.PrincipalMinor}, {Key: acctCash, CreditMinor: in.PrincipalMinor}}}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.loan.create", "employee_loan", id, &e.BranchID, nil,
			map[string]any{"employee_id": empID, "kind": in.Kind, "principal_minor": in.PrincipalMinor,
				"installment_minor": inst, "start_period": in.StartPeriod}, m)
	})
	return out, err
}

// CancelLoan stops further recoveries; what was already recovered stays on the payslips.
func (s *Service) CancelLoan(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Loan, error) {
	var out Loan
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		l, branchID, err := s.loan(ctx, q, p, id)
		if err != nil {
			return err
		}
		if l.Status != "active" {
			return apperr.Conflict("invalid_status", "Only an active loan can be cancelled.")
		}
		if err := q.PlCancelLoan(ctx, sqlc.PlCancelLoanParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, _, err = s.loan(ctx, q, p, id); err != nil {
			return err
		}
		// What's still outstanding is written off as a staff cost.
		if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: branchID, At: ptrTime(s.clock.Now()), SourceType: srcPayroll,
			SourceID: &id, Memo: loanMemo(l.Kind, "written off for", l.EmployeeName), Lines: []GLLine{
				{Key: acctSalExpense, DebitMinor: l.OutstandingMinor}, {Key: acctStaffLoans, CreditMinor: l.OutstandingMinor}}}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.loan.cancel", "employee_loan", id, &branchID,
			map[string]any{"status": "active", "outstanding_minor": l.OutstandingMinor}, map[string]any{"status": "cancelled"}, m)
	})
	return out, err
}

// MyLoans lists the caller's own loans and advances.
func (s *Service) MyLoans(ctx context.Context, p *auth.Principal) ([]Loan, error) {
	out := []Loan{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		me, err := q.PrMyEmployee(ctx, sqlc.PrMyEmployeeParams{TenantID: p.TenantID, UserID: &p.UserID})
		if database.IsNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		rows, err := q.PlLoans(ctx, sqlc.PlLoansParams{TenantID: p.TenantID, EmployeeID: &me})
		for _, r := range rows {
			out = append(out, loanOut(r.ID, r.EmployeeID, r.EmployeeName, r.EmployeeCode, r.Kind, r.PrincipalMinor,
				r.InstallmentMinor, r.StartPeriod.Time, r.Reason, r.Status, r.CancelledAt, r.CreatedAt, r.RecoveredMinor))
		}
		return err
	})
	return out, err
}

// ── Tax slabs ──

// TaxTable is a tax year's slabs.
type TaxTable struct {
	FiscalYear int    `json:"fiscal_year"`
	Label      string `json:"label"`
	StartMonth int    `json:"start_month"`
	From       string `json:"from"` // first month, YYYY-MM
	To         string `json:"to"`   // last month, YYYY-MM
	Slabs      []Slab `json:"slabs"`
}

type taxTableRequest struct {
	FiscalYear int    `json:"fiscal_year" validate:"required,gte=2000,lte=2100"`
	Slabs      []Slab `json:"slabs" validate:"max=20"`
}

// fiscalStart is the tax year's first month (payroll.fiscal_year_start_month, default July).
func (s *Service) fiscalStart(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) int {
	raw, err := q.PlSetting(ctx, sqlc.PlSettingParams{TenantID: tenantID, Key: "payroll.fiscal_year_start_month"})
	var m int
	if err != nil || json.Unmarshal(raw, &m) != nil || m < 1 || m > 12 {
		return 7
	}
	return m
}

func fiscalRange(year, startMonth int) (time.Time, time.Time) {
	from := time.Date(year, time.Month(startMonth), 1, 0, 0, 0, 0, time.UTC)
	return from, from.AddDate(0, 11, 0)
}

func taxTable(year, startMonth int) TaxTable {
	from, to := fiscalRange(year, startMonth)
	return TaxTable{FiscalYear: year, Label: FiscalYearLabel(year, startMonth), StartMonth: startMonth,
		From: periodKey(from), To: periodKey(to), Slabs: []Slab{}}
}

func (s *Service) slabs(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, year int) ([]Slab, error) {
	rows, err := q.PlTaxSlabs(ctx, sqlc.PlTaxSlabsParams{TenantID: tenantID, FiscalYear: int16(year)}) //nolint:gosec // validated year
	out := make([]Slab, 0, len(rows))
	for _, r := range rows {
		out = append(out, Slab{FromMinor: r.FromMinor, ToMinor: r.ToMinor, FixedMinor: r.FixedMinor, RateBp: r.RateBp})
	}
	return out, err
}

// TaxSlabs returns a tax year's table; year 0 means the current tax year.
func (s *Service) TaxSlabs(ctx context.Context, p *auth.Principal, year int) (TaxTable, error) {
	var out TaxTable
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sm := s.fiscalStart(ctx, q, p.TenantID)
		if year == 0 {
			year = FiscalYear(s.localToday(ctx, q, p.TenantID), sm)
		}
		out = taxTable(year, sm)
		var err error
		out.Slabs, err = s.slabs(ctx, q, p.TenantID, year)
		return err
	})
	return out, err
}

// SetTaxSlabs replaces a tax year's table. An empty table switches tax withholding off for that year.
func (s *Service) SetTaxSlabs(ctx context.Context, p *auth.Principal, in taxTableRequest, m audit.Meta) (TaxTable, error) {
	if i, msg := ValidateSlabs(in.Slabs); i >= 0 {
		return TaxTable{}, fieldErr("slabs["+strconv.Itoa(i)+"]", "invalid", msg)
	}
	var out TaxTable
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		fy := int16(in.FiscalYear) //nolint:gosec // validated year
		before, err := s.slabs(ctx, q, p.TenantID, in.FiscalYear)
		if err != nil {
			return err
		}
		if err := q.PlDeleteTaxSlabs(ctx, sqlc.PlDeleteTaxSlabsParams{TenantID: p.TenantID, FiscalYear: fy}); err != nil {
			return err
		}
		for _, sl := range in.Slabs {
			if err := q.PlInsertTaxSlab(ctx, sqlc.PlInsertTaxSlabParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				FiscalYear: fy, FromMinor: sl.FromMinor, ToMinor: sl.ToMinor, FixedMinor: sl.FixedMinor, RateBp: sl.RateBp}); err != nil {
				return err
			}
		}
		out = taxTable(in.FiscalYear, s.fiscalStart(ctx, q, p.TenantID))
		out.Slabs = append(out.Slabs, in.Slabs...)
		return s.audit(ctx, tx, p, "payroll.tax_slabs.set", "tax_year", uuid.NewSHA1(uuid.Nil, []byte(strconv.Itoa(in.FiscalYear))),
			nil, map[string]any{"slabs": before}, map[string]any{"fiscal_year": in.FiscalYear, "slabs": in.Slabs}, m)
	})
	return out, err
}

// ── Tax certificate ──

// TaxMonth is one paid month on a tax certificate.
type TaxMonth struct {
	Period       string `json:"period"`
	GrossMinor   int64  `json:"gross_minor"`
	TaxableMinor int64  `json:"taxable_minor"`
	TaxMinor     int64  `json:"tax_minor"`
}

// TaxCertificate is a staff member's salary and tax withheld over a tax year, from paid and locked runs.
type TaxCertificate struct {
	EmployeeID   uuid.UUID  `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	EmployeeCode string     `json:"employee_code"`
	FiscalYear   int        `json:"fiscal_year"`
	Label        string     `json:"label"`
	From         string     `json:"from"`
	To           string     `json:"to"`
	Months       []TaxMonth `json:"months"`
	GrossMinor   int64      `json:"gross_minor"`
	TaxableMinor int64      `json:"taxable_minor"`
	TaxMinor     int64      `json:"tax_minor"`
	// For the PDF.
	school, branch, currency string
}

func (s *Service) certificate(ctx context.Context, q *sqlc.Queries, p *auth.Principal, e sqlc.PayEmployeeRow, year int) (TaxCertificate, error) {
	sm := s.fiscalStart(ctx, q, p.TenantID)
	if year == 0 {
		year = FiscalYear(s.localToday(ctx, q, p.TenantID), sm)
	}
	from, to := fiscalRange(year, sm)
	t := taxTable(year, sm)
	out := TaxCertificate{EmployeeID: e.ID, EmployeeName: e.FullName, EmployeeCode: e.EmployeeCode, FiscalYear: year,
		Label: t.Label, From: t.From, To: t.To, Months: []TaxMonth{}}
	rows, err := q.PlTaxMonths(ctx, sqlc.PlTaxMonthsParams{TenantID: p.TenantID, EmployeeID: e.ID,
		PeriodFrom: pgDate(from), PeriodTo: pgDate(to)})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Months = append(out.Months, TaxMonth{Period: periodKey(r.Period.Time), GrossMinor: r.GrossMinor,
			TaxableMinor: r.TaxableMinor, TaxMinor: r.TaxMinor})
		out.GrossMinor += r.GrossMinor
		out.TaxableMinor += r.TaxableMinor
		out.TaxMinor += r.TaxMinor
	}
	h, err := q.PrHeader(ctx, sqlc.PrHeaderParams{TenantID: p.TenantID, BranchID: e.BranchID})
	out.school, out.branch, out.currency = h.SchoolName, h.BranchName, h.Currency
	return out, err
}

// TaxCertificate returns a staff member's certificate (staff view), or with own the caller's.
func (s *Service) TaxCertificate(ctx context.Context, p *auth.Principal, employeeID *uuid.UUID, year int) (TaxCertificate, error) {
	var out TaxCertificate
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var e sqlc.PayEmployeeRow
		var err error
		if employeeID == nil { // self-service: no branch check
			me, err := q.PrMyEmployee(ctx, sqlc.PrMyEmployeeParams{TenantID: p.TenantID, UserID: &p.UserID})
			if database.IsNoRows(err) {
				return errEmployee
			} else if err != nil {
				return err
			}
			e, err = q.PayEmployee(ctx, sqlc.PayEmployeeParams{TenantID: p.TenantID, ID: me})
			if err != nil {
				return err
			}
		} else if e, err = s.employee(ctx, q, p, *employeeID); err != nil {
			return err
		}
		out, err = s.certificate(ctx, q, p, e, year)
		return err
	})
	return out, err
}

// TaxCertificatePDF renders a certificate.
func (s *Service) TaxCertificatePDF(ctx context.Context, p *auth.Principal, employeeID *uuid.UUID, year int) ([]byte, string, error) {
	c, err := s.TaxCertificate(ctx, p, employeeID, year)
	if err != nil {
		return nil, "", err
	}
	html, err := RenderTaxCertificate(c, s.clock.Now())
	if err != nil {
		return nil, "", err
	}
	out, err := s.renderPDF(ctx, html)
	return out, "tax-certificate-" + c.EmployeeCode + "-" + strconv.Itoa(c.FiscalYear) + ".pdf", err
}

func loanMemo(kind, verb, name string) string {
	if kind == "advance" {
		return "Salary advance " + verb + " " + name
	}
	return "Loan " + verb + " " + name
}

func ptrTime(t time.Time) *time.Time { return &t }
