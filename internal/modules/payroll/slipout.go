package payroll

// P6 Payslips out (D110): what a payslip shows beyond pay (year to date, leave balance, attendance), and emailing
// payslips — on lock when the school asks for it, or on demand from a paid or locked run.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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

const optionsKey = "payroll.payslip_options"


var errEmailStatus = apperr.Conflict("email_not_ready", "Payslips can be emailed once the run is paid or locked.")

// PayslipOptions is what the school puts on payslips and whether locking a run emails them.
type PayslipOptions struct {
	EmailOnLock    bool `json:"email_on_lock"`
	ShowYTD        bool `json:"show_ytd"`
	ShowLeave      bool `json:"show_leave"`
	ShowAttendance bool `json:"show_attendance"`
}

// DefaultPayslipOptions: year to date on, the rest off.
func DefaultPayslipOptions() PayslipOptions { return PayslipOptions{ShowYTD: true} }

type payslipOptionsRequest struct {
	EmailOnLock    *bool `json:"email_on_lock" validate:"required"`
	ShowYTD        *bool `json:"show_ytd" validate:"required"`
	ShowLeave      *bool `json:"show_leave" validate:"required"`
	ShowAttendance *bool `json:"show_attendance" validate:"required"`
}

// SlipYTD is pay from the start of the tax year to the payslip's month.
type SlipYTD struct {
	FiscalYear      string `json:"fiscal_year"`
	FromPeriod      string `json:"from_period"`
	Months          int    `json:"months"`
	GrossMinor      int64  `json:"gross_minor"`
	TaxMinor        int64  `json:"tax_minor"`
	DeductionsMinor int64  `json:"deductions_minor"`
	NetMinor        int64  `json:"net_minor"`
	EmployerMinor   int64  `json:"employer_minor"`
}

// SlipLeave is one leave type's balance for the payslip's calendar year, as it stands now.
type SlipLeave struct {
	Name      string `json:"name"`
	Code      string `json:"code"`
	IsPaid    bool   `json:"is_paid"`
	Allowed   Days   `json:"allowed"`
	Used      Days   `json:"used"`
	Remaining Days   `json:"remaining"`
}

// SlipAttendance counts the employee's attendance marks in the payslip's month.
type SlipAttendance struct {
	Marked          int `json:"marked"`
	Present         int `json:"present"`
	Late            int `json:"late"`
	HalfDay         int `json:"half_day"`
	Absent          int `json:"absent"`
	OnLeave         int `json:"on_leave"`
	LeftEarly       int `json:"left_early"`
	OvertimeMinutes int `json:"overtime_minutes"`
}

// EmailResult says what an email request did.
type EmailResult struct {
	Sent    int           `json:"sent"`
	Held    int           `json:"held"`
	NoEmail []NoEmailSlip `json:"no_email"`
}

// NoEmailSlip is a payslip that couldn't be emailed for want of an address.
type NoEmailSlip struct {
	PayslipID    uuid.UUID `json:"payslip_id"`
	EmployeeName string    `json:"employee_name"`
	EmployeeCode string    `json:"employee_code"`
}

type emailRequest struct {
	PayslipIDs []uuid.UUID `json:"payslip_ids" validate:"omitempty,max=2000"`
}

func payslipOptions(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (PayslipOptions, error) {
	out := DefaultPayslipOptions()
	raw, err := q.PlSetting(ctx, sqlc.PlSettingParams{TenantID: tenantID, Key: optionsKey})
	if database.IsNoRows(err) {
		return out, nil
	} else if err != nil {
		return out, err
	}
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

// PayslipOptions returns the school's payslip options.
func (s *Service) PayslipOptions(ctx context.Context, p *auth.Principal) (PayslipOptions, error) {
	var out PayslipOptions
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = payslipOptions(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

// SetPayslipOptions saves them; they apply to every payslip shown or emailed from now on.
func (s *Service) SetPayslipOptions(ctx context.Context, p *auth.Principal, in payslipOptionsRequest, m audit.Meta) (PayslipOptions, error) {
	o := PayslipOptions{EmailOnLock: *in.EmailOnLock, ShowYTD: *in.ShowYTD, ShowLeave: *in.ShowLeave, ShowAttendance: *in.ShowAttendance}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := payslipOptions(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(o)
		if err := q.PoSaveSetting(ctx, sqlc.PoSaveSettingParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			Key: optionsKey, Value: raw, UpdatedBy: &p.UserID}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.payslip_options.set", "tenant", p.TenantID, nil, before, o, m)
	})
	return o, err
}

// slipExtras fills the parts of a payslip the school chose to show, and how often it was emailed.
func (s *Service) slipExtras(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, sl *Payslip, period time.Time) error {
	em, err := q.PoEmailed(ctx, sqlc.PoEmailedParams{TenantID: tenantID, ID: sl.ID})
	if err != nil {
		return err
	}
	sl.EmailCount = em.EmailCount
	o, err := payslipOptions(ctx, q, tenantID)
	if err != nil {
		return err
	}
	if o.ShowYTD {
		sm := s.fiscalStart(ctx, q, tenantID)
		fy := FiscalYear(period, sm)
		from, _ := fiscalRange(fy, sm)
		y, err := q.PoYtd(ctx, sqlc.PoYtdParams{TaxCode: CodeTax, TenantID: tenantID, EmployeeID: sl.EmployeeID,
			FromPeriod: pgDate(from), ToPeriod: pgDate(period), PayslipID: sl.ID})
		if err != nil {
			return err
		}
		sl.YTD = &SlipYTD{FiscalYear: FiscalYearLabel(fy, sm), FromPeriod: periodKey(from), Months: int(y.Months),
			GrossMinor: y.GrossMinor, TaxMinor: y.TaxMinor, DeductionsMinor: y.DeductionsMinor, NetMinor: y.NetMinor,
			EmployerMinor: y.EmployerMinor}
	}
	if o.ShowLeave {
		rows, err := q.PoLeave(ctx, sqlc.PoLeaveParams{TenantID: tenantID, EmployeeID: sl.EmployeeID,
			Year: int16(period.Year())}) //nolint:gosec // a calendar year
		if err != nil {
			return err
		}
		sl.Leave = []SlipLeave{}
		for _, r := range rows {
			allowed := r.AllocatedHalves + r.CarriedHalves
			if allowed == 0 && r.UsedHalves == 0 {
				continue // e.g. unpaid leave nobody took: nothing to show
			}
			sl.Leave = append(sl.Leave, SlipLeave{Name: r.Name, Code: r.Code, IsPaid: r.IsPaid, Allowed: Days(allowed),
				Used: Days(r.UsedHalves), Remaining: Days(max(allowed-r.UsedHalves, 0))})
		}
	}
	if o.ShowAttendance {
		a, err := q.PoAttendance(ctx, sqlc.PoAttendanceParams{TenantID: tenantID, EmployeeID: sl.EmployeeID,
			FromDate: pgDate(period), ToDate: pgDate(period.AddDate(0, 1, -1))})
		if err != nil {
			return err
		}
		sl.Attendance = &SlipAttendance{Marked: int(a.Marked), Present: int(a.Present), Late: int(a.Late),
			HalfDay: int(a.HalfDay), Absent: int(a.Absent), OnLeave: int(a.OnLeave), LeftEarly: int(a.LeftEarly),
			OvertimeMinutes: int(a.OvertimeMinutes)}
	}
	return nil
}

// EmailPayslips emails a paid or locked run's payslips (all, or the ones given) to each employee's address.
// Held payslips and staff with no email are skipped and reported.
func (s *Service) EmailPayslips(ctx context.Context, p *auth.Principal, runID uuid.UUID, in emailRequest, m audit.Meta) (EmailResult, error) {
	var out EmailResult
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRun(ctx, q, p, runID)
		if err != nil {
			return err
		}
		if r.Status != "paid" && r.Status != "locked" {
			return errEmailStatus
		}
		ref := strconv.FormatInt(s.clock.Now().UnixNano(), 36)
		if out, err = s.emailSlips(ctx, tx, q, p, r, in.PayslipIDs, ref); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "payroll.run.email", "payroll_run", runID, &r.BranchID, nil,
			map[string]any{"sent": out.Sent, "held": out.Held, "no_email": len(out.NoEmail), "payslips": len(in.PayslipIDs)}, m)
	})
	return out, err
}

// emailOnLock emails every payslip of a run being locked when the school asked for it.
func (s *Service) emailOnLock(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun) error {
	o, err := payslipOptions(ctx, q, p.TenantID)
	if err != nil || !o.EmailOnLock {
		return err
	}
	_, err = s.emailSlips(ctx, tx, q, p, r, nil, "lock")
	return err
}

func (s *Service) emailSlips(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r sqlc.PayrollRun,
	ids []uuid.UUID, ref string) (EmailResult, error) {
	out := EmailResult{NoEmail: []NoEmailSlip{}}
	rows, err := q.PoRecipients(ctx, sqlc.PoRecipientsParams{TenantID: p.TenantID, PayrollRunID: r.ID, Ids: ids})
	if err != nil {
		return out, err
	}
	if ids != nil && len(rows) != len(uniq(ids)) {
		return out, errPayslip
	}
	h, err := q.PrHeader(ctx, sqlc.PrHeaderParams{TenantID: p.TenantID, BranchID: r.BranchID})
	if err != nil {
		return out, err
	}
	paidOn := ""
	if r.PaidOn.Valid {
		paidOn = r.PaidOn.Time.Format("2 Jan 2006")
	}
	var notices []PayslipNotice
	var sent []uuid.UUID
	for _, row := range rows {
		switch {
		case row.Held:
			out.Held++
			continue
		case row.Email == "":
			out.NoEmail = append(out.NoEmail, NoEmailSlip{PayslipID: row.ID, EmployeeName: row.EmployeeName, EmployeeCode: row.EmployeeCode})
			continue
		}
		sl, _, err := s.payslip(ctx, q, p, row.ID)
		if err != nil {
			return out, err
		}
		notices = append(notices, PayslipNotice{Name: row.EmployeeName, Email: row.Email, Ref: row.ID.String() + ":" + ref,
			Vars: map[string]string{"payslip.period": PeriodLabel(r.Period.Time), "payslip.net": formatMinor(sl.NetMinor, h.Currency),
				"payslip.paid_on": paidOn, "payslip.text": SlipText(sl, h.Currency, h.BranchName, paidOn)}})
		sent = append(sent, row.ID)
	}
	if len(notices) == 0 || s.notify == nil {
		return out, nil
	}
	if err := s.notify.PayslipsEmailed(ctx, tx, p.TenantID, notices); err != nil {
		return out, err
	}
	out.Sent = len(sent)
	return out, q.PoMarkEmailed(ctx, sqlc.PoMarkEmailedParams{TenantID: p.TenantID, Ids: sent})
}

func uniq(ids []uuid.UUID) map[uuid.UUID]bool {
	m := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// SlipText renders a payslip as plain text for an email body.
func SlipText(sl Payslip, currency, branch, paidOn string) string {
	var b strings.Builder
	money := func(v int64) string { return formatMinor(v, currency) }
	fmt.Fprintf(&b, "Payslip · %s · %s\n", periodText(sl.Period), branch)
	fmt.Fprintf(&b, "%s (%s)", sl.EmployeeName, sl.EmployeeCode)
	if sl.DesignationName != "" {
		fmt.Fprintf(&b, " · %s", sl.DesignationName)
	}
	fmt.Fprintf(&b, "\nPaid days: %s of %d\n\nEarnings\n", HalvesLabel(int(sl.PayableDays)), sl.DaysInMonth)
	var deds []Line
	for _, l := range sl.Lines {
		if l.Kind == "deduction" {
			deds = append(deds, l)
			continue
		}
		fmt.Fprintf(&b, "  %s: %s\n", l.Name, money(l.AmountMinor))
	}
	fmt.Fprintf(&b, "  Gross: %s\n\nDeductions\n", money(sl.GrossMinor))
	if len(deds) == 0 {
		b.WriteString("  None\n")
	}
	for _, l := range deds {
		fmt.Fprintf(&b, "  %s: %s\n", l.Name, money(l.AmountMinor))
	}
	fmt.Fprintf(&b, "  Total: %s\n\nNet pay: %s\n", money(sl.DeductionsMinor), money(sl.NetMinor))
	if paidOn != "" {
		fmt.Fprintf(&b, "Paid on %s · %s\n", paidOn, modeLabel(sl.PayMode))
	}
	if y := sl.YTD; y != nil {
		fmt.Fprintf(&b, "\nYear to date (tax year %s, %d month%s)\n  Gross: %s\n  Income tax: %s\n  Deductions: %s\n  Net: %s\n",
			y.FiscalYear, y.Months, plural(y.Months), money(y.GrossMinor), money(y.TaxMinor), money(y.DeductionsMinor), money(y.NetMinor))
	}
	if len(sl.Leave) > 0 {
		b.WriteString("\nLeave balance\n")
		for _, l := range sl.Leave {
			fmt.Fprintf(&b, "  %s: %s of %s days left\n", l.Name, HalvesLabel(int(l.Remaining)), HalvesLabel(int(l.Allowed)))
		}
	}
	if a := sl.Attendance; a != nil {
		fmt.Fprintf(&b, "\nAttendance this month\n  %s\n", AttendanceText(*a))
	}
	return strings.TrimRight(b.String(), "\n")
}

// AttendanceText summarises a month's marks: "20 present · 2 late · 1 absent".
func AttendanceText(a SlipAttendance) string {
	if a.Marked == 0 {
		return "No attendance marked"
	}
	parts := []string{}
	add := func(n int, label string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, label))
		}
	}
	add(a.Present, "present")
	add(a.Late, "late")
	add(a.HalfDay, "half day")
	add(a.Absent, "absent")
	add(a.OnLeave, "on leave")
	add(a.LeftEarly, "left early")
	if a.OvertimeMinutes > 0 {
		parts = append(parts, fmt.Sprintf("%dh %02dm overtime", a.OvertimeMinutes/60, a.OvertimeMinutes%60))
	}
	return strings.Join(parts, " · ")
}

func periodText(key string) string {
	t, err := time.Parse("2006-01", key)
	if err != nil {
		return key
	}
	return PeriodLabel(t)
}

func modeLabel(m string) string {
	switch m {
	case "bank":
		return "Bank transfer"
	case "cheque":
		return "Cheque"
	}
	return "Cash"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ── handlers ──

func (h *handler) payslipOptions(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.PayslipOptions(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) setPayslipOptions(w http.ResponseWriter, r *http.Request) {
	var in payslipOptionsRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetPayslipOptions(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) emailPayslips(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", errRun)
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in emailRequest
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.EmailPayslips(r.Context(), auth.MustPrincipal(r.Context()), *id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
