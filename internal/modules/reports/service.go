package reports

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service computes dashboards.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
}

// Date is a calendar date rendered as YYYY-MM-DD.
type Date struct{ time.Time }

// MarshalJSON writes YYYY-MM-DD.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.Format(time.DateOnly)) }

var errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only see dashboards of your own branches.")

// scope is the branch filter: the requested branch, else the caller's branches, else nil (every branch).
func scope(p *auth.Principal, branchID *uuid.UUID) ([]uuid.UUID, error) {
	if branchID != nil {
		if !p.CanAccessBranch(*branchID) {
			return nil, errBranchScope
		}
		return []uuid.UUID{*branchID}, nil
	}
	if len(p.BranchIDs) > 0 {
		return p.BranchIDs, nil
	}
	return nil, nil
}

// window is "today" and "this month" in the school's time zone.
type window struct {
	today, monthStart, nextMonth, lastMonth time.Time // dates (UTC midnight)
	dayStart, dayEnd                        time.Time // instants
	monthStartTS, nextMonthTS, lastMonthTS  time.Time
}

func newWindow(now time.Time, tz string) window {
	loc, err := time.LoadLocation(tz)
	if err != nil {
		loc = time.UTC
	}
	l := now.In(loc)
	day := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
	month := time.Date(l.Year(), l.Month(), 1, 0, 0, 0, 0, loc)
	asDate := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return window{
		today: asDate(day), monthStart: asDate(month), nextMonth: asDate(month.AddDate(0, 1, 0)), lastMonth: asDate(month.AddDate(0, -1, 0)),
		dayStart: day, dayEnd: day.AddDate(0, 0, 1),
		monthStartTS: month, nextMonthTS: month.AddDate(0, 1, 0), lastMonthTS: month.AddDate(0, -1, 0),
	}
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

// ── Shared blocks ────────────────────────────────────────────────────────

// Ageing splits unpaid fees by days past due.
type Ageing struct {
	OutstandingMinor int64 `json:"outstanding_minor"`
	CurrentMinor     int64 `json:"current_minor"`
	D1To30Minor      int64 `json:"d1_30_minor"`
	D31To60Minor     int64 `json:"d31_60_minor"`
	D61To90Minor     int64 `json:"d61_90_minor"`
	D90PlusMinor     int64 `json:"d90_plus_minor"`
}

// ModeTotal is a collection total for one payment mode.
type ModeTotal struct {
	Mode        string `json:"mode"`
	AmountMinor int64  `json:"amount_minor"`
	Payments    int32  `json:"payments"`
}

// Collection is money received in a period.
type Collection struct {
	TotalMinor int64       `json:"total_minor"`
	Payments   int32       `json:"payments"`
	ByMode     []ModeTotal `json:"by_mode"`
}

func collected(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, branches []uuid.UUID, from, to time.Time) (Collection, error) {
	rows, err := q.ReportsCollectedByMode(ctx, sqlc.ReportsCollectedByModeParams{TenantID: tenantID, FromTs: from, ToTs: to, BranchIds: branches})
	out := Collection{ByMode: []ModeTotal{}}
	for _, r := range rows {
		out.ByMode = append(out.ByMode, ModeTotal(r))
		out.TotalMinor += r.AmountMinor
		out.Payments += r.Payments
	}
	return out, err
}

func ageing(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, branches []uuid.UUID, today time.Time) (Ageing, error) {
	r, err := q.ReportsAgeing(ctx, sqlc.ReportsAgeingParams{Today: pgDate(today), TenantID: tenantID, BranchIds: branches})
	return Ageing{r.OutstandingMinor, r.CurrentMinor, r.D130Minor, r.D3160Minor, r.D6190Minor, r.D90PlusMinor}, err
}

// read runs fns concurrently, each in its own tenant transaction, with the school's time window.
func (s *Service) read(ctx context.Context, p *auth.Principal, fns ...func(context.Context, *sqlc.Queries, window) error) (window, error) {
	var w window
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		t, err := sqlc.New(tx).ReportsTenantTimezone(ctx, p.TenantID)
		w = newWindow(s.clock.Now(), t.Timezone)
		return err
	})
	if err != nil {
		return w, err
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(4) // keep pool use modest
	for _, fn := range fns {
		g.Go(func() error {
			return database.WithTenantTx(gctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
				return fn(ctx, sqlc.New(tx), w)
			})
		})
	}
	return w, g.Wait()
}

// ── Admin dashboard ──────────────────────────────────────────────────────

// YearCount is enrolment in one academic year.
type YearCount struct {
	AcademicYearID uuid.UUID `json:"academic_year_id"`
	Name           string    `json:"name"`
	StartDate      Date      `json:"start_date"`
	Status         string    `json:"status"`
	Students       int32     `json:"students"`
}

// Event is an upcoming calendar entry.
type Event struct {
	ID        uuid.UUID  `json:"id"`
	BranchID  *uuid.UUID `json:"branch_id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	StartDate Date       `json:"start_date"`
	EndDate   Date       `json:"end_date"`
}

// AttendanceToday is today's student attendance from the daily registers taken so far.
type AttendanceToday struct {
	PresentPct     *float64 `json:"present_pct"` // (present + late + ½ half-day) / non-excused marks; nil until marked
	Marked         int32    `json:"marked"`
	SectionsMarked int32    `json:"sections_marked"`
}

// AdminDashboard is the owner/principal overview.
type AdminDashboard struct {
	AsOf     Date `json:"as_of"`
	Students struct {
		Active                 int32            `json:"active"`
		ByStatus               map[string]int32 `json:"by_status"`
		NewAdmissionsThisMonth int32            `json:"new_admissions_this_month"`
	} `json:"students"`
	EnrolmentTrend []YearCount `json:"enrolment_trend"`
	Staff          struct {
		Active  int32 `json:"active"`
		OnLeave int32 `json:"on_leave"`
	} `json:"staff"`
	Fees struct {
		BilledThisMonthMinor    int64  `json:"billed_this_month_minor"`
		CollectedThisMonthMinor int64  `json:"collected_this_month_minor"`
		CollectedTodayMinor     int64  `json:"collected_today_minor"`
		Ageing                  Ageing `json:"ageing"`
	} `json:"fees"`
	Attendance     AttendanceToday `json:"attendance"`
	UpcomingEvents []Event         `json:"upcoming_events"`
	Currency       string          `json:"currency"`
}

// Admin builds the owner/principal dashboard.
func (s *Service) Admin(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) (AdminDashboard, error) {
	branches, err := scope(p, branchID)
	if err != nil {
		return AdminDashboard{}, err
	}
	var out AdminDashboard
	out.Students.ByStatus = map[string]int32{}
	out.EnrolmentTrend, out.UpcomingEvents = []YearCount{}, []Event{}
	t := p.TenantID
	w, err := s.read(ctx, p,
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			rows, err := q.ReportsStudentsByStatus(ctx, sqlc.ReportsStudentsByStatusParams{TenantID: t, BranchIds: branches})
			for _, r := range rows {
				out.Students.ByStatus[r.Status] = r.Students
			}
			out.Students.Active = out.Students.ByStatus["active"]
			if err != nil {
				return err
			}
			out.Students.NewAdmissionsThisMonth, err = q.ReportsNewAdmissions(ctx, sqlc.ReportsNewAdmissionsParams{
				TenantID: t, FromDate: pgDate(w.monthStart), ToDate: pgDate(w.nextMonth), BranchIds: branches})
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, _ window) error {
			rows, err := q.ReportsEnrolmentTrend(ctx, sqlc.ReportsEnrolmentTrendParams{TenantID: t, BranchIds: branches})
			for i := len(rows) - 1; i >= 0; i-- { // oldest first
				r := rows[i]
				out.EnrolmentTrend = append(out.EnrolmentTrend, YearCount{r.ID, r.Name, Date{r.StartDate.Time}, r.Status, r.Students})
			}
			if err != nil {
				return err
			}
			staff, err := q.ReportsStaff(ctx, sqlc.ReportsStaffParams{TenantID: t, BranchIds: branches})
			for _, r := range staff {
				if r.Status == "active" {
					out.Staff.Active = r.Employees
				} else {
					out.Staff.OnLeave = r.Employees
				}
			}
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			b, err := q.ReportsBilled(ctx, sqlc.ReportsBilledParams{TenantID: t, FromDate: pgDate(w.monthStart), ToDate: pgDate(w.nextMonth), BranchIds: branches})
			if err != nil {
				return err
			}
			out.Fees.BilledThisMonthMinor = b.NetMinor
			month, err := collected(ctx, q, t, branches, w.monthStartTS, w.nextMonthTS)
			if err != nil {
				return err
			}
			today, err := collected(ctx, q, t, branches, w.dayStart, w.dayEnd)
			if err != nil {
				return err
			}
			out.Fees.CollectedThisMonthMinor, out.Fees.CollectedTodayMinor = month.TotalMinor, today.TotalMinor
			out.Fees.Ageing, err = ageing(ctx, q, t, branches, w.today)
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			rows, err := q.ReportsUpcomingEvents(ctx, sqlc.ReportsUpcomingEventsParams{
				TenantID: t, FromDate: pgDate(w.today), ToDate: pgDate(w.today.AddDate(0, 0, 30)), BranchIds: branches, Lim: 10})
			for _, r := range rows {
				out.UpcomingEvents = append(out.UpcomingEvents, Event{r.ID, r.BranchID, r.Type, r.Title, Date{r.StartDate.Time}, Date{r.EndDate.Time}})
			}
			if err != nil {
				return err
			}
			att, err := q.ReportsAttendanceDay(ctx, sqlc.ReportsAttendanceDayParams{TenantID: t, Date: pgDate(w.today), BranchIds: branches})
			if err != nil {
				return err
			}
			out.Attendance = AttendanceToday{Marked: att.Marked, SectionsMarked: att.SectionsMarked}
			if den := att.Marked - att.Excused; den > 0 {
				pct := math.Round((float64(att.Present)+float64(att.HalfDay)/2)/float64(den)*1000) / 10
				out.Attendance.PresentPct = &pct
			}
			tz, err := q.ReportsTenantTimezone(ctx, t)
			out.Currency = tz.Currency
			return err
		},
	)
	out.AsOf = Date{w.today}
	return out, err
}

// ── Accountant dashboard ─────────────────────────────────────────────────

// Defaulter is a student with overdue fees.
type Defaulter struct {
	StudentID     uuid.UUID `json:"student_id"`
	FullName      string    `json:"full_name"`
	AdmissionNo   string    `json:"admission_no"`
	BranchID      uuid.UUID `json:"branch_id"`
	OverdueMinor  int64     `json:"overdue_minor"`
	OldestDueDate Date      `json:"oldest_due_date"`
	DaysOverdue   int       `json:"days_overdue"`
	Invoices      int32     `json:"invoices"`
}

// RecentPayment is a row of the latest receipts.
type RecentPayment struct {
	ID          uuid.UUID `json:"id"`
	StudentID   uuid.UUID `json:"student_id"`
	StudentName string    `json:"student_name"`
	ReceiptNo   string    `json:"receipt_no"`
	AmountMinor int64     `json:"amount_minor"`
	Mode        string    `json:"mode"`
	PaidAt      time.Time `json:"paid_at"`
	Status      string    `json:"status"`
}

// AccountantDashboard is the fee desk overview.
type AccountantDashboard struct {
	AsOf            Date            `json:"as_of"`
	Today           Collection      `json:"today"`
	ThisMonthMinor  int64           `json:"this_month_minor"`
	LastMonthMinor  int64           `json:"last_month_minor"`
	BilledThisMonth int64           `json:"billed_this_month_minor"`
	Ageing          Ageing          `json:"ageing"`
	Defaulters      []Defaulter     `json:"defaulters"`
	RecentPayments  []RecentPayment `json:"recent_payments"`
	Currency        string          `json:"currency"`
}

// Accountant builds the fee desk dashboard.
func (s *Service) Accountant(ctx context.Context, p *auth.Principal, branchID *uuid.UUID) (AccountantDashboard, error) {
	branches, err := scope(p, branchID)
	if err != nil {
		return AccountantDashboard{}, err
	}
	out := AccountantDashboard{Defaulters: []Defaulter{}, RecentPayments: []RecentPayment{}}
	t := p.TenantID
	w, err := s.read(ctx, p,
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			var err error
			if out.Today, err = collected(ctx, q, t, branches, w.dayStart, w.dayEnd); err != nil {
				return err
			}
			month, err := collected(ctx, q, t, branches, w.monthStartTS, w.nextMonthTS)
			if err != nil {
				return err
			}
			last, err := collected(ctx, q, t, branches, w.lastMonthTS, w.monthStartTS)
			out.ThisMonthMinor, out.LastMonthMinor = month.TotalMinor, last.TotalMinor
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			b, err := q.ReportsBilled(ctx, sqlc.ReportsBilledParams{TenantID: t, FromDate: pgDate(w.monthStart), ToDate: pgDate(w.nextMonth), BranchIds: branches})
			out.BilledThisMonth = b.NetMinor
			if err != nil {
				return err
			}
			out.Ageing, err = ageing(ctx, q, t, branches, w.today)
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			rows, err := q.ReportsDefaulters(ctx, sqlc.ReportsDefaultersParams{TenantID: t, Today: pgDate(w.today), BranchIds: branches, Lim: 10})
			for _, r := range rows {
				out.Defaulters = append(out.Defaulters, Defaulter{
					StudentID: r.ID, FullName: r.FullName, AdmissionNo: r.AdmissionNo, BranchID: r.BranchID, OverdueMinor: r.OverdueMinor,
					OldestDueDate: Date{r.OldestDueDate.Time}, DaysOverdue: int(w.today.Sub(r.OldestDueDate.Time).Hours() / 24), Invoices: r.Invoices,
				})
			}
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, _ window) error {
			rows, err := q.ReportsRecentPayments(ctx, sqlc.ReportsRecentPaymentsParams{TenantID: t, BranchIds: branches, Lim: 10})
			for _, r := range rows {
				out.RecentPayments = append(out.RecentPayments, RecentPayment(r))
			}
			if err != nil {
				return err
			}
			tz, err := q.ReportsTenantTimezone(ctx, t)
			out.Currency = tz.Currency
			return err
		},
	)
	out.AsOf = Date{w.today}
	return out, err
}
