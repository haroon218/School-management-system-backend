package payroll

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/approval"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Payroll runs (3.4, D050): one per branch and month, draft → computed → approved → paid → locked.

// Calendar reports a branch's closed days (weekly offs, holidays, vacations); adapted from School Setup.
type Calendar interface {
	ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) (map[time.Time]string, error)
}

// PayslipNotice tells a staff login their payslip is ready.
type PayslipNotice struct {
	UserID      uuid.UUID
	Name, Email string
	Ref         string
	Vars        map[string]string
}

// Notifier sends payslip notices through Communication.
type Notifier interface {
	PayslipsReady(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []PayslipNotice) error
	// PayslipsEmailed emails each payslip in full to its address (P6, D110).
	PayslipsEmailed(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []PayslipNotice) error
	// ClaimUpdated tells staff their expense claim was decided or paid (P7, D111).
	ClaimUpdated(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, n PayslipNotice) error
}

var (
	errRun          = apperr.NotFound("Payroll run")
	errPayslip      = apperr.NotFound("Payslip")
	errRunExists    = apperr.Conflict("run_exists", "There's already a payroll run for this branch and month.")
	errFuturePeriod = apperr.Rule("future_period", "Payroll can't be run for a month that hasn't started.")
	errEmptyRun     = apperr.Rule("empty_run", "No payslips were computed; check that staff have salaries.")
	errPDFOff       = apperr.Unavailable("pdf_unavailable", "PDF downloads aren't set up on this server.")
)

func errStatus(action, status string) error {
	return apperr.Conflict("invalid_status", "A run that is "+status+" can't be "+action+".")
}

// RunSummary is a row of the runs list.
type RunSummary struct {
	ID              uuid.UUID `json:"id"`
	BranchID        uuid.UUID `json:"branch_id"`
	BranchName      string    `json:"branch_name"`
	Period          string    `json:"period"` // YYYY-MM
	Status          string    `json:"status"`
	Employees       int32     `json:"employees"`
	GrossMinor      int64     `json:"gross_minor"`
	DeductionsMinor int64     `json:"deductions_minor"`
	NetMinor        int64     `json:"net_minor"`
	EmployerMinor   int64     `json:"employer_minor"` // the school's scheme contributions (D107)
	SkippedCount    int32     `json:"skipped_count"`
	PaidOn          Date      `json:"paid_on"`
}

// Skipped is a staff member left out of a run, and why.
type Skipped struct {
	EmployeeID   uuid.UUID `json:"employee_id"`
	EmployeeName string    `json:"employee_name"`
	EmployeeCode string    `json:"employee_code"`
	Reason       string    `json:"reason"` // no_salary
}

// PayslipRow is a payslip in a run's list.
type PayslipRow struct {
	ID              uuid.UUID `json:"id"`
	EmployeeID      uuid.UUID `json:"employee_id"`
	EmployeeName    string    `json:"employee_name"`
	EmployeeCode    string    `json:"employee_code"`
	DesignationName string    `json:"designation_name"`
	PayableDays     Days      `json:"payable_days"`
	UnpaidLeaveDays Days      `json:"unpaid_leave_days"`
	AbsentDays      Days      `json:"absent_days"`
	GrossMinor      int64     `json:"gross_minor"`
	DeductionsMinor int64     `json:"deductions_minor"`
	NetMinor        int64     `json:"net_minor"`
	PayMode         string    `json:"pay_mode"`
	// P5 (D109): a held payslip is left out of the run's payment until released; payments may be partial.
	Held             bool    `json:"held"`
	HoldReason       *string `json:"hold_reason"`
	PaidMinor        int64   `json:"paid_minor"`
	OutstandingMinor int64   `json:"outstanding_minor"`
	// P6 (D110): when the payslip was last emailed.
	EmailedAt *time.Time `json:"emailed_at"`
}

// Run is a payroll run with its payslips.
type Run struct {
	RunSummary
	Skipped        []Skipped    `json:"skipped"`
	Note           *string      `json:"note"`
	ComputedAt     *time.Time   `json:"computed_at"`
	ComputedByName string       `json:"computed_by_name"`
	ApprovedAt     *time.Time   `json:"approved_at"`
	ApprovedByName string       `json:"approved_by_name"`
	PaymentRef     *string      `json:"payment_ref"`
	PaidByName     string       `json:"paid_by_name"`
	LockedAt       *time.Time   `json:"locked_at"`
	Payslips       []PayslipRow `json:"payslips"`
	// P5 (D109): payslips on hold, and what has and hasn't been paid out.
	HeldCount        int   `json:"held_count"`
	PaidMinor        int64 `json:"paid_minor"`
	OutstandingMinor int64 `json:"outstanding_minor"`
	// P6 (D110): payslips emailed at least once.
	EmailedCount int `json:"emailed_count"`
}

// Payslip is one payslip in full.
type Payslip struct {
	PayslipRow
	RunID         uuid.UUID `json:"payroll_run_id"`
	Period        string    `json:"period"`
	RunStatus     string    `json:"run_status"`
	BranchName    string    `json:"branch_name"`
	DaysInMonth   int16     `json:"days_in_month"`
	Lines         []Line    `json:"lines"`
	BankName      *string   `json:"bank_name"`
	AccountTitle  *string   `json:"account_title"`
	AccountNumber *string   `json:"account_number"`
	PaidOn        Date      `json:"paid_on"`
	// Scheme contributions (D107): the employee shares are among the deductions; the school's are extra cost.
	Contributions []Contribution `json:"contributions"`
	EmployerMinor int64          `json:"employer_minor"`
	// Arrears are the earlier months settled on this payslip (P4, D108); negative = recovered.
	Arrears []ArrearMonth `json:"arrears"`
	// Payments made against this payslip (P5, D109).
	Payments []SlipPayment `json:"payments"`
	// What the school chose to show on payslips (P6, D110); nil when not shown.
	YTD        *SlipYTD        `json:"ytd"`
	Leave      []SlipLeave     `json:"leave"`
	Attendance *SlipAttendance `json:"attendance"`
	EmailCount int16           `json:"email_count"`
}

// ArrearMonth is one earlier month settled on a payslip.
type ArrearMonth struct {
	Period       string `json:"period"`
	AmountMinor  int64  `json:"amount_minor"`
	TaxableMinor int64  `json:"taxable_minor"`
}

// Days is a day count in half-day steps, carried as half days and written as a JSON number (1.5).
type Days int32

// MarshalJSON writes 3 as 1.5.
func (d Days) MarshalJSON() ([]byte, error) { return []byte(HalvesLabel(int(d))), nil }

type runRequest struct {
	BranchID string  `json:"branch_id" validate:"required,uuid"`
	Period   string  `json:"period" validate:"required,datetime=2006-01"`
	Note     *string `json:"note" validate:"omitempty,max=500"`
}

type payRequest struct {
	PaidOn    string  `json:"paid_on" validate:"required,datetime=2006-01-02"`
	Reference *string `json:"reference" validate:"omitempty,max=120"`
}

func periodKey(d time.Time) string { return d.Format("2006-01") }

func (s *Service) loadRun(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.PayrollRun, error) {
	r, err := q.PrLockRun(ctx, sqlc.PrLockRunParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return r, errRun
	}
	return r, err
}

// Runs lists a year's runs for the visible branches.
func (s *Service) Runs(ctx context.Context, p *auth.Principal, year int, branchID *uuid.UUID) ([]RunSummary, error) {
	out := []RunSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.PrListRuns(ctx, sqlc.PrListRunsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs,
			BranchID: branchID, Year: int32(year)}) //nolint:gosec // validated year
		for _, r := range rows {
			out = append(out, RunSummary{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName,
				Period: periodKey(r.Period.Time), Status: r.Status, Employees: r.Employees, GrossMinor: r.GrossMinor,
				DeductionsMinor: r.DeductionsMinor, NetMinor: r.NetMinor, EmployerMinor: r.EmployerMinor,
				SkippedCount: r.SkippedCount, PaidOn: fromPG(r.PaidOn)})
		}
		return err
	})
	return out, err
}

func (s *Service) run(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Run, error) {
	r, err := q.PrGetRun(ctx, sqlc.PrGetRunParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return Run{}, errRun
	} else if err != nil {
		return Run{}, err
	}
	out := Run{RunSummary: RunSummary{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName,
		Period: periodKey(r.Period.Time), Status: r.Status, Employees: r.Employees, GrossMinor: r.GrossMinor,
		DeductionsMinor: r.DeductionsMinor, NetMinor: r.NetMinor, EmployerMinor: r.EmployerMinor, PaidOn: fromPG(r.PaidOn)},
		Note: r.Note, ComputedAt: r.ComputedAt, ComputedByName: r.ComputedByName, ApprovedAt: r.ApprovedAt,
		ApprovedByName: r.ApprovedByName, PaymentRef: r.PaymentRef, PaidByName: r.PaidByName, LockedAt: r.LockedAt,
		Skipped: []Skipped{}, Payslips: []PayslipRow{}}
	_ = json.Unmarshal(r.Skipped, &out.Skipped)
	out.SkippedCount = int32(len(out.Skipped)) //nolint:gosec // small
	slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: id})
	for _, sl := range slips {
		out.Payslips = append(out.Payslips, PayslipRow{ID: sl.ID, EmployeeID: sl.EmployeeID, EmployeeName: sl.EmployeeName,
			EmployeeCode: sl.EmployeeCode, DesignationName: sl.DesignationName, PayableDays: Days(sl.PayableHalves),
			UnpaidLeaveDays: Days(sl.UnpaidHalves), AbsentDays: Days(sl.AbsentHalves), GrossMinor: sl.GrossMinor,
			DeductionsMinor: sl.DeductionsMinor, NetMinor: sl.NetMinor, PayMode: sl.PayMode, Held: sl.Held,
			HoldReason: sl.HoldReason, PaidMinor: sl.PaidMinor, OutstandingMinor: sl.NetMinor - sl.PaidMinor,
			EmailedAt: sl.EmailedAt})
		if sl.Held {
			out.HeldCount++
		}
		if sl.EmailedAt != nil {
			out.EmailedCount++
		}
		out.PaidMinor += sl.PaidMinor
		out.OutstandingMinor += sl.NetMinor - sl.PaidMinor
	}
	return out, err
}

// Run returns a run with its payslips.
func (s *Service) Run(ctx context.Context, p *auth.Principal, id uuid.UUID) (Run, error) {
	var out Run
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.run(ctx, q, p, id)
		return err
	})
	return out, err
}

// CreateRun starts a branch's run for a month and computes it straight away.
func (s *Service) CreateRun(ctx context.Context, p *auth.Principal, in runRequest, m audit.Meta) (Run, error) {
	period, err := time.Parse("2006-01", in.Period)
	if err != nil {
		return Run{}, fieldErr("period", "format", "Use YYYY-MM.")
	}
	branchID := uuid.MustParse(in.BranchID)
	if !p.CanAccessBranch(branchID) {
		return Run{}, apperr.NotFound("Branch")
	}
	var out Run
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if period.After(s.localToday(ctx, q, p.TenantID)) {
			return errFuturePeriod
		}
		id := uuid.Must(uuid.NewV7())
		err := q.PrInsertRun(ctx, sqlc.PrInsertRunParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			Period: pgDate(period), Note: trimPtr(in.Note), CreatedBy: &p.UserID})
		if _, dup := database.IsUniqueViolation(err); dup {
			return errRunExists
		} else if database.IsForeignKeyViolation(err) {
			return apperr.NotFound("Branch")
		} else if err != nil {
			return err
		}
		r, err := q.PrLockRun(ctx, sqlc.PrLockRunParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if err := s.computeRun(ctx, tx, q, p, r); err != nil {
			return err
		}
		if out, err = s.run(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run.create", "payroll_run", id, &branchID, nil,
			map[string]any{"period": in.Period, "employees": out.Employees, "net_minor": out.NetMinor}, m)
	})
	return out, err
}

// Recompute rebuilds a draft or computed run's payslips from current salaries, leave and attendance.
func (s *Service) Recompute(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Run, error) {
	var out Run
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status != "draft" && r.Status != "computed" {
			return errStatus("recomputed", r.Status)
		}
		if err := s.computeRun(ctx, tx, q, p, r); err != nil {
			return err
		}
		if out, err = s.run(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run.compute", "payroll_run", id, &r.BranchID,
			map[string]any{"net_minor": r.NetMinor}, map[string]any{"employees": out.Employees, "net_minor": out.NetMinor}, m)
	})
	return out, err
}

func (s *Service) computeRun(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun) error {
	start := r.Period.Time
	end := start.AddDate(0, 1, -1)
	ps, pe := pgDate(start), pgDate(end)
	emps, err := q.PrRunEmployees(ctx, sqlc.PrRunEmployeesParams{TenantID: p.TenantID, BranchID: r.BranchID,
		PeriodStart: ps, PeriodEnd: pe})
	if err != nil {
		return err
	}
	sals, err := q.PrSalariesInRange(ctx, sqlc.PrSalariesInRangeParams{TenantID: p.TenantID, BranchID: r.BranchID,
		PeriodStart: ps, PeriodEnd: pe})
	if err != nil {
		return err
	}
	leave, err := q.PrUnpaidLeave(ctx, sqlc.PrUnpaidLeaveParams{TenantID: p.TenantID, BranchID: r.BranchID,
		PeriodStart: ps, PeriodEnd: pe})
	if err != nil {
		return err
	}
	absences, err := q.PrAbsences(ctx, sqlc.PrAbsencesParams{TenantID: p.TenantID, BranchID: r.BranchID,
		PeriodStart: ps, PeriodEnd: pe})
	if err != nil {
		return err
	}
	closed := map[time.Time]bool{}
	if s.calendar != nil {
		days, err := s.calendar.ClosedDays(ctx, tx, p.TenantID, r.BranchID, start, end)
		if err != nil {
			return err
		}
		for d := range days {
			closed[day(d)] = true
		}
	}
	segs := map[uuid.UUID][]Segment{}
	for _, sl := range sals {
		var lines []Line
		_ = json.Unmarshal(sl.Lines, &lines)
		sg := Segment{From: sl.EffectiveFrom.Time, Lines: lines}
		for _, l := range lines {
			if l.Kind != "deduction" {
				sg.GrossMinor += l.AmountMinor
			}
		}
		if sl.EffectiveTo.Valid {
			t := sl.EffectiveTo.Time
			sg.To = &t
		}
		segs[sl.EmployeeID] = append(segs[sl.EmployeeID], sg)
	}
	leaves := map[uuid.UUID][]LeaveSpan{}
	for _, l := range leave {
		leaves[l.EmployeeID] = append(leaves[l.EmployeeID], LeaveSpan{From: l.FromDate.Time, To: l.ToDate.Time, Half: l.HalfDay})
	}
	abs := map[uuid.UUID][]Absence{}
	marks := map[uuid.UUID][]Mark{}
	for _, a := range absences {
		if a.Status == "absent" || a.Status == "half_day" {
			abs[a.EmployeeID] = append(abs[a.EmployeeID], Absence{Date: a.Date.Time, Half: a.Status == "half_day"})
		}
		if a.Status != "absent" && a.Status != "leave" && (a.Status == "late" || a.EarlyLeave || a.OvertimeMinutes > 0) {
			marks[a.EmployeeID] = append(marks[a.EmployeeID], Mark{Date: a.Date.Time, Late: a.Status == "late",
				Early: a.EarlyLeave, OvertimeMinutes: int(a.OvertimeMinutes)})
		}
	}
	rules, err := attendanceRules(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	if err := q.PrDeletePayslips(ctx, sqlc.PrDeletePayslipsParams{TenantID: p.TenantID, PayrollRunID: r.ID}); err != nil {
		return err
	}
	// Loans are read after the old payslips (and so their recoveries) are gone.
	due, err := q.PlLoansDue(ctx, sqlc.PlLoansDueParams{TenantID: p.TenantID, BranchID: r.BranchID, Period: ps})
	if err != nil {
		return err
	}
	loans := map[uuid.UUID][]sqlc.PlLoansDueRow{}
	for _, l := range due {
		if l.OutstandingMinor > 0 {
			loans[l.EmployeeID] = append(loans[l.EmployeeID], l)
		}
	}
	slabs, err := s.slabs(ctx, q, p.TenantID, FiscalYear(start, s.fiscalStart(ctx, q, p.TenantID)))
	if err != nil {
		return err
	}
	oneTime, err := runOneTime(ctx, q, p.TenantID, r.ID)
	if err != nil {
		return err
	}
	overrides, err := runOverrides(ctx, q, p.TenantID, r.ID)
	if err != nil {
		return err
	}
	schemes, member, basic, err := runSchemes(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	deductible := map[uuid.UUID]bool{}
	for _, sc := range schemes {
		deductible[sc.ID] = sc.TaxDeductible && sc.EmployeeCalc != "none"
	}
	arrears, err := runArrears(ctx, q, p.TenantID, r.ID, start, emps)
	if err != nil {
		return err
	}
	claims, err := runClaims(ctx, q, p.TenantID, r.ID, r.BranchID)
	if err != nil {
		return err
	}
	skipped := []Skipped{}
	var n int32
	var gross, ded, net, employer int64
	for _, e := range emps {
		in := SlipInput{PeriodStart: start, Joining: e.JoiningDate.Time, Segments: segs[e.ID], Closed: closed,
			UnpaidLeave: leaves[e.ID], Absences: abs[e.ID], Rules: &rules, Marks: marks[e.ID]}
		if e.ExitDate.Valid {
			t := e.ExitDate.Time
			in.Exit = &t
		}
		slip, ok := ComputeSlip(in)
		if !ok {
			skipped = append(skipped, Skipped{EmployeeID: e.ID, EmployeeName: e.FullName, EmployeeCode: e.EmployeeCode, Reason: "no_salary"})
			continue
		}
		slip.Earn(oneTime[e.ID]) // before tax, so taxable one-time earnings are taxed (D105)
		// Arrears for earlier months paid on an older salary (D108): owed → an earning taxed in full; overpaid →
		// recovered after tax and scheme shares, as far as pay allows.
		months := arrears[e.ID]
		arTotal, arTaxable, arFrom, arTo := SumArrears(months)
		var arTaxAdj int64
		if arTotal > 0 {
			slip.AddArrears(arTotal, ArrearsLabel("Arrears", arFrom, arTo), arTaxable > 0)
			arTaxAdj = arTaxable
			if arTaxable > 0 {
				arTaxAdj -= arTotal
			}
		}
		// Scheme shares (D107): worked out on earned pay; deductible employee shares lower taxable pay; the employee
		// shares come off after tax, ahead of one-time deductions and loans.
		empID := e.ID
		contribs := slipSchemes(slip, schemes, func(sc Scheme) bool { return member(sc.ID, empID) }, basic)
		taxable := max(0, TaxableMinor(slip)+arTaxAdj)
		for _, c := range contribs {
			if deductible[c.SchemeID] {
				taxable = max(0, taxable-c.EmployeeMinor)
			}
		}
		if len(slabs) > 0 {
			slip.Deduct(CodeTax, "Income tax", MonthlyTax(slabs, taxable))
		}
		var slipEmployer int64
		for i := range contribs {
			contribs[i].EmployeeMinor = slip.Deduct(codeSchemePrefix+contribs[i].Code, contribs[i].Name, contribs[i].EmployeeMinor)
			slipEmployer += contribs[i].EmployerMinor
		}
		settle := months
		if arTotal < 0 {
			got := slip.Deduct(CodeArrearsRecover, ArrearsLabel("Overpaid earlier", arFrom, arTo), -arTotal)
			var pos int64
			settle = nil
			for _, m := range months {
				if m.AmountMinor > 0 {
					settle = append(settle, m)
					pos += m.AmountMinor
				}
			}
			settle = append(settle, RecoverySplit(months, got+pos)...)
		}
		slip.DeductOneTime(oneTime[e.ID])
		type rec struct {
			loan uuid.UUID
			amt  int64
		}
		var recs []rec
		for _, l := range loans[e.ID] {
			code, name := CodeLoan, "Loan recovery"
			if l.Kind == "advance" {
				code, name = CodeAdvance, "Salary advance recovery"
			}
			var ov *int64
			if o, ok := overrides[l.ID]; ok {
				ov = &o.AmountMinor
			}
			if amt := slip.Deduct(code, name, RecoveryWant(l.InstallmentMinor, l.OutstandingMinor, ov)); amt > 0 {
				recs = append(recs, rec{l.ID, amt})
			}
		}
		// Approved expense claims (D111) come last, so nothing taken from pay eats into them.
		slip.AddClaims(claims[e.ID])
		slipID := uuid.Must(uuid.NewV7())
		linesJSON, _ := json.Marshal(slip.Lines)
		bank, title, number := e.BankName, e.AccountTitle, e.AccountNumber
		if e.PayMode != "bank" {
			bank, number = nil, nil
		}
		if err := q.PrInsertPayslip(ctx, sqlc.PrInsertPayslipParams{ID: slipID, TenantID: p.TenantID, TaxableMinor: taxable,
			PayrollRunID: r.ID, EmployeeID: e.ID, EmployeeName: e.FullName, EmployeeCode: e.EmployeeCode,
			DesignationName: e.DesignationName, DaysInMonth: int16(slip.DaysInMonth), //nolint:gosec // ≤ 31
			PayableHalves: int32(slip.PayableHalves), UnpaidHalves: int32(slip.UnpaidHalves), //nolint:gosec // ≤ 62
			AbsentHalves: int32(slip.AbsentHalves), Lines: linesJSON, GrossMinor: slip.GrossMinor, //nolint:gosec // ≤ 62
			DeductionsMinor: slip.DeductionsMinor, NetMinor: slip.NetMinor, PayMode: e.PayMode, BankName: bank,
			AccountTitle: title, AccountNumber: number, EmployerMinor: slipEmployer}); err != nil {
			return err
		}
		for _, c := range contribs {
			if c.EmployeeMinor == 0 && c.EmployerMinor == 0 {
				continue
			}
			if err := q.PcInsert(ctx, sqlc.PcInsertParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID, PayslipID: slipID,
				PayrollRunID: r.ID, SchemeID: c.SchemeID, EmployeeID: e.ID, BaseMinor: c.BaseMinor,
				EmployeeMinor: c.EmployeeMinor, EmployerMinor: c.EmployerMinor}); err != nil {
				return err
			}
		}
		employer += slipEmployer
		if err := linkClaims(ctx, q, p.TenantID, r.ID, slipID, claims[e.ID]); err != nil {
			return err
		}
		for _, m := range settle {
			if m.AmountMinor == 0 {
				continue
			}
			if err := q.ArInsert(ctx, sqlc.ArInsertParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				PayrollRunID: r.ID, PayslipID: slipID, EmployeeID: e.ID, Period: pgDate(m.Period),
				AmountMinor: m.AmountMinor, TaxableMinor: m.TaxableMinor}); err != nil {
				return err
			}
		}
		for _, x := range recs {
			if err := q.PlInsertRecovery(ctx, sqlc.PlInsertRecoveryParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				LoanID: x.loan, PayslipID: slipID, Period: ps, AmountMinor: x.amt}); err != nil {
				return err
			}
		}
		n++
		gross += slip.GrossMinor
		ded += slip.DeductionsMinor
		net += slip.NetMinor
	}
	skippedJSON, _ := json.Marshal(skipped)
	if err := q.PrSetComputed(ctx, sqlc.PrSetComputedParams{Employees: n, GrossMinor: gross, DeductionsMinor: ded,
		NetMinor: net, EmployerMinor: employer, Skipped: skippedJSON, ComputedBy: &p.UserID, TenantID: p.TenantID, ID: r.ID}); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	return s.openRun(ctx, tx, q, p, r.ID)
}

// Transition moves a run along its workflow: approve, reopen, lock.
func (s *Service) Transition(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, m audit.Meta) (Run, error) {
	var out Run
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, id)
		if err != nil {
			return err
		}
		key := sqlc.PrLockRunParams{TenantID: p.TenantID, ID: id}
		switch action {
		case "approve":
			if r.Status != "computed" {
				return errStatus("approved", r.Status)
			}
			if r.Employees == 0 {
				return errEmptyRun
			}
			if s.approvals != nil {
				sub, err := s.runSubject(ctx, q, p, id, nil)
				if err != nil {
					return err
				}
				sub.RequesterUserID = r.ComputedBy
				res, err := s.approvals.Decide(ctx, tx, p, sub, true, "")
				if err != nil {
					return err
				}
				if res.Workflow && !res.Final {
					out, err = s.run(ctx, q, p, id)
					return err
				}
			}
			if err := s.approveRun(ctx, tx, q, p, r, m); err != nil {
				return err
			}
			out, err = s.run(ctx, q, p, id)
			return err
		case "reopen":
			if r.Status != "approved" {
				return errStatus("reopened", r.Status)
			}
			paid, err := q.PpRunHasPayments(ctx, sqlc.PpRunHasPaymentsParams{TenantID: p.TenantID, PayrollRunID: id})
			if err != nil {
				return err
			}
			if paid {
				return errHasPayments
			}
			err = q.PrReopen(ctx, sqlc.PrReopenParams(key))
		case "lock":
			if r.Status != "paid" {
				return errStatus("locked", r.Status)
			}
			if err := s.checkSettled(ctx, q, p, id); err != nil {
				return err
			}
			if err = q.PrSetLocked(ctx, sqlc.PrSetLockedParams(key)); err == nil {
				err = s.emailOnLock(ctx, tx, q, p, r)
			}
		}
		if err != nil {
			return err
		}
		if err := s.postTransition(ctx, tx, q, p, r, action); err != nil {
			return err
		}
		if out, err = s.run(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run."+action, "payroll_run", id, &r.BranchID,
			map[string]any{"status": r.Status}, map[string]any{"status": out.Status}, m)
	})
	return out, err
}

// MarkPaid records that an approved run's salaries went out and tells staff with a login.
func (s *Service) MarkPaid(ctx context.Context, p *auth.Principal, id uuid.UUID, in payRequest, m audit.Meta) (Run, error) {
	paidOn, err := time.Parse(time.DateOnly, in.PaidOn)
	if err != nil {
		return Run{}, fieldErr("paid_on", "date", "Must be a date (YYYY-MM-DD).")
	}
	var out Run
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status != "approved" {
			return errStatus("marked paid", r.Status)
		}
		if paidOn.Before(r.Period.Time) {
			return fieldErr("paid_on", "after", "The payment date can't be before the month starts.")
		}
		if err := q.PrSetPaid(ctx, sqlc.PrSetPaidParams{PaidOn: pgDate(paidOn), PaymentRef: trimPtr(in.Reference),
			PaidBy: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		// Every payslip not on hold is paid what it still owes, by its own pay mode (D109).
		slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return err
		}
		var bank, cash int64
		for _, sl := range slips {
			due := sl.NetMinor - sl.PaidMinor
			if sl.Held || due <= 0 {
				continue
			}
			if err := s.recordPayment(ctx, q, p, r.ID, sl.ID, due, paidOn, sl.PayMode, trimPtr(in.Reference)); err != nil {
				return err
			}
			if sl.PayMode == "cash" {
				cash += due
			} else {
				bank += due
			}
		}
		if err := s.notifyPaid(ctx, tx, q, p, r, paidOn); err != nil {
			return err
		}
		if bank+cash > 0 {
			if err := s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: r.BranchID, On: paidOn, SourceType: srcPayroll,
				SourceID: &r.ID, Memo: "Salaries paid · " + PeriodLabel(r.Period.Time), Lines: PayLines(bank, cash)}); err != nil {
				return err
			}
		}
		if out, err = s.run(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run.pay", "payroll_run", id, &r.BranchID, map[string]any{"status": r.Status},
			map[string]any{"status": "paid", "paid_on": in.PaidOn, "reference": in.Reference, "net_minor": r.NetMinor}, m)
	})
	return out, err
}

func (s *Service) notifyPaid(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun, paidOn time.Time) error {
	if s.notify == nil {
		return nil
	}
	emps, err := q.PrRunEmployees(ctx, sqlc.PrRunEmployeesParams{TenantID: p.TenantID, BranchID: r.BranchID,
		PeriodStart: r.Period, PeriodEnd: pgDate(r.Period.Time.AddDate(0, 1, -1))})
	if err != nil {
		return err
	}
	users := map[uuid.UUID]sqlc.PrRunEmployeesRow{}
	for _, e := range emps {
		if e.UserID != nil {
			users[e.ID] = e
		}
	}
	slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: r.ID})
	if err != nil {
		return err
	}
	h, err := q.PrHeader(ctx, sqlc.PrHeaderParams{TenantID: p.TenantID, BranchID: r.BranchID})
	if err != nil {
		return err
	}
	var notices []PayslipNotice
	for _, sl := range slips {
		e, ok := users[sl.EmployeeID]
		if !ok || sl.Held {
			continue
		}
		notices = append(notices, PayslipNotice{UserID: *e.UserID, Name: e.FullName, Email: e.Email, Ref: sl.ID.String(),
			Vars: map[string]string{"payslip.period": PeriodLabel(r.Period.Time), "payslip.net": formatMinor(sl.NetMinor, h.Currency),
				"payslip.paid_on": paidOn.Format("2 Jan 2006")}})
	}
	if err := s.notify.PayslipsReady(ctx, tx, p.TenantID, notices); err != nil {
		return err
	}
	return q.PrMarkNotified(ctx, sqlc.PrMarkNotifiedParams{TenantID: p.TenantID, PayrollRunID: r.ID})
}

// DeleteRun removes a run that hasn't been approved.
func (s *Service) DeleteRun(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status != "draft" && r.Status != "computed" {
			return errStatus("deleted", r.Status)
		}
		if s.approvals != nil {
			if err := s.approvals.Withdraw(ctx, tx, p, approval.TypePayrollRun, id); err != nil {
				return err
			}
		}
		if err := q.PrDeleteRun(ctx, sqlc.PrDeleteRunParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run.delete", "payroll_run", id, &r.BranchID,
			map[string]any{"period": periodKey(r.Period.Time), "status": r.Status, "net_minor": r.NetMinor}, nil, m)
	})
}

func (s *Service) payslip(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Payslip, sqlc.PrGetRunRow, error) {
	sl, err := q.PrPayslip(ctx, sqlc.PrPayslipParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return Payslip{}, sqlc.PrGetRunRow{}, errPayslip
	} else if err != nil {
		return Payslip{}, sqlc.PrGetRunRow{}, err
	}
	r, err := q.PrGetRun(ctx, sqlc.PrGetRunParams{TenantID: p.TenantID, ID: sl.PayrollRunID})
	if err != nil {
		return Payslip{}, r, err
	}
	out := Payslip{PayslipRow: PayslipRow{ID: sl.ID, EmployeeID: sl.EmployeeID, EmployeeName: sl.EmployeeName,
		EmployeeCode: sl.EmployeeCode, DesignationName: sl.DesignationName, PayableDays: Days(sl.PayableHalves),
		UnpaidLeaveDays: Days(sl.UnpaidHalves), AbsentDays: Days(sl.AbsentHalves), GrossMinor: sl.GrossMinor,
		DeductionsMinor: sl.DeductionsMinor, NetMinor: sl.NetMinor, PayMode: sl.PayMode, Held: sl.Held,
		HoldReason: sl.HoldReason, PaidMinor: sl.PaidMinor, OutstandingMinor: sl.NetMinor - sl.PaidMinor,
		EmailedAt: sl.EmailedAt},
		RunID: r.ID, Period: periodKey(r.Period.Time), RunStatus: r.Status, BranchName: r.BranchName,
		DaysInMonth: sl.DaysInMonth, BankName: sl.BankName, AccountTitle: sl.AccountTitle,
		AccountNumber: sl.AccountNumber, PaidOn: fromPG(r.PaidOn), Lines: []Line{}}
	_ = json.Unmarshal(sl.Lines, &out.Lines)
	out.EmployerMinor = sl.EmployerMinor
	if out.Contributions, err = slipContributions(ctx, q, p.TenantID, sl.ID); err != nil {
		return out, r, err
	}
	ars, err := q.ArByPayslip(ctx, sqlc.ArByPayslipParams{TenantID: p.TenantID, PayslipID: sl.ID})
	if err != nil {
		return out, r, err
	}
	out.Arrears = make([]ArrearMonth, len(ars))
	for i, a := range ars {
		out.Arrears[i] = ArrearMonth{Period: periodKey(a.Period.Time), AmountMinor: a.AmountMinor, TaxableMinor: a.TaxableMinor}
	}
	if out.Payments, err = slipPayments(ctx, q, p.TenantID, sl.ID); err != nil {
		return out, r, err
	}
	if err := s.slipExtras(ctx, q, p.TenantID, &out, r.Period.Time); err != nil {
		return out, r, err
	}
	return out, r, nil
}

// RunPayslip returns one payslip of a run (staff view).
func (s *Service) RunPayslip(ctx context.Context, p *auth.Principal, runID, id uuid.UUID) (Payslip, error) {
	var out Payslip
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sl, r, err := s.payslip(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.ID != runID || !p.CanAccessBranch(r.BranchID) {
			return errPayslip
		}
		out = sl
		return nil
	})
	return out, err
}

// MyPayslipRow is a payslip in the self-service list.
type MyPayslipRow struct {
	ID              uuid.UUID `json:"id"`
	Period          string    `json:"period"`
	RunStatus       string    `json:"run_status"`
	PaidOn          Date      `json:"paid_on"`
	BranchName      string    `json:"branch_name"`
	GrossMinor      int64     `json:"gross_minor"`
	DeductionsMinor int64     `json:"deductions_minor"`
	NetMinor        int64     `json:"net_minor"`
}

// MyPayslips lists the caller's payslips from approved, paid or locked runs.
func (s *Service) MyPayslips(ctx context.Context, p *auth.Principal) ([]MyPayslipRow, error) {
	out := []MyPayslipRow{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.PrMyPayslips(ctx, sqlc.PrMyPayslipsParams{TenantID: p.TenantID, UserID: &p.UserID})
		for _, r := range rows {
			out = append(out, MyPayslipRow{ID: r.ID, Period: periodKey(r.Period.Time), RunStatus: r.RunStatus,
				PaidOn: fromPG(r.PaidOn), BranchName: r.BranchName, GrossMinor: r.GrossMinor,
				DeductionsMinor: r.DeductionsMinor, NetMinor: r.NetMinor})
		}
		return err
	})
	return out, err
}

func (s *Service) ownPayslip(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Payslip, sqlc.PrGetRunRow, error) {
	sl, r, err := s.payslip(ctx, q, p, id)
	if err != nil {
		return sl, r, err
	}
	me, err := q.PrMyEmployee(ctx, sqlc.PrMyEmployeeParams{TenantID: p.TenantID, UserID: &p.UserID})
	if err != nil || me != sl.EmployeeID || (r.Status != "approved" && r.Status != "paid" && r.Status != "locked") {
		return Payslip{}, r, errPayslip
	}
	return sl, r, nil
}

// MyPayslip returns one of the caller's own payslips.
func (s *Service) MyPayslip(ctx context.Context, p *auth.Principal, id uuid.UUID) (Payslip, error) {
	var out Payslip
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sl, _, err := s.ownPayslip(ctx, q, p, id)
		out = sl
		return err
	})
	return out, err
}

// ── Pay accounts ──

// PayAccount is how an employee is paid.
type PayAccount struct {
	PayMode       string  `json:"pay_mode"`
	BankName      *string `json:"bank_name"`
	AccountTitle  *string `json:"account_title"`
	AccountNumber *string `json:"account_number"`
}

type accountRequest struct {
	PayMode       string  `json:"pay_mode" validate:"required,oneof=bank cash cheque"`
	BankName      *string `json:"bank_name" validate:"omitempty,max=80"`
	AccountTitle  *string `json:"account_title" validate:"omitempty,max=120"`
	AccountNumber *string `json:"account_number" validate:"omitempty,max=40"`
}

// Account returns an employee's pay account (cash when none is recorded).
func (s *Service) Account(ctx context.Context, p *auth.Principal, employeeID uuid.UUID) (PayAccount, error) {
	out := PayAccount{PayMode: "cash"}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.employee(ctx, q, p, employeeID); err != nil {
			return err
		}
		a, err := q.PrAccount(ctx, sqlc.PrAccountParams{TenantID: p.TenantID, EmployeeID: employeeID})
		if database.IsNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		out = PayAccount{PayMode: a.PayMode, BankName: a.BankName, AccountTitle: a.AccountTitle, AccountNumber: a.AccountNumber}
		return nil
	})
	return out, err
}

// SetAccount records how an employee is paid; bank transfers need a bank and account number.
func (s *Service) SetAccount(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in accountRequest, m audit.Meta) (PayAccount, error) {
	out := PayAccount{PayMode: in.PayMode, BankName: trimPtr(in.BankName), AccountTitle: trimPtr(in.AccountTitle),
		AccountNumber: trimPtr(in.AccountNumber)}
	if out.PayMode == "bank" {
		if out.BankName == nil {
			return out, fieldErr("bank_name", "required", "Enter the bank.")
		}
		if out.AccountNumber == nil {
			return out, fieldErr("account_number", "required", "Enter the account number or IBAN.")
		}
		n := strings.ToUpper(strings.ReplaceAll(*out.AccountNumber, " ", ""))
		out.AccountNumber = &n
	} else {
		out.BankName, out.AccountNumber = nil, nil
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, employeeID)
		if err != nil {
			return err
		}
		if err := q.PrUpsertAccount(ctx, sqlc.PrUpsertAccountParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			EmployeeID: employeeID, PayMode: out.PayMode, BankName: out.BankName, AccountTitle: out.AccountTitle,
			AccountNumber: out.AccountNumber}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.account.set", "employee", employeeID, &e.BranchID, nil,
			map[string]any{"pay_mode": out.PayMode, "bank_name": out.BankName}, m)
	})
	return out, err
}

// ── Files ──

// BankFile is the CSV of bank transfers for an approved, paid or locked run.
func (s *Service) BankFile(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]byte, string, error) {
	var buf bytes.Buffer
	var name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.run(ctx, q, p, id)
		if err != nil {
			return err
		}
		if r.Status == "draft" || r.Status == "computed" {
			return apperr.Conflict("not_approved", "Approve the run before downloading the bank file.")
		}
		slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: id})
		if err != nil {
			return err
		}
		period, _ := time.Parse("2006-01", r.Period)
		ref := "Salary " + period.Format("Jan 2006")
		w := csv.NewWriter(&buf)
		_ = w.Write([]string{"Employee code", "Employee name", "Account title", "Bank", "Account number", "Amount", "Reference"})
		for _, sl := range slips {
			due := sl.NetMinor - sl.PaidMinor // what's still to send; held payslips wait for release (D109)
			if sl.PayMode != "bank" || due <= 0 || sl.Held {
				continue
			}
			title := sl.EmployeeName
			if sl.AccountTitle != nil {
				title = *sl.AccountTitle
			}
			_ = w.Write([]string{csvSafe(sl.EmployeeCode), csvSafe(sl.EmployeeName), csvSafe(title), csvSafe(deref(sl.BankName)),
				csvSafe(deref(sl.AccountNumber)), decimal(due), ref})
		}
		w.Flush()
		name = "salaries-" + strings.ReplaceAll(strings.ToLower(r.BranchName), " ", "-") + "-" + r.Period + ".csv"
		return w.Error()
	})
	return buf.Bytes(), name, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// decimal renders minor units as "12500.50".
func decimal(minor int64) string {
	return strconv.FormatInt(minor/100, 10) + "." + strconv.FormatInt(100+minor%100, 10)[1:]
}

// PayslipPDF renders one payslip of a run (staff view) or, with own, one of the caller's own payslips.
func (s *Service) PayslipPDF(ctx context.Context, p *auth.Principal, runID *uuid.UUID, id uuid.UUID, own bool) ([]byte, string, error) {
	var html []byte
	var name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var sl Payslip
		var r sqlc.PrGetRunRow
		var err error
		if own {
			sl, r, err = s.ownPayslip(ctx, q, p, id)
		} else {
			sl, r, err = s.payslip(ctx, q, p, id)
			if err == nil && (runID == nil || r.ID != *runID || !p.CanAccessBranch(r.BranchID)) {
				err = errPayslip
			}
		}
		if err != nil {
			return err
		}
		doc, err := s.slipDoc(ctx, q, p, r, []Payslip{sl})
		if err != nil {
			return err
		}
		html, err = RenderPayslips(doc)
		name = "payslip-" + sl.EmployeeCode + "-" + sl.Period + ".pdf"
		return err
	})
	if err != nil {
		return nil, "", err
	}
	out, err := s.renderPDF(ctx, html)
	return out, name, err
}

// RunPayslipsPDF renders every payslip of a run, a page each.
func (s *Service) RunPayslipsPDF(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]byte, string, error) {
	var html []byte
	var name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		run, err := s.run(ctx, q, p, id)
		if err != nil {
			return err
		}
		r, err := q.PrGetRun(ctx, sqlc.PrGetRunParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		slips := make([]Payslip, 0, len(run.Payslips))
		for _, row := range run.Payslips {
			sl, _, err := s.payslip(ctx, q, p, row.ID)
			if err != nil {
				return err
			}
			slips = append(slips, sl)
		}
		if len(slips) == 0 {
			return errEmptyRun
		}
		doc, err := s.slipDoc(ctx, q, p, r, slips)
		if err != nil {
			return err
		}
		html, err = RenderPayslips(doc)
		name = "payslips-" + strings.ReplaceAll(strings.ToLower(run.BranchName), " ", "-") + "-" + run.Period + ".pdf"
		return err
	})
	if err != nil {
		return nil, "", err
	}
	out, err := s.renderPDF(ctx, html)
	return out, name, err
}

func (s *Service) renderPDF(ctx context.Context, html []byte) ([]byte, error) {
	r := s.pdf
	if r == nil {
		r = pdf.Disabled{}
	}
	out, err := r.HTML(ctx, html)
	if errors.Is(err, pdf.ErrDisabled) {
		return nil, errPDFOff
	}
	return out, err
}

// postTransition accrues salaries when a run is approved and takes the accrual back when it is reopened.
func (s *Service) postTransition(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun, action string) error {
	if s.ledger == nil {
		return nil
	}
	label := PeriodLabel(r.Period.Time)
	switch action {
	case "approve":
		slips, err := q.PrPayslips(ctx, sqlc.PrPayslipsParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return err
		}
		schemes, err := q.PcByRun(ctx, sqlc.PcByRunParams{TenantID: p.TenantID, PayrollRunID: r.ID})
		if err != nil {
			return err
		}
		lines, err := AccrualLines(slips, schemes)
		if err != nil {
			return err
		}
		// Dated the month's last day so the expense lands in the month it was earned.
		return s.post(ctx, tx, p.TenantID, &p.UserID, GLEntry{BranchID: r.BranchID, On: r.Period.Time.AddDate(0, 1, -1),
			SourceType: srcPayroll, SourceID: &r.ID, Memo: "Salaries · " + label, Lines: lines})
	case "reopen":
		return s.ledger.ReversePayroll(ctx, tx, p.TenantID, &p.UserID, srcPayroll, r.ID, srcPayroll, s.clock.Now(),
			"Reopened payroll · "+label)
	}
	return nil
}
