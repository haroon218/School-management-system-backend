package reports

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Teacher dashboard (5.3) ──────────────────────────────────────────────

// Lesson is one of the teacher's periods today.
type Lesson struct {
	SlotID        uuid.UUID `json:"slot_id"`
	PeriodID      uuid.UUID `json:"period_id"`
	PeriodName    string    `json:"period_name"`
	StartTime     string    `json:"start_time"`
	EndTime       string    `json:"end_time"`
	SectionID     uuid.UUID `json:"section_id"`
	ClassName     string    `json:"class_name"`
	SectionName   string    `json:"section_name"`
	SubjectName   string    `json:"subject_name"`
	SubjectColor  *string   `json:"subject_color"`
	RoomName      string    `json:"room_name"`
	Covering      bool      `json:"covering"`   // the teacher covers it for someone else
	CoveredBy     *string   `json:"covered_by"` // someone else covers the teacher's lesson
	RegisterTaken bool      `json:"register_taken"`
}

// Register is a section the teacher is class teacher of and today's daily register.
type Register struct {
	SectionID   uuid.UUID `json:"section_id"`
	ClassName   string    `json:"class_name"`
	SectionName string    `json:"section_name"`
	Students    int32     `json:"students"`
	Taken       bool      `json:"taken"`
	Absent      int32     `json:"absent"`
}

// MarkSheet is a section's marks still to fill (or fix and resubmit) for an exam paper.
type MarkSheet struct {
	ExamID         uuid.UUID `json:"exam_id"`
	ExamName       string    `json:"exam_name"`
	PaperID        uuid.UUID `json:"paper_id"`
	PaperDate      *Date     `json:"paper_date"`
	SectionID      uuid.UUID `json:"section_id"`
	ClassName      string    `json:"class_name"`
	SectionName    string    `json:"section_name"`
	SubjectName    string    `json:"subject_name"`
	Students       int32     `json:"students"`
	Entered        int32     `json:"entered"`
	ReturnedReason *string   `json:"returned_reason"`
}

// HomeworkToCheck is a piece of the teacher's homework with hand-ins to mark.
type HomeworkToCheck struct {
	ID          uuid.UUID `json:"id"`
	Title       string    `json:"title"`
	DueAt       time.Time `json:"due_at"`
	SectionName string    `json:"section_name"`
	ClassName   string    `json:"class_name"`
	SubjectName string    `json:"subject_name"`
	Waiting     int32     `json:"waiting"`
}

// TeacherEmployee is the staff record behind the signed-in user.
type TeacherEmployee struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
	BranchID uuid.UUID `json:"branch_id"`
}

// TeacherDashboard is the caller's teaching day. Employee is nil when the account has no staff record;
// every list is then empty.
type TeacherDashboard struct {
	AsOf        Date              `json:"as_of"`
	Employee    *TeacherEmployee  `json:"employee"`
	SchoolOpen  bool              `json:"school_open"`
	Lessons     []Lesson          `json:"lessons"`
	Registers   []Register        `json:"registers"`
	MarkSheets  []MarkSheet       `json:"mark_sheets"`
	Homework    []HomeworkToCheck `json:"homework"`
	ToCheck     int32             `json:"homework_to_check"` // hand-ins waiting across the listed homework
	PendingWork int32             `json:"pending"`           // registers not taken + mark sheets + homework pieces
}

const teacherListLimit = 20

// Teacher builds the signed-in teacher's dashboard. It never takes a branch: it is the caller's own day.
func (s *Service) Teacher(ctx context.Context, p *auth.Principal, _ *uuid.UUID) (TeacherDashboard, error) {
	out := TeacherDashboard{Lessons: []Lesson{}, Registers: []Register{}, MarkSheets: []MarkSheet{}, Homework: []HomeworkToCheck{}}
	t, user := p.TenantID, p.UserID
	var emp *TeacherEmployee
	w, err := s.read(ctx, p, func(ctx context.Context, q *sqlc.Queries, w window) error {
		e, err := q.ReportsTeacherEmployee(ctx, sqlc.ReportsTeacherEmployeeParams{TenantID: t, UserID: &user})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		emp = &TeacherEmployee{e.ID, e.FullName, e.BranchID}
		out.SchoolOpen, err = q.ReportsSchoolOpen(ctx, sqlc.ReportsSchoolOpenParams{
			TenantID: t, BranchID: e.BranchID, Weekday: int16(w.today.Weekday()), Date: pgDate(w.today)})
		return err
	})
	out.AsOf, out.Employee = Date{w.today}, emp
	if err != nil || emp == nil {
		return out, err
	}
	empID := emp.ID
	_, err = s.read(ctx, p,
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			if !out.SchoolOpen {
				return nil
			}
			rows, err := q.ReportsTeacherLessons(ctx, sqlc.ReportsTeacherLessonsParams{
				EmployeeID: empID, Date: pgDate(w.today), TenantID: t, Weekday: int16(w.today.Weekday())})
			for _, r := range rows {
				l := Lesson{
					SlotID: r.ID, PeriodID: r.PeriodID, PeriodName: r.PeriodName, StartTime: r.StartTime, EndTime: r.EndTime,
					SectionID: r.SectionID, ClassName: r.ClassName, SectionName: r.SectionName, SubjectName: r.SubjectName,
					SubjectColor: r.SubjectColor, RoomName: r.RoomName, Covering: r.Covering, RegisterTaken: r.RegisterTaken,
				}
				if r.CoveredBy != "" {
					l.CoveredBy = &r.CoveredBy
				}
				out.Lessons = append(out.Lessons, l)
			}
			if err != nil {
				return err
			}
			regs, err := q.ReportsTeacherRegisters(ctx, sqlc.ReportsTeacherRegistersParams{Date: pgDate(w.today), TenantID: t, EmployeeID: empID})
			for _, r := range regs {
				out.Registers = append(out.Registers, Register{r.SectionID, r.ClassName, r.SectionName, r.Students, r.Taken, r.Absent})
			}
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, w window) error {
			rows, err := q.ReportsTeacherMarks(ctx, sqlc.ReportsTeacherMarksParams{
				EmployeeID: empID, TenantID: t, Date: pgDate(w.today), Lim: teacherListLimit})
			for _, r := range rows {
				m := MarkSheet{
					ExamID: r.ExamID, ExamName: r.ExamName, PaperID: r.PaperID, SectionID: r.SectionID, ClassName: r.ClassName,
					SectionName: r.SectionName, SubjectName: r.SubjectName, Students: r.Students, Entered: r.Entered,
					ReturnedReason: r.ReturnedReason,
				}
				if r.PaperDate.Valid {
					m.PaperDate = &Date{r.PaperDate.Time}
				}
				out.MarkSheets = append(out.MarkSheets, m)
			}
			return err
		},
		func(ctx context.Context, q *sqlc.Queries, _ window) error {
			rows, err := q.ReportsTeacherHomework(ctx, sqlc.ReportsTeacherHomeworkParams{TenantID: t, UserID: &user, Lim: teacherListLimit})
			for _, r := range rows {
				out.Homework = append(out.Homework, HomeworkToCheck(r))
				out.ToCheck += r.Waiting
			}
			return err
		},
	)
	out.PendingWork = pending(out)
	return out, err
}

// pending counts what still needs the teacher: untaken registers (on a school day), open mark sheets and
// homework with hand-ins to mark.
func pending(d TeacherDashboard) int32 {
	n := int32(len(d.MarkSheets) + len(d.Homework))
	if d.SchoolOpen {
		for _, r := range d.Registers {
			if !r.Taken {
				n++
			}
		}
	}
	return n
}
