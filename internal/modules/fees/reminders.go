package fees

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
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Reminder kinds.
const (
	ReminderDue     = "due"     // invoices falling due within the next few days
	ReminderOverdue = "overdue" // invoices past their due date
)

// Reminder tells one student's guardians about their open fee balance. Amounts are pre-formatted.
type Reminder struct {
	StudentID   uuid.UUID
	Amount      string // e.g. "PKR 12,500"
	DueDate     time.Time
	DaysOverdue int
	Invoices    string // invoice numbers, comma separated
}

// Notifier sends reminders through Communication (wired in internal/app). Ref de-duplicates per student, so
// sending twice on the same day reaches nobody twice.
type Notifier interface {
	FeeReminders(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, kind, ref string, reminders []Reminder) error
}

type reminderRequest struct {
	Kind           string   `json:"kind" validate:"required,oneof=due overdue"`
	BranchID       *string  `json:"branch_id" validate:"omitempty,uuid"`
	AcademicYearID *string  `json:"academic_year_id" validate:"omitempty,uuid"`
	ClassID        *string  `json:"class_id" validate:"omitempty,uuid"`
	SectionID      *string  `json:"section_id" validate:"omitempty,uuid"`
	StudentIDs     []string `json:"student_ids" validate:"omitempty,max=1000,dive,uuid"`
	// due: invoices due from today to today + within_days (default 3). overdue: due at least min_days ago (default 1).
	WithinDays *int `json:"within_days" validate:"omitempty,min=0,max=60"`
	MinDays    *int `json:"min_days" validate:"omitempty,min=1,max=3650"`
	DryRun     bool `json:"dry_run"`
}

// ReminderResult says whom a run reached (or would reach, on a dry run).
type ReminderResult struct {
	Kind     string `json:"kind"`
	Students int    `json:"students"`
	Invoices int    `json:"invoices"`
	// BalanceMinor is the open balance across the reminded invoices.
	BalanceMinor int64 `json:"balance_minor"`
	DryRun       bool  `json:"dry_run"`
}

var errNoNotifier = apperr.Rule("reminders_unavailable", "Reminders aren't available.")

// SendReminders notifies guardians (in-app, email, SMS per the school's templates) of students with open
// balances due soon or overdue. A student gets at most one reminder of each kind a day.
func (s *Service) SendReminders(ctx context.Context, p *auth.Principal, in reminderRequest, m audit.Meta) (ReminderResult, error) {
	if s.notify == nil {
		return ReminderResult{}, errNoNotifier
	}
	today := s.today(ctx, p.TenantID)
	arg := sqlc.FeesReminderTargetsParams{TenantID: p.TenantID,
		BranchID: mustUUID(in.BranchID), AcademicYearID: mustUUID(in.AcademicYearID),
		ClassID: mustUUID(in.ClassID), SectionID: mustUUID(in.SectionID)}
	if arg.BranchID != nil && !p.CanAccessBranch(*arg.BranchID) {
		return ReminderResult{}, errBranchScope
	}
	if len(p.BranchIDs) > 0 {
		arg.BranchIds = p.BranchIDs
	}
	for _, id := range in.StudentIDs {
		arg.StudentIds = append(arg.StudentIds, uuid.MustParse(id))
	}
	if in.Kind == ReminderDue {
		within := 3
		if in.WithinDays != nil {
			within = *in.WithinDays
		}
		arg.DueFrom, arg.DueTo = pgDate(today), pgDate(today.AddDate(0, 0, within))
	} else {
		minDays := 1
		if in.MinDays != nil {
			minDays = *in.MinDays
		}
		arg.DueFrom, arg.DueTo = pgDate(time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)), pgDate(today.AddDate(0, 0, -minDays))
	}
	out := ReminderResult{Kind: in.Kind, DryRun: in.DryRun}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.FeesReminderTargets(ctx, arg)
		if err != nil {
			return err
		}
		currency, _ := q.FeesTenantCurrency(ctx, p.TenantID)
		reminders := make([]Reminder, len(rows))
		for i, r := range rows {
			out.Invoices += int(r.Invoices)
			out.BalanceMinor += r.BalanceMinor
			reminders[i] = Reminder{StudentID: r.StudentID, Amount: formatMinor(r.BalanceMinor, currency),
				DueDate: r.OldestDueDate.Time, DaysOverdue: max(0, int(today.Sub(r.OldestDueDate.Time).Hours()/24)),
				Invoices: r.Numbers}
		}
		out.Students = len(rows)
		if in.DryRun || len(rows) == 0 {
			return nil
		}
		ref := in.Kind + ":" + today.Format(time.DateOnly)
		if err := s.notify.FeeReminders(ctx, tx, p.TenantID, in.Kind, ref, reminders); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "fees.reminders.sent", "tenant", p.TenantID, arg.BranchID, nil, out, m)
	})
	return out, err
}

// mustUUID parses an already-validated optional id.
func mustUUID(s *string) *uuid.UUID {
	if s == nil {
		return nil
	}
	id := uuid.MustParse(*s)
	return &id
}

// formatMinor renders minor units for a message: "PKR 12,500" or "PKR 12,500.50".
func formatMinor(minor int64, currency string) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	whole := strconv.FormatInt(minor/100, 10)
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := b.String()
	if f := minor % 100; f != 0 {
		out += "." + strconv.FormatInt(100+f, 10)[1:]
	}
	if neg {
		out = "-" + out
	}
	if currency != "" {
		out = currency + " " + out
	}
	return out
}
