package hr

import (
	"context"
	"fmt"
	"regexp"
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
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Calendar tells which days a branch is closed (School Setup, wired in internal/app).
type Calendar interface {
	ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) (map[time.Time]string, error)
}

// StaffLeave marks approved leave on staff attendance and takes it back off on cancellation (Attendance, wired in
// internal/app). Both run inside the caller's transaction.
type StaffLeave interface {
	MarkStaffLeave(ctx context.Context, tx pgx.Tx, tenantID, branchID, employeeID uuid.UUID, dates []time.Time, remarks string, by uuid.UUID) error
	ClearStaffLeave(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, dates []time.Time) error
}

const (
	permApply   = "hr.leave.apply"
	permApprove = "hr.leave.approve"
	permManage  = "hr.leave.manage"
	maxSpanDays = 90
	pastDays    = 30 // self-service may record leave this far back
)

// Days is an amount of leave in half-day steps, exchanged as a JSON number (1.5).
type Days int32

// MarshalJSON writes the number of days (halves / 2).
func (d Days) MarshalJSON() ([]byte, error) {
	if d%2 == 0 {
		return []byte(strconv.Itoa(int(d / 2))), nil
	}
	return []byte(fmt.Sprintf("%d.5", d/2)), nil
}

var daysRe = regexp.MustCompile(`^\d{1,3}(\.(0|5))?$`)

// UnmarshalJSON accepts 0–999 in steps of 0.5.
func (d *Days) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if !daysRe.MatchString(s) {
		return fmt.Errorf("days must be a number in steps of 0.5")
	}
	whole, half, _ := strings.Cut(s, ".")
	n, _ := strconv.Atoi(whole)
	*d = Days(n * 2)
	if half == "5" {
		*d++
	}
	return nil
}

// LeaveType is a kind of leave with its yearly quota.
type LeaveType struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Code            string    `json:"code"`
	YearlyQuota     Days      `json:"yearly_quota"`
	IsPaid          bool      `json:"is_paid"`
	CarryForwardMax Days      `json:"carry_forward_max"`
	AppliesTo       string    `json:"applies_to"`
	IsActive        bool      `json:"is_active"`
	Sort            int32     `json:"sort"`
}

type leaveTypeRequest struct {
	Name            string `json:"name" validate:"required,max=60"`
	Code            string `json:"code" validate:"omitempty,max=10"`
	YearlyQuota     Days   `json:"yearly_quota"`
	IsPaid          *bool  `json:"is_paid"`
	CarryForwardMax Days   `json:"carry_forward_max"`
	IsActive        *bool  `json:"is_active"`
	Sort            int32  `json:"sort"`
}

// Balance is an employee's allowance of one leave type in a year. Unpaid types have no limit (remaining is null).
type Balance struct {
	LeaveTypeID uuid.UUID `json:"leave_type_id"`
	Name        string    `json:"name"`
	Code        string    `json:"code"`
	IsPaid      bool      `json:"is_paid"`
	Allocated   Days      `json:"allocated"`
	Carried     Days      `json:"carried"`
	Used        Days      `json:"used"`
	Pending     Days      `json:"pending"`
	Remaining   *Days     `json:"remaining"`
}

type balanceRequest struct {
	EmployeeID  string `json:"employee_id" validate:"required,uuid"`
	LeaveTypeID string `json:"leave_type_id" validate:"required,uuid"`
	Year        int16  `json:"year" validate:"required,min=2000,max=2100"`
	Allocated   Days   `json:"allocated"`
	Carried     Days   `json:"carried"`
}

// LeaveRequest is one request for leave.
type LeaveRequest struct {
	ID            uuid.UUID  `json:"id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	EmployeeID    uuid.UUID  `json:"employee_id"`
	EmployeeName  string     `json:"employee_name"`
	EmployeeCode  string     `json:"employee_code"`
	LeaveTypeID   uuid.UUID  `json:"leave_type_id"`
	TypeName      string     `json:"type_name"`
	TypeCode      string     `json:"type_code"`
	IsPaid        bool       `json:"is_paid"`
	FromDate      Date       `json:"from_date"`
	ToDate        Date       `json:"to_date"`
	HalfDay       bool       `json:"half_day"`
	Days          Days       `json:"days"`
	Reason        string     `json:"reason"`
	Status        string     `json:"status"`
	ApproverID    *uuid.UUID `json:"approver_id"`
	ApproverName  string     `json:"approver_name,omitempty"`
	DecidedAt     *time.Time `json:"decided_at"`
	DecisionNote  *string    `json:"decision_note"`
	RequestedByMe bool       `json:"requested_by_me"`
	Mine          bool       `json:"mine"`
	CreatedAt     time.Time  `json:"created_at"`
}

type leaveRequestInput struct {
	EmployeeID  string  `json:"employee_id" validate:"omitempty,uuid"` // on behalf (hr.leave.manage); /my/leave ignores it
	LeaveTypeID string  `json:"leave_type_id" validate:"required,uuid"`
	FromDate    string  `json:"from_date" validate:"required,datetime=2006-01-02"`
	ToDate      string  `json:"to_date" validate:"required,datetime=2006-01-02"`
	HalfDay     bool    `json:"half_day"`
	Reason      *string `json:"reason" validate:"omitempty,max=1000"`
}

type decisionInput struct {
	Note *string `json:"note" validate:"omitempty,max=500"`
}

// MyLeave is the self-service view: who I am, my balances for the year and my requests.
type MyLeave struct {
	EmployeeID   uuid.UUID      `json:"employee_id"`
	EmployeeName string         `json:"employee_name"`
	Year         int16          `json:"year"`
	Balances     []Balance      `json:"balances"`
	Requests     []LeaveRequest `json:"requests"`
}

// LeaveFilter narrows the request list.
type LeaveFilter struct {
	EmployeeID, BranchID *uuid.UUID
	Status               string
	From, To             *time.Time
}

var (
	errLeaveType      = apperr.NotFound("Leave type")
	errLeaveRequest   = apperr.NotFound("Leave request")
	errEmployee       = apperr.NotFound("Employee")
	errNoEmployee     = apperr.Rule("no_employee_record", "Your login isn't linked to a staff record; ask HR to link it.")
	errNotPending     = apperr.Conflict("leave_not_pending", "Only pending requests can be approved or rejected.")
	errOwnRequest     = apperr.ForbiddenCode("own_request", "You can't approve or reject your own leave.")
	errOverlap        = apperr.Conflict("leave_overlap", "This overlaps another pending or approved leave.")
	errInsufficient   = apperr.Conflict("insufficient_balance", "Not enough leave left of this type.")
	errNoWorkingDays  = apperr.Rule("no_working_days", "Those dates are all weekly offs or holidays.")
	errLeaveTypeTaken = apperr.Conflict("leave_type_code_taken", "Another leave type already uses this code.")
	errCantCancel     = apperr.Conflict("leave_not_cancellable", "This leave can no longer be cancelled.")
	errInactiveType   = apperr.Rule("leave_type_inactive", "That leave type isn't in use.")
)

// defaultLeaveTypes are seeded the first time a school opens leave (D047).
var defaultLeaveTypes = []struct {
	name, code   string
	quota, carry Days
	paid         bool
}{
	{"Casual leave", "CL", 20, 0, true},
	{"Sick leave", "SL", 16, 0, true},
	{"Annual leave", "AL", 28, 14, true},
	{"Unpaid leave", "UL", 0, 0, false},
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) leaveAudit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity,
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

func ensureLeaveTypes(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) error {
	n, err := q.LeaveCountTypes(ctx, tenantID)
	if err != nil || n > 0 {
		return err
	}
	// Not set up yet: take the school's setup lock, then check again (another request may have just done it).
	if err := q.LeaveLockSetup(ctx, tenantID); err != nil {
		return err
	}
	if n, err = q.LeaveCountTypes(ctx, tenantID); err != nil || n > 0 {
		return err
	}
	for i, t := range defaultLeaveTypes {
		if err := q.LeaveInsertType(ctx, sqlc.LeaveInsertTypeParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID, Name: t.name,
			Code: t.code, QuotaHalves: int32(t.quota), IsPaid: t.paid, CarryHalves: int32(t.carry), AppliesTo: "staff",
			IsActive: true, Sort: int32(i + 1)}); err != nil { //nolint:gosec // tiny
			return err
		}
	}
	return nil
}

func typeOut(r sqlc.LeaveGetTypeRow) LeaveType {
	return LeaveType{ID: r.ID, Name: r.Name, Code: r.Code, YearlyQuota: Days(r.QuotaHalves), IsPaid: r.IsPaid,
		CarryForwardMax: Days(r.CarryHalves), AppliesTo: r.AppliesTo, IsActive: r.IsActive, Sort: r.Sort}
}

// LeaveTypes lists the school's leave types (seeding the defaults on first use).
func (s *Service) LeaveTypes(ctx context.Context, p *auth.Principal) ([]LeaveType, error) {
	out := []LeaveType{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		rows, err := q.LeaveListTypes(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, typeOut(sqlc.LeaveGetTypeRow(r)))
		}
		return err
	})
	return out, err
}

var codeRe = regexp.MustCompile(`^[A-Z0-9_]{1,10}$`)

func (in *leaveTypeRequest) clean() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	if in.Name == "" {
		return fieldErr("name", "required", "Name the leave type.")
	}
	if in.Code == "" {
		for _, w := range strings.Fields(in.Name) {
			if r := w[0]; r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' {
				in.Code += strings.ToUpper(string(r))
			}
		}
	}
	if !codeRe.MatchString(in.Code) {
		return fieldErr("code", "format", "Use up to 10 capital letters, digits or _.")
	}
	return nil
}

// SaveLeaveType creates (id nil) or updates a leave type. The code can't change once created.
func (s *Service) SaveLeaveType(ctx context.Context, p *auth.Principal, id *uuid.UUID, in leaveTypeRequest, m audit.Meta) (LeaveType, error) {
	if err := in.clean(); err != nil {
		return LeaveType{}, err
	}
	paid, active := true, true
	if in.IsPaid != nil {
		paid = *in.IsPaid
	}
	if in.IsActive != nil {
		active = *in.IsActive
	}
	var out LeaveType
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		var before any
		tid := uuid.Must(uuid.NewV7())
		if id == nil {
			if err := q.LeaveInsertType(ctx, sqlc.LeaveInsertTypeParams{ID: tid, TenantID: p.TenantID, Name: in.Name, Code: in.Code,
				QuotaHalves: int32(in.YearlyQuota), IsPaid: paid, CarryHalves: int32(in.CarryForwardMax), AppliesTo: "staff",
				IsActive: active, Sort: in.Sort}); err != nil {
				if _, ok := database.IsUniqueViolation(err); ok {
					return errLeaveTypeTaken
				}
				return err
			}
		} else {
			tid = *id
			old, err := q.LeaveGetType(ctx, sqlc.LeaveGetTypeParams{TenantID: p.TenantID, ID: tid})
			if database.IsNoRows(err) {
				return errLeaveType
			} else if err != nil {
				return err
			}
			before = typeOut(old)
			if _, err := q.LeaveUpdateType(ctx, sqlc.LeaveUpdateTypeParams{Name: in.Name, QuotaHalves: int32(in.YearlyQuota),
				IsPaid: paid, CarryHalves: int32(in.CarryForwardMax), IsActive: active, Sort: in.Sort, TenantID: p.TenantID,
				ID: tid}); err != nil {
				return err
			}
		}
		r, err := q.LeaveGetType(ctx, sqlc.LeaveGetTypeParams{TenantID: p.TenantID, ID: tid})
		if err != nil {
			return err
		}
		out = typeOut(r)
		return s.leaveAudit(ctx, tx, p, "hr.leave_type.save", "leave_type", tid, nil, before, out, m)
	})
	return out, err
}

// ensureBalance creates the employee's balance for a type and year if missing: the type's quota, plus what was
// left last year up to the carry-forward cap. It returns the locked row.
func ensureBalance(ctx context.Context, q *sqlc.Queries, tenantID, employeeID uuid.UUID, t sqlc.LeaveGetTypeRow, year int16) (sqlc.LeaveLockBalanceRow, error) {
	key := sqlc.LeaveLockBalanceParams{TenantID: tenantID, EmployeeID: employeeID, LeaveTypeID: t.ID, Year: year}
	b, err := q.LeaveLockBalance(ctx, key)
	if err == nil || !database.IsNoRows(err) {
		return b, err
	}
	var carried int32
	if t.CarryHalves > 0 {
		prev, err := q.LeaveGetBalance(ctx, sqlc.LeaveGetBalanceParams{TenantID: tenantID, EmployeeID: employeeID,
			LeaveTypeID: t.ID, Year: year - 1})
		switch {
		case err == nil:
			carried = max(0, min(t.CarryHalves, prev.AllocatedHalves+prev.CarriedHalves-prev.UsedHalves))
		case !database.IsNoRows(err):
			return b, err
		}
	}
	if err := q.LeaveInsertBalance(ctx, sqlc.LeaveInsertBalanceParams{ID: uuid.Must(uuid.NewV7()), TenantID: tenantID,
		EmployeeID: employeeID, LeaveTypeID: t.ID, Year: year, AllocatedHalves: t.QuotaHalves, CarriedHalves: carried}); err != nil {
		return b, err
	}
	return q.LeaveLockBalance(ctx, key)
}

func (s *Service) balances(ctx context.Context, q *sqlc.Queries, tenantID, employeeID uuid.UUID, year int16) ([]Balance, error) {
	types, err := q.LeaveListTypes(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	for _, t := range types {
		if t.IsActive && t.AppliesTo != "student" {
			if _, err := ensureBalance(ctx, q, tenantID, employeeID, sqlc.LeaveGetTypeRow(t), year); err != nil {
				return nil, err
			}
		}
	}
	rows, err := q.LeaveListBalances(ctx, sqlc.LeaveListBalancesParams{EmployeeID: employeeID, Year: year, TenantID: tenantID})
	if err != nil {
		return nil, err
	}
	out := make([]Balance, 0, len(rows))
	for _, r := range rows {
		tid := r.LeaveTypeID
		pending, err := q.LeavePendingHalves(ctx, sqlc.LeavePendingHalvesParams{TenantID: tenantID, EmployeeID: &employeeID,
			LeaveTypeID: &tid, Year: int32(year), ExcludeID: uuid.Nil})
		if err != nil {
			return nil, err
		}
		b := Balance{LeaveTypeID: r.LeaveTypeID, Name: r.Name, Code: r.Code, IsPaid: r.IsPaid, Allocated: Days(r.AllocatedHalves),
			Carried: Days(r.CarriedHalves), Used: Days(r.UsedHalves), Pending: Days(pending)}
		if r.IsPaid {
			left := b.Allocated + b.Carried - b.Used
			b.Remaining = &left
		}
		out = append(out, b)
	}
	return out, nil
}

func (s *Service) employee(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LeaveEmployeeRow, error) {
	e, err := q.LeaveEmployee(ctx, sqlc.LeaveEmployeeParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(e.BranchID) {
		return e, errEmployee
	}
	return e, err
}

func (s *Service) myEmployee(ctx context.Context, q *sqlc.Queries, p *auth.Principal) (sqlc.LeaveEmployeeRow, error) {
	e, err := q.LeaveEmployeeByUser(ctx, sqlc.LeaveEmployeeByUserParams{TenantID: p.TenantID, UserID: &p.UserID})
	if database.IsNoRows(err) {
		return sqlc.LeaveEmployeeRow{}, errNoEmployee
	}
	return sqlc.LeaveEmployeeRow(e), err
}

func (s *Service) thisYear(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) int16 {
	return int16(s.localToday(ctx, q, tenantID).Year()) //nolint:gosec // calendar year
}

// localToday is the school's local date.
func (s *Service) localToday(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	now := s.clock.Now()
	if tz, err := q.HrTenantZone(ctx, tenantID); err == nil {
		if loc, err := time.LoadLocation(tz); err == nil {
			now = now.In(loc)
		}
	}
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

// Balances returns an employee's balances for a year (default this year).
func (s *Service) Balances(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, year int16) ([]Balance, error) {
	var out []Balance
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.employee(ctx, q, p, employeeID); err != nil {
			return err
		}
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		if year == 0 {
			year = s.thisYear(ctx, q, p.TenantID)
		}
		var err error
		out, err = s.balances(ctx, q, p.TenantID, employeeID, year)
		return err
	})
	return out, err
}

// SetBalance changes an employee's allocation (and carried days) of a type for a year.
func (s *Service) SetBalance(ctx context.Context, p *auth.Principal, in balanceRequest, m audit.Meta) ([]Balance, error) {
	empID, typeID := uuid.MustParse(in.EmployeeID), uuid.MustParse(in.LeaveTypeID)
	var out []Balance
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, empID)
		if err != nil {
			return err
		}
		t, err := q.LeaveGetType(ctx, sqlc.LeaveGetTypeParams{TenantID: p.TenantID, ID: typeID})
		if database.IsNoRows(err) {
			return errLeaveType
		} else if err != nil {
			return err
		}
		b, err := ensureBalance(ctx, q, p.TenantID, empID, t, in.Year)
		if err != nil {
			return err
		}
		if err := q.LeaveSetAllocated(ctx, sqlc.LeaveSetAllocatedParams{AllocatedHalves: int32(in.Allocated),
			CarriedHalves: int32(in.Carried), TenantID: p.TenantID, ID: b.ID}); err != nil {
			return err
		}
		if out, err = s.balances(ctx, q, p.TenantID, empID, in.Year); err != nil {
			return err
		}
		return s.leaveAudit(ctx, tx, p, "hr.leave_balance.set", "leave_balance", b.ID, &e.BranchID,
			map[string]any{"allocated": Days(b.AllocatedHalves), "carried": Days(b.CarriedHalves)},
			map[string]any{"employee_id": empID, "leave_type": t.Code, "year": in.Year, "allocated": in.Allocated, "carried": in.Carried}, m)
	})
	return out, err
}

func requestOut(r sqlc.LeaveGetRequestRow, p *auth.Principal) LeaveRequest {
	out := LeaveRequest{ID: r.ID, BranchID: r.BranchID, EmployeeName: r.EmployeeName, EmployeeCode: r.EmployeeCode,
		TypeName: r.TypeName, TypeCode: r.TypeCode, IsPaid: r.IsPaid, FromDate: fromPG(r.FromDate), ToDate: fromPG(r.ToDate),
		HalfDay: r.HalfDay, Days: Days(r.DaysHalves), Reason: r.Reason, Status: r.Status, ApproverID: r.ApproverID,
		ApproverName: r.ApproverName, DecidedAt: r.DecidedAt, DecisionNote: r.DecisionNote,
		RequestedByMe: r.RequestedByUserID == p.UserID, Mine: r.EmployeeUserID != nil && *r.EmployeeUserID == p.UserID,
		CreatedAt: r.CreatedAt}
	if r.EmployeeID != nil {
		out.EmployeeID = *r.EmployeeID
	}
	if r.LeaveTypeID != nil {
		out.LeaveTypeID = *r.LeaveTypeID
	}
	return out
}

// workingDates lists the days from..to the branch is open.
func (s *Service) workingDates(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) ([]time.Time, error) {
	closed := map[time.Time]string{}
	if s.calendar != nil {
		var err error
		if closed, err = s.calendar.ClosedDays(ctx, tx, tenantID, branchID, from, to); err != nil {
			return nil, err
		}
	}
	var out []time.Time
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		if _, shut := closed[d]; !shut {
			out = append(out, d)
		}
	}
	return out, nil
}

// apply files a request for e. self = the employee is asking (self-service limits apply).
func (s *Service) apply(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, e sqlc.LeaveEmployeeRow,
	in leaveRequestInput, self bool, m audit.Meta) (LeaveRequest, error) {
	from, _ := time.Parse(time.DateOnly, in.FromDate)
	to, _ := time.Parse(time.DateOnly, in.ToDate)
	switch {
	case to.Before(from):
		return LeaveRequest{}, fieldErr("to_date", "before_from", "The last day can't be before the first.")
	case to.Sub(from) > maxSpanDays*24*time.Hour:
		return LeaveRequest{}, fieldErr("to_date", "too_long", "A request can cover at most 90 days.")
	case from.Year() != to.Year():
		return LeaveRequest{}, fieldErr("to_date", "year", "Split leave that crosses the new year into two requests.")
	case in.HalfDay && !from.Equal(to):
		return LeaveRequest{}, fieldErr("half_day", "one_day", "A half day is a single date.")
	case e.JoiningDate.Valid && from.Before(e.JoiningDate.Time):
		return LeaveRequest{}, fieldErr("from_date", "before_joining", "That's before the joining date.")
	case e.ExitDate.Valid && to.After(e.ExitDate.Time):
		return LeaveRequest{}, fieldErr("to_date", "after_exit", "That's after the exit date.")
	}
	if self && from.Before(s.localToday(ctx, q, p.TenantID).AddDate(0, 0, -pastDays)) {
		return LeaveRequest{}, fieldErr("from_date", "too_old", "Leave more than 30 days ago is recorded by HR.")
	}
	t, err := q.LeaveGetType(ctx, sqlc.LeaveGetTypeParams{TenantID: p.TenantID, ID: uuid.MustParse(in.LeaveTypeID)})
	if database.IsNoRows(err) {
		return LeaveRequest{}, fieldErr("leave_type_id", "exists", "Leave type not found.")
	} else if err != nil {
		return LeaveRequest{}, err
	}
	if !t.IsActive || t.AppliesTo == "student" {
		return LeaveRequest{}, errInactiveType
	}
	dates, err := s.workingDates(ctx, tx, p.TenantID, e.BranchID, from, to)
	if err != nil {
		return LeaveRequest{}, err
	}
	if len(dates) == 0 {
		return LeaveRequest{}, errNoWorkingDays
	}
	halves := int32(len(dates) * 2) //nolint:gosec // ≤ 182
	if in.HalfDay {
		halves = 1
	}
	if n, err := q.LeaveOverlaps(ctx, sqlc.LeaveOverlapsParams{TenantID: p.TenantID, EmployeeID: &e.ID,
		FromDate: pgDate(&from), ToDate: pgDate(&to), ExcludeID: uuid.Nil}); err != nil {
		return LeaveRequest{}, err
	} else if n > 0 {
		return LeaveRequest{}, errOverlap
	}
	year := int16(from.Year()) //nolint:gosec // calendar year
	if t.IsPaid {
		b, err := ensureBalance(ctx, q, p.TenantID, e.ID, t, year)
		if err != nil {
			return LeaveRequest{}, err
		}
		pending, err := q.LeavePendingHalves(ctx, sqlc.LeavePendingHalvesParams{TenantID: p.TenantID, EmployeeID: &e.ID,
			LeaveTypeID: &t.ID, Year: int32(year), ExcludeID: uuid.Nil})
		if err != nil {
			return LeaveRequest{}, err
		}
		if halves > b.AllocatedHalves+b.CarriedHalves-b.UsedHalves-pending {
			return LeaveRequest{}, errInsufficient
		}
	}
	id := uuid.Must(uuid.NewV7())
	reason := ""
	if r := trimPtr(in.Reason); r != nil {
		reason = *r
	}
	if err := q.LeaveInsertRequest(ctx, sqlc.LeaveInsertRequestParams{ID: id, TenantID: p.TenantID, BranchID: e.BranchID,
		EmployeeID: &e.ID, LeaveTypeID: &t.ID, FromDate: pgDate(&from), ToDate: pgDate(&to), HalfDay: in.HalfDay,
		DaysHalves: halves, Reason: reason, RequestedBy: p.UserID}); err != nil {
		return LeaveRequest{}, err
	}
	r, err := q.LeaveGetRequest(ctx, sqlc.LeaveGetRequestParams{TenantID: p.TenantID, ID: id})
	if err != nil {
		return LeaveRequest{}, err
	}
	out := requestOut(r, p)
	if s.approvals != nil {
		requester := r.EmployeeUserID
		if requester == nil {
			requester = &p.UserID
		}
		if _, err := s.approvals.Open(ctx, tx, p, leaveSubject(out, requester)); err != nil {
			return LeaveRequest{}, err
		}
	}
	return out, s.leaveAudit(ctx, tx, p, "hr.leave.apply", "leave_request", id, &e.BranchID, nil, out, m)
}

// ApplyForMe files a leave request for the signed-in staff member.
func (s *Service) ApplyForMe(ctx context.Context, p *auth.Principal, in leaveRequestInput, m audit.Meta) (LeaveRequest, error) {
	var out LeaveRequest
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.myEmployee(ctx, q, p)
		if err != nil {
			return err
		}
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		out, err = s.apply(ctx, tx, q, p, e, in, true, m)
		return err
	})
	return out, err
}

// ApplyFor files a leave request on behalf of an employee (HR).
func (s *Service) ApplyFor(ctx context.Context, p *auth.Principal, in leaveRequestInput, m audit.Meta) (LeaveRequest, error) {
	if in.EmployeeID == "" {
		return LeaveRequest{}, fieldErr("employee_id", "required", "Pick the employee.")
	}
	var out LeaveRequest
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		e, err := s.employee(ctx, q, p, uuid.MustParse(in.EmployeeID))
		if err != nil {
			return err
		}
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		out, err = s.apply(ctx, tx, q, p, e, in, false, m)
		return err
	})
	return out, err
}

// MyLeave returns the signed-in staff member's balances and requests for a year.
func (s *Service) MyLeave(ctx context.Context, p *auth.Principal, year int16) (MyLeave, error) {
	var out MyLeave
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		e, err := s.myEmployee(ctx, q, p)
		if err != nil {
			return err
		}
		if err := ensureLeaveTypes(ctx, q, p.TenantID); err != nil {
			return err
		}
		if year == 0 {
			year = s.thisYear(ctx, q, p.TenantID)
		}
		out = MyLeave{EmployeeID: e.ID, EmployeeName: e.FullName, Year: year, Requests: []LeaveRequest{}}
		if out.Balances, err = s.balances(ctx, q, p.TenantID, e.ID, year); err != nil {
			return err
		}
		start := time.Date(int(year), 1, 1, 0, 0, 0, 0, time.UTC)
		end := time.Date(int(year), 12, 31, 0, 0, 0, 0, time.UTC)
		rows, err := q.LeaveListRequests(ctx, sqlc.LeaveListRequestsParams{TenantID: p.TenantID, EmployeeID: &e.ID,
			FromDate: pgDate(&start), ToDate: pgDate(&end), Lim: 500})
		for _, r := range rows {
			out.Requests = append(out.Requests, requestOut(sqlc.LeaveGetRequestRow(r), p))
		}
		return err
	})
	return out, err
}

// ListRequests pages leave requests (newest first) within the caller's branches.
func (s *Service) ListRequests(ctx context.Context, p *auth.Principal, f LeaveFilter, page httpx.PageParams) ([]LeaveRequest, httpx.ListMeta, error) {
	arg := sqlc.LeaveListRequestsParams{TenantID: p.TenantID, EmployeeID: f.EmployeeID, BranchID: f.BranchID,
		FromDate: pgDate(f.From), ToDate: pgDate(f.To), Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if page.Cursor != nil {
		arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []LeaveRequest{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LeaveListRequests(ctx, arg)
		for _, r := range rows {
			out = append(out, requestOut(sqlc.LeaveGetRequestRow(r), p))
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
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// loadRequest reads a request the caller may see: their own, or (with approve/manage) one in their branches.
func (s *Service) loadRequest(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, lock bool) (LeaveRequest, error) {
	out, err := fetchRequest(ctx, q, p, id, lock)
	if err != nil {
		return LeaveRequest{}, err
	}
	staff := (p.Can(permApprove) || p.Can(permManage)) && p.CanAccessBranch(out.BranchID)
	if !staff && !out.Mine && !out.RequestedByMe {
		return LeaveRequest{}, errLeaveRequest
	}
	return out, nil
}

// fetchRequest reads a request without access checks (callers check).
func fetchRequest(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, lock bool) (LeaveRequest, error) {
	if lock {
		if _, err := q.LeaveLockRequest(ctx, sqlc.LeaveLockRequestParams{TenantID: p.TenantID, ID: id}); database.IsNoRows(err) {
			return LeaveRequest{}, errLeaveRequest
		} else if err != nil {
			return LeaveRequest{}, err
		}
	}
	r, err := q.LeaveGetRequest(ctx, sqlc.LeaveGetRequestParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return LeaveRequest{}, errLeaveRequest
	} else if err != nil {
		return LeaveRequest{}, err
	}
	return requestOut(r, p), nil
}

// GetRequest returns one request.
func (s *Service) GetRequest(ctx context.Context, p *auth.Principal, id uuid.UUID) (LeaveRequest, error) {
	var out LeaveRequest
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) (err error) {
		out, err = s.loadRequest(ctx, q, p, id, false)
		return err
	})
	return out, err
}

// Decide approves or rejects a pending request. Approving takes the days off the balance (paid types) and marks
// the working days as leave on staff attendance (full days only).
func (s *Service) Decide(ctx context.Context, p *auth.Principal, id uuid.UUID, approve bool, in decisionInput, m audit.Meta) (LeaveRequest, error) {
	var out LeaveRequest
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRequest(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		if !p.CanAccessBranch(r.BranchID) || !p.Can(permApprove) {
			return errLeaveRequest
		}
		if r.Status != "pending" {
			return errNotPending
		}
		if r.Mine {
			return errOwnRequest
		}
		if s.approvals != nil {
			res, err := s.approvals.Decide(ctx, tx, p, leaveSubject(r, s.employeeUser(ctx, q, p, id)), approve, deref(trimPtr(in.Note)))
			if err != nil {
				return err
			}
			if res.Workflow && !res.Final {
				out, err = s.loadRequest(ctx, q, p, id, false)
				return err
			}
		}
		out, err = s.finishLeave(ctx, tx, q, p, r, approve, trimPtr(in.Note), m)
		return err
	})
	return out, err
}

// takeLeave applies (sign 1) or returns (sign -1) an approved request's days: balance and attendance marks.
func (s *Service) takeLeave(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r LeaveRequest, sign int32) error {
	t, err := q.LeaveGetType(ctx, sqlc.LeaveGetTypeParams{TenantID: p.TenantID, ID: r.LeaveTypeID})
	if err != nil {
		return err
	}
	b, err := ensureBalance(ctx, q, p.TenantID, r.EmployeeID, t, int16(r.FromDate.Year())) //nolint:gosec // year
	if err != nil {
		return err
	}
	// Unpaid types count as used too, with no limit.
	if sign > 0 && t.IsPaid && int32(r.Days) > b.AllocatedHalves+b.CarriedHalves-b.UsedHalves {
		return errInsufficient
	}
	delta := max(sign*int32(r.Days), -b.UsedHalves)
	if err := q.LeaveAddUsed(ctx, sqlc.LeaveAddUsedParams{DeltaHalves: delta, TenantID: p.TenantID, ID: b.ID}); err != nil {
		return err
	}
	if r.HalfDay || s.attendance == nil {
		return nil
	}
	dates, err := s.workingDates(ctx, tx, p.TenantID, r.BranchID, r.FromDate.Time, r.ToDate.Time)
	if err != nil || len(dates) == 0 {
		return err
	}
	if sign > 0 {
		return s.attendance.MarkStaffLeave(ctx, tx, p.TenantID, r.BranchID, r.EmployeeID, dates, r.TypeName, p.UserID)
	}
	return s.attendance.ClearStaffLeave(ctx, tx, p.TenantID, r.EmployeeID, dates)
}

// Cancel withdraws a request. Pending: by the employee, whoever filed it, or HR. Approved: by an approver or HR at
// any time, or by the employee before it starts; the days go back to the balance and the leave marks come off.
func (s *Service) Cancel(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (LeaveRequest, error) {
	var out LeaveRequest
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.loadRequest(ctx, q, p, id, true)
		if err != nil {
			return err
		}
		staff := (p.Can(permApprove) || p.Can(permManage)) && p.CanAccessBranch(r.BranchID)
		switch {
		case r.Status == "pending":
			if s.approvals != nil {
				if err := s.approvals.Withdraw(ctx, tx, p, approval.TypeLeave, r.ID); err != nil {
					return err
				}
			}
		case r.Status == "approved" && (staff || r.Mine && r.FromDate.After(s.localToday(ctx, q, p.TenantID))):
			if err := s.takeLeave(ctx, tx, q, p, r, -1); err != nil {
				return err
			}
		default:
			return errCantCancel
		}
		out, err = s.markCancelled(ctx, tx, q, p, r, m)
		return err
	})
	return out, err
}

// markCancelled sets a loaded request to cancelled (approved days must already be given back) and audits it.
func (s *Service) markCancelled(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, r LeaveRequest, m audit.Meta) (LeaveRequest, error) {
	now := s.clock.Now()
	if err := q.LeaveDecide(ctx, sqlc.LeaveDecideParams{Status: "cancelled", ApproverID: r.ApproverID, DecidedAt: &now,
		DecisionNote: r.DecisionNote, TenantID: p.TenantID, ID: r.ID}); err != nil {
		return LeaveRequest{}, err
	}
	out, err := fetchRequest(ctx, q, p, r.ID, false)
	if err != nil {
		return LeaveRequest{}, err
	}
	return out, s.leaveAudit(ctx, tx, p, "hr.leave.cancel", "leave_request", r.ID, &r.BranchID,
		map[string]any{"status": r.Status}, map[string]any{"status": out.Status}, m)
}
