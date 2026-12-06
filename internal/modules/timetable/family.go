package timetable

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ChildSection names the class a child is in.
type ChildSection struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	ClassName string    `json:"class_name"`
}

// MyTimetable is a child's class timetable for the week around a date, with the lessons someone else covers.
type MyTimetable struct {
	StudentID     uuid.UUID     `json:"student_id"`
	FullName      string        `json:"full_name"`
	Section       *ChildSection `json:"section"` // null when the child isn't in a section yet
	Date          Date          `json:"date"`
	WeekStart     Date          `json:"week_start"`
	Slots         []Slot        `json:"slots"`
	Substitutions []SubLesson   `json:"substitutions"`
}

// MyTimetable returns a guardian's child's week (date default: the school's today).
func (s *Service) MyTimetable(ctx context.Context, p *auth.Principal, studentID uuid.UUID, date *time.Time) (MyTimetable, error) {
	out := MyTimetable{StudentID: studentID, Slots: []Slot{}, Substitutions: []SubLesson{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		d := s.today(ctx, q, p.TenantID)
		if date != nil {
			d = *date
		}
		start := weekStart(d)
		out.Date, out.WeekStart = Date{d}, Date{start}
		c, err := q.TtChildSection(ctx, sqlc.TtChildSectionParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
		if database.IsNoRows(err) {
			ok, err := q.TtGuardianOf(ctx, sqlc.TtGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &p.UserID})
			if err != nil {
				return err
			}
			if !ok {
				return apperr.NotFound("Student")
			}
			return nil
		}
		if err != nil {
			return err
		}
		out.FullName = c.FullName
		out.Section = &ChildSection{ID: c.SectionID, Name: c.SectionName, ClassName: c.ClassName}
		rows, err := q.TtEffectiveSlots(ctx, sqlc.TtEffectiveSlotsParams{TenantID: p.TenantID, Date: pgDate(d), SectionID: &c.SectionID})
		if err != nil {
			return err
		}
		out.Slots = slotsOf(rows)
		subs, err := q.TtSubstitutions(ctx, sqlc.TtSubstitutionsParams{TenantID: p.TenantID, FromDate: pgDate(start),
			ToDate: pgDate(start.AddDate(0, 0, 6)), BranchID: &c.BranchID})
		if err != nil {
			return err
		}
		lessons, err := s.subLessons(ctx, q, p.TenantID, subs)
		for _, l := range lessons {
			if l.Slot.SectionID == c.SectionID {
				out.Substitutions = append(out.Substitutions, l)
			}
		}
		return err
	})
	return out, err
}
