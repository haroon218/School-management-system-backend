package attendance

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// MyAttendance is a child's attendance for one month, with the year so far, as their family sees it.
type MyAttendance struct {
	StudentID  uuid.UUID `json:"student_id"`
	FullName   string    `json:"full_name"`
	Month      string    `json:"month"` // YYYY-MM
	Today      *string   `json:"today"` // today's mark, null when not taken (or another month)
	Days       []Absence `json:"days"`  // every marked day of the month
	Counts     Counts    `json:"counts"`
	Percentage *float64  `json:"percentage"`
	Year       YearTotal `json:"year"`
}

// YearTotal is the academic year's attendance so far.
type YearTotal struct {
	AcademicYear *YearRef `json:"academic_year"`
	Counts       Counts   `json:"counts"`
	Percentage   *float64 `json:"percentage"`
}

var errMonth = apperr.BadRequest("invalid_month", "month must look like 2026-03.")

// ParseMonth reads "YYYY-MM"; empty means the month of today.
func ParseMonth(s string, today time.Time) (time.Time, error) {
	if s == "" {
		return time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC), nil
	}
	m, err := time.Parse("2006-01", s)
	if err != nil {
		return time.Time{}, errMonth
	}
	return m, nil
}

// MyAttendance returns a guardian's child's marks for a month ("" = this month) and the current year's total.
func (s *Service) MyAttendance(ctx context.Context, p *auth.Principal, studentID uuid.UUID, month string) (MyAttendance, error) {
	out := MyAttendance{StudentID: studentID, Days: []Absence{}}
	var today time.Time
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		ok, err := q.AttGuardianOf(ctx, sqlc.AttGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if err != nil {
			return err
		}
		if !ok {
			return errStudent
		}
		today = s.today(ctx, q, p.TenantID)
		from, err := ParseMonth(month, today)
		if err != nil {
			return err
		}
		to := from.AddDate(0, 1, -1)
		out.Month = from.Format("2006-01")
		rows, err := q.AttStudentDays(ctx, sqlc.AttStudentDaysParams{
			TenantID: p.TenantID, StudentID: studentID, FromDate: pgDate(from), ToDate: pgDate(to),
		})
		for _, r := range rows {
			out.Days = append(out.Days, Absence{Date: Date{r.Date.Time}, Status: r.Status, Remarks: r.Remarks})
			out.Counts.add(r.Status, 1)
			if r.Date.Time.Equal(today) {
				st := r.Status
				out.Today = &st
			}
		}
		out.Percentage = out.Counts.Percentage()
		return err
	})
	if err != nil {
		return out, err
	}
	sum, err := s.StudentSummary(ctx, &auth.Principal{TenantID: p.TenantID, UserID: p.UserID}, studentID, nil)
	if err != nil {
		return out, err
	}
	out.FullName = sum.FullName
	out.Year = YearTotal{AcademicYear: sum.AcademicYear, Counts: sum.Counts, Percentage: sum.Percentage}
	return out, nil
}
