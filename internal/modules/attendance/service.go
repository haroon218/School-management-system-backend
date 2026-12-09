package attendance

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Calendar is School Setup's list of non-working days (weekly offs, holidays, vacations), adapted in
// internal/app. It returns date (UTC midnight) → reason.
type Calendar interface {
	ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) (map[time.Time]string, error)
}

// AbsenceAlert is a student marked absent in today's daily register.
type AbsenceAlert struct {
	StudentID   uuid.UUID
	Date        time.Time
	SectionName string
}

// Notifier tells guardians about absences (Communication), adapted in internal/app.
type Notifier interface {
	StudentsAbsent(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, absences []AbsenceAlert) error
}

// Service implements M08 (attendance).
type Service struct {
	db       *pgxpool.Pool
	clock    clock.Clock
	calendar Calendar
	notify   Notifier
}

const (
	permManage   = "attendance.student.manage"
	permOwn      = "attendance.section.update"
	permOverride = "attendance.override.manage"
)

var (
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only take attendance in your own branches.")
	errNotYours    = apperr.ForbiddenCode("not_your_section", "You can only take attendance for sections you teach.")
	errSection     = apperr.NotFound("Section")
	errStudent     = apperr.NotFound("Student")
	errEmpty       = apperr.Rule("section_empty", "This section has no students on this date.")
	errNoLesson    = apperr.Rule("not_a_lesson", "The section has no lesson in this period on this date.")
	blockErrors    = map[string]error{
		blockFuture:     fieldErr("date", "future", "Attendance can't be taken for a future date."),
		blockOutOfYear:  fieldErr("date", "out_of_year", "This date is outside the section's academic year."),
		blockYearClosed: apperr.Conflict("academic_year_closed", "This academic year is closed; its attendance can't change."),
		blockClosedDay:  apperr.Conflict("closed_day", "The school is closed on this date."),
		blockLocked:     apperr.Conflict("attendance_locked", "This register is locked."),
		blockWindow:     apperr.Conflict("edit_window_passed", "This date is past the attendance edit window."),
	}
)

func fieldErr(field, code, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: code, Message: msg}})
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: entity, EntityID: &id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

// today is the current date in the school's time zone (UTC midnight).
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	tz, err := q.AttTenantTimezone(ctx, tenantID)
	loc, lerr := time.LoadLocation(tz)
	if err != nil || lerr != nil {
		loc = time.UTC
	}
	l := s.clock.Now().In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}

func setting[T any](ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID, key string, def T) T {
	raw, err := q.AttSetting(ctx, sqlc.AttSettingParams{TenantID: tenantID, Key: key, BranchID: &branchID})
	if err != nil {
		return def
	}
	var v T
	if json.Unmarshal(raw, &v) != nil {
		return def
	}
	return v
}

func (s *Service) closedReason(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, date time.Time) (*string, error) {
	days, err := s.calendar.ClosedDays(ctx, tx, tenantID, branchID, date, date)
	if err != nil {
		return nil, err
	}
	if r, ok := days[date]; ok {
		return &r, nil
	}
	return nil, nil
}

// ── Section registers ───────────────────────────────────────────────────

// SectionRef names a section.
type SectionRef struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	ClassID          uuid.UUID `json:"class_id"`
	ClassName        string    `json:"class_name"`
	BranchID         uuid.UUID `json:"branch_id"`
	AcademicYearID   uuid.UUID `json:"academic_year_id"`
	AcademicYearName string    `json:"academic_year_name"`
}

// SessionInfo is who took a register and when.
type SessionInfo struct {
	ID          uuid.UUID  `json:"id"`
	TakenBy     *uuid.UUID `json:"taken_by"`
	TakenByName string     `json:"taken_by_name"`
	TakenAt     time.Time  `json:"taken_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	IsLocked    bool       `json:"is_locked"`
}

// DayStudent is one roster row with its mark (nil when the register isn't taken).
type DayStudent struct {
	StudentID   uuid.UUID  `json:"student_id"`
	AdmissionNo string     `json:"admission_no"`
	FullName    string     `json:"full_name"`
	RollNo      *string    `json:"roll_no"`
	PhotoFileID *uuid.UUID `json:"photo_file_id"`
	Status      *string    `json:"status"`
	Remarks     *string    `json:"remarks"`
}

// SectionDay is a section's register for one date.
type SectionDay struct {
	Section      SectionRef   `json:"section"`
	Date         Date         `json:"date"`
	ClosedReason *string      `json:"closed_reason"`
	Session      *SessionInfo `json:"session"`
	// EditBlock says why the date can't be changed freely (future, out_of_year, year_closed, closed_day,
	// locked, edit_window); Editable is whether this caller may save it anyway.
	EditBlock   *string      `json:"edit_block"`
	Editable    bool         `json:"editable"`
	CanOverride bool         `json:"can_override"`
	Counts      Counts       `json:"counts"`
	Percentage  *float64     `json:"percentage"`
	Students    []DayStudent `json:"students"`
	// Mode is the attendance.mode setting (daily | period). Lessons are the section's lessons that day from the
	// timetable in effect; Period is the lesson this register belongs to (nil = the daily register).
	Mode    string   `json:"mode"`
	Lessons []Lesson `json:"lessons"`
	Period  *Lesson  `json:"period"`
}

// Lesson is a timetabled lesson of the section on the date, with who takes it and whether its register is taken.
type Lesson struct {
	PeriodID    uuid.UUID  `json:"period_id"`
	PeriodName  string     `json:"period_name"`
	StartTime   string     `json:"start_time"`
	EndTime     string     `json:"end_time"`
	SubjectID   *uuid.UUID `json:"subject_id"`
	SubjectName string     `json:"subject_name"`
	TeacherID   *uuid.UUID `json:"teacher_id"`
	TeacherName string     `json:"teacher_name"`
	Substituted bool       `json:"substituted"`
	Marked      bool       `json:"marked"`
	teacherUser *uuid.UUID
}

func (s *Service) lessons(ctx context.Context, q *sqlc.Queries, tenantID, sectionID uuid.UUID, date time.Time) ([]Lesson, error) {
	rows, err := q.AttSectionLessons(ctx, sqlc.AttSectionLessonsParams{TenantID: tenantID, SectionID: sectionID, Date: pgDate(date)})
	if err != nil {
		return nil, err
	}
	out := make([]Lesson, len(rows))
	for i, r := range rows {
		out[i] = Lesson{PeriodID: r.PeriodID, PeriodName: r.PeriodName, StartTime: r.StartTime, EndTime: r.EndTime,
			SubjectID: r.SubjectID, SubjectName: r.SubjectName, TeacherName: r.TeacherName, Substituted: r.Substituted,
			Marked: r.SessionID != nil, teacherUser: r.TeacherUserID}
		if r.TeacherID != uuid.Nil {
			id := r.TeacherID
			out[i].TeacherID = &id
		}
	}
	return out, nil
}

type sectionCtx struct {
	row   sqlc.AttSectionRow
	ref   SectionRef
	today time.Time
}

func (s *Service) section(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sectionCtx, error) {
	r, err := q.AttSection(ctx, sqlc.AttSectionParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return sectionCtx{}, errSection
	} else if err != nil {
		return sectionCtx{}, err
	}
	return sectionCtx{row: r, today: s.today(ctx, q, p.TenantID), ref: SectionRef{
		ID: r.ID, Name: r.Name, ClassID: r.ClassID, ClassName: r.ClassName, BranchID: r.BranchID,
		AcademicYearID: r.AcademicYearID, AcademicYearName: r.YearName,
	}}, nil
}

// canMark reports whether p may mark this register: any section, or one they teach — for a lesson's register
// also when they take that lesson (its teacher, or the substitute that day).
func (s *Service) canMark(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sectionID uuid.UUID, lesson *Lesson) (bool, error) {
	if p.Can(permManage) {
		return true, nil
	}
	if !p.Can(permOwn) {
		return false, nil
	}
	if lesson != nil && lesson.teacherUser != nil && *lesson.teacherUser == p.UserID {
		return true, nil
	}
	return q.AttIsSectionTeacher(ctx, sqlc.AttIsSectionTeacherParams{TenantID: p.TenantID, UserID: &p.UserID, SectionID: sectionID})
}

// dayView loads a section's register for a date and works out whether p may edit it.
func (s *Service) dayView(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, sc sectionCtx, date time.Time,
	periodID *uuid.UUID) (SectionDay, string, error) {
	out := SectionDay{Section: sc.ref, Date: Date{date}, Students: []DayStudent{}, CanOverride: p.Can(permOverride),
		Mode: setting(ctx, q, p.TenantID, sc.row.BranchID, "attendance.mode", "daily")}
	var err error
	if out.Lessons, err = s.lessons(ctx, q, p.TenantID, sc.row.ID, date); err != nil {
		return out, "", err
	}
	if periodID != nil {
		for i := range out.Lessons {
			if out.Lessons[i].PeriodID == *periodID {
				out.Period = &out.Lessons[i]
			}
		}
		if out.Period == nil {
			return out, "", errNoLesson
		}
	}
	if out.ClosedReason, err = s.closedReason(ctx, tx, p.TenantID, sc.row.BranchID, date); err != nil {
		return out, "", err
	}
	marks := map[uuid.UUID]sqlc.AttSessionRecordsRow{}
	ses, err := q.AttGetSession(ctx, sqlc.AttGetSessionParams{TenantID: p.TenantID, SectionID: sc.row.ID, Date: pgDate(date), PeriodID: periodID})
	switch {
	case err == nil:
		out.Session = &SessionInfo{ID: ses.ID, TakenBy: ses.TakenBy, TakenByName: ses.TakenByName, TakenAt: ses.TakenAt,
			UpdatedAt: ses.UpdatedAt, IsLocked: ses.IsLocked}
		recs, err := q.AttSessionRecords(ctx, sqlc.AttSessionRecordsParams{TenantID: p.TenantID, SessionID: ses.ID})
		if err != nil {
			return out, "", err
		}
		for _, r := range recs {
			marks[r.StudentID] = r
		}
	case !database.IsNoRows(err):
		return out, "", err
	}
	roster, err := q.AttRoster(ctx, sqlc.AttRosterParams{TenantID: p.TenantID, SectionID: &sc.row.ID, FromDate: pgDate(date), ToDate: pgDate(date)})
	if err != nil {
		return out, "", err
	}
	for _, r := range roster {
		st := DayStudent{StudentID: r.ID, AdmissionNo: r.AdmissionNo, FullName: r.FullName, PhotoFileID: r.PhotoFileID}
		if r.RollNo != "" {
			st.RollNo = &r.RollNo
		}
		if m, ok := marks[r.ID]; ok {
			st.Status, st.Remarks = &m.Status, m.Remarks
			out.Counts.add(m.Status, 1)
		}
		out.Students = append(out.Students, st)
	}
	out.Percentage = out.Counts.Percentage()

	rules := editRules{
		date: date, today: sc.today, yearStart: sc.row.StartDate.Time, yearEnd: sc.row.EndDate.Time,
		yearClosed: sc.row.YearStatus == "closed", closedDay: out.ClosedReason != nil,
		locked:     out.Session != nil && out.Session.IsLocked,
		windowDays: setting(ctx, q, p.TenantID, sc.row.BranchID, "attendance.edit_window_days", 7),
	}
	block := rules.block()
	if block != "" {
		out.EditBlock = &block
	}
	mayMark, err := s.canMark(ctx, q, p, sc.row.ID, out.Period)
	if err != nil {
		return out, "", err
	}
	out.Editable = mayMark && (block == "" || (!hardBlock(block) && out.CanOverride))
	return out, block, nil
}

// SectionDay returns a section's register for a date (default today): the daily one, or a lesson's (periodID).
func (s *Service) SectionDay(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, date *time.Time, periodID *uuid.UUID) (SectionDay, error) {
	var out SectionDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sc, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		d := sc.today
		if date != nil {
			d = *date
		}
		out, _, err = s.dayView(ctx, tx, q, p, sc, d, periodID)
		return err
	})
	return out, err
}

// MarkInput is a register save: everyone on the roster gets DefaultStatus unless listed in Records.
type MarkInput struct {
	Date          time.Time
	PeriodID      *uuid.UUID // a lesson's register; nil = the daily register
	DefaultStatus string
	Records       []MarkRecord
}

// MarkRecord is one explicit mark.
type MarkRecord struct {
	ID              uuid.UUID
	Status          string
	Remarks         string
	EarlyLeave      bool // staff only (D106)
	OvertimeMinutes int
}

func toMarks(in []MarkRecord) []mark {
	out := make([]mark, len(in))
	for i, r := range in {
		out[i] = mark{id: r.ID, status: r.Status, remarks: r.Remarks, early: r.EarlyLeave, overtime: r.OvertimeMinutes}
	}
	return out
}

// rosterErrors reports listed ids that aren't on the roster, or are listed twice.
func rosterErrors(field string, unknown, dup []int) error {
	var fe []apperr.FieldError
	for _, i := range unknown {
		fe = append(fe, apperr.FieldError{Field: recField(i, field), Code: "not_on_roster", Message: "Not on this register for the date."})
	}
	for _, i := range dup {
		fe = append(fe, apperr.FieldError{Field: recField(i, field), Code: "duplicate", Message: "Listed more than once."})
	}
	if fe == nil {
		return nil
	}
	return apperr.Validation(fe)
}

func recField(i int, field string) string {
	return "records." + strconv.Itoa(i) + "." + field
}

// Mark saves a section's daily register. Soft blocks (closed day/year, locked, past the edit window)
// need attendance.override.manage; future dates and dates outside the year never pass.
func (s *Service) Mark(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, in MarkInput, m audit.Meta) (SectionDay, error) {
	var out SectionDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sc, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		view, block, err := s.dayView(ctx, tx, q, p, sc, in.Date, in.PeriodID)
		if err != nil {
			return err
		}
		ok, err := s.canMark(ctx, q, p, sc.row.ID, view.Period)
		if err != nil {
			return err
		} else if !ok {
			return errNotYours
		}
		if block != "" && (hardBlock(block) || !p.Can(permOverride)) {
			return blockErrors[block]
		}
		roster := make([]uuid.UUID, len(view.Students))
		before := map[uuid.UUID]string{}
		for i, st := range view.Students {
			roster[i] = st.StudentID
			if st.Status != nil {
				before[st.StudentID] = *st.Status
			}
		}
		if len(roster) == 0 {
			return errEmpty
		}
		marks, unknown, dup := fill(roster, toMarks(in.Records), in.DefaultStatus)
		if err := rosterErrors("student_id", unknown, dup); err != nil {
			return err
		}

		var sessionID uuid.UUID
		if view.Session == nil {
			sessionID = uuid.Must(uuid.NewV7())
			if err := q.AttInsertSession(ctx, sqlc.AttInsertSessionParams{
				ID: sessionID, TenantID: p.TenantID, BranchID: sc.row.BranchID, AcademicYearID: sc.row.AcademicYearID,
				SectionID: sc.row.ID, Date: pgDate(in.Date), PeriodID: in.PeriodID, SubjectID: lessonSubject(view.Period),
				TakenBy: &p.UserID, TakenAt: s.clock.Now(),
			}); err != nil {
				return err
			}
		} else {
			sessionID = view.Session.ID
			if err := q.AttTouchSession(ctx, sqlc.AttTouchSessionParams{TenantID: p.TenantID, ID: sessionID, UpdatedBy: &p.UserID}); err != nil {
				return err
			}
		}
		arg := sqlc.AttUpsertRecordsParams{TenantID: p.TenantID, SessionID: sessionID, Date: pgDate(in.Date)}
		changedBefore, changedAfter := map[string]string{}, map[string]string{}
		for _, mk := range marks {
			arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
			arg.StudentIds = append(arg.StudentIds, mk.id)
			arg.Statuses = append(arg.Statuses, mk.status)
			arg.Remarks = append(arg.Remarks, mk.remarks)
			if old, had := before[mk.id]; had && old != mk.status {
				changedBefore[mk.id.String()], changedAfter[mk.id.String()] = old, mk.status
			}
		}
		if err := q.AttUpsertRecords(ctx, arg); err != nil {
			return err
		}
		// Guardians hear about absences in today's daily register (once per day; D038).
		if s.notify != nil && in.PeriodID == nil && in.Date.Equal(sc.today) {
			var absent []AbsenceAlert
			for _, mk := range marks {
				if mk.status == "absent" && before[mk.id] != "absent" {
					absent = append(absent, AbsenceAlert{StudentID: mk.id, Date: in.Date, SectionName: sc.row.ClassName + " " + sc.row.Name})
				}
			}
			if err := s.notify.StudentsAbsent(ctx, tx, p.TenantID, absent); err != nil {
				return err
			}
		}
		if out, _, err = s.dayView(ctx, tx, q, p, sc, in.Date, in.PeriodID); err != nil {
			return err
		}
		after := map[string]any{"date": in.Date.Format(time.DateOnly), "section_id": sc.row.ID, "counts": out.Counts}
		if in.PeriodID != nil {
			after["period_id"] = *in.PeriodID
		}
		var prev any
		if view.Session != nil {
			after["changed"] = changedAfter
			prev = map[string]any{"counts": view.Counts, "changed": changedBefore}
		}
		if block != "" {
			after["override"] = block
		}
		return s.audit(ctx, tx, p, "attendance.mark", "attendance_session", sessionID, &sc.row.BranchID, prev, after, m)
	})
	return out, err
}

func lessonSubject(l *Lesson) *uuid.UUID {
	if l == nil {
		return nil
	}
	return l.SubjectID
}

// ── Monthly register ────────────────────────────────────────────────────

// RegisterDay is a column of the monthly register.
type RegisterDay struct {
	Date         Date    `json:"date"`
	ClosedReason *string `json:"closed_reason"`
	Marked       bool    `json:"marked"`
}

// RegisterStudent is a row of the monthly register; Statuses line up with Days ("" = not marked).
type RegisterStudent struct {
	StudentID   uuid.UUID `json:"student_id"`
	AdmissionNo string    `json:"admission_no"`
	FullName    string    `json:"full_name"`
	RollNo      *string   `json:"roll_no"`
	Statuses    []string  `json:"statuses"`
	Counts      Counts    `json:"counts"`
	Percentage  *float64  `json:"percentage"`
}

// Register is a section's monthly attendance register.
type Register struct {
	Section     SectionRef        `json:"section"`
	Month       string            `json:"month"`
	Days        []RegisterDay     `json:"days"`
	WorkingDays int               `json:"working_days"`
	MarkedDays  int               `json:"marked_days"`
	Totals      Counts            `json:"totals"`
	Percentage  *float64          `json:"percentage"`
	Students    []RegisterStudent `json:"students"`
}

// MonthlyRegister returns the section's register for a month (YYYY-MM), limited to its academic year.
func (s *Service) MonthlyRegister(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, month time.Time) (Register, error) {
	out := Register{Month: month.Format("2006-01"), Days: []RegisterDay{}, Students: []RegisterStudent{}}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sc, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		out.Section = sc.ref
		days := monthDays(month, sc.row.StartDate.Time, sc.row.EndDate.Time)
		if len(days) == 0 {
			return fieldErr("month", "out_of_year", "This month is outside the section's academic year.")
		}
		from, to := days[0], days[len(days)-1]
		closed, err := s.calendar.ClosedDays(ctx, tx, p.TenantID, sc.row.BranchID, from, to)
		if err != nil {
			return err
		}
		dates, err := q.AttSectionSessionDates(ctx, sqlc.AttSectionSessionDatesParams{TenantID: p.TenantID, SectionID: sc.row.ID, FromDate: pgDate(from), ToDate: pgDate(to)})
		if err != nil {
			return err
		}
		marked := map[time.Time]bool{}
		for _, d := range dates {
			marked[d.Time] = true
		}
		col := map[time.Time]int{}
		for i, d := range days {
			col[d] = i
			rd := RegisterDay{Date: Date{d}, Marked: marked[d]}
			if r, ok := closed[d]; ok {
				rd.ClosedReason = &r
			} else if !d.After(sc.today) {
				out.WorkingDays++
			}
			if rd.Marked {
				out.MarkedDays++
			}
			out.Days = append(out.Days, rd)
		}
		roster, err := q.AttRoster(ctx, sqlc.AttRosterParams{TenantID: p.TenantID, SectionID: &sc.row.ID, FromDate: pgDate(from), ToDate: pgDate(to)})
		if err != nil {
			return err
		}
		row := map[uuid.UUID]int{}
		for i, r := range roster {
			st := RegisterStudent{StudentID: r.ID, AdmissionNo: r.AdmissionNo, FullName: r.FullName, Statuses: make([]string, len(days))}
			if r.RollNo != "" {
				st.RollNo = &r.RollNo
			}
			row[r.ID] = i
			out.Students = append(out.Students, st)
		}
		recs, err := q.AttSectionRecords(ctx, sqlc.AttSectionRecordsParams{TenantID: p.TenantID, SectionID: sc.row.ID, FromDate: pgDate(from), ToDate: pgDate(to)})
		if err != nil {
			return err
		}
		for _, r := range recs {
			i, ok := row[r.StudentID]
			if !ok {
				continue
			}
			st := &out.Students[i]
			st.Statuses[col[r.Date.Time]] = r.Status
			st.Counts.add(r.Status, 1)
		}
		for i := range out.Students {
			out.Students[i].Percentage = out.Students[i].Counts.Percentage()
			out.Totals.merge(out.Students[i].Counts)
		}
		out.Percentage = out.Totals.Percentage()
		return nil
	})
	return out, err
}

// ── Student summary ─────────────────────────────────────────────────────

// YearRef names an academic year.
type YearRef struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
}

// MonthSummary is one month of a student's attendance.
type MonthSummary struct {
	Month      string   `json:"month"`
	Counts     Counts   `json:"counts"`
	Percentage *float64 `json:"percentage"`
}

// Absence is a day the student wasn't simply present.
type Absence struct {
	Date    Date    `json:"date"`
	Status  string  `json:"status"`
	Remarks *string `json:"remarks"`
}

// StudentSummary is a student's attendance for one academic year.
type StudentSummary struct {
	StudentID    uuid.UUID      `json:"student_id"`
	FullName     string         `json:"full_name"`
	AdmissionNo  string         `json:"admission_no"`
	AcademicYear *YearRef       `json:"academic_year"`
	Years        []YearRef      `json:"years"`
	Counts       Counts         `json:"counts"`
	Percentage   *float64       `json:"percentage"`
	Months       []MonthSummary `json:"months"`
	Recent       []Absence      `json:"recent"`
}

// StudentSummary returns a student's attendance for a year (default: the latest they're enrolled in).
func (s *Service) StudentSummary(ctx context.Context, p *auth.Principal, studentID uuid.UUID, yearID *uuid.UUID) (StudentSummary, error) {
	out := StudentSummary{Years: []YearRef{}, Months: []MonthSummary{}, Recent: []Absence{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, err := q.AttStudent(ctx, sqlc.AttStudentParams{TenantID: p.TenantID, ID: studentID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(st.BranchID)) {
			return errStudent
		} else if err != nil {
			return err
		}
		out.StudentID, out.FullName, out.AdmissionNo = st.ID, st.FullName, st.AdmissionNo
		years, err := q.AttStudentYears(ctx, sqlc.AttStudentYearsParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return err
		}
		for _, y := range years {
			ref := YearRef{ID: y.ID, Name: y.Name, Status: y.Status}
			out.Years = append(out.Years, ref)
			if out.AcademicYear == nil && (yearID == nil || *yearID == y.ID) {
				out.AcademicYear = &ref
			}
		}
		if out.AcademicYear == nil {
			if yearID != nil {
				return fieldErr("academic_year_id", "not_enrolled", "The student isn't enrolled in this academic year.")
			}
			return nil
		}
		yid := out.AcademicYear.ID
		rows, err := q.AttStudentMonthly(ctx, sqlc.AttStudentMonthlyParams{TenantID: p.TenantID, StudentID: studentID, AcademicYearID: yid})
		if err != nil {
			return err
		}
		for _, r := range rows {
			key := r.Month.Time.Format("2006-01")
			if n := len(out.Months); n == 0 || out.Months[n-1].Month != key {
				out.Months = append(out.Months, MonthSummary{Month: key})
			}
			out.Months[len(out.Months)-1].Counts.add(r.Status, r.Days)
			out.Counts.add(r.Status, r.Days)
		}
		for i := range out.Months {
			out.Months[i].Percentage = out.Months[i].Counts.Percentage()
		}
		out.Percentage = out.Counts.Percentage()
		abs, err := q.AttStudentAbsences(ctx, sqlc.AttStudentAbsencesParams{TenantID: p.TenantID, StudentID: studentID, AcademicYearID: yid})
		for _, a := range abs {
			out.Recent = append(out.Recent, Absence{Date: Date{a.Date.Time}, Status: a.Status, Remarks: a.Remarks})
		}
		return err
	})
	return out, err
}

// ── Daily overview ──────────────────────────────────────────────────────

// DailySection is one section's register state on a date.
type DailySection struct {
	SectionID   uuid.UUID  `json:"section_id"`
	SectionName string     `json:"section_name"`
	ClassID     uuid.UUID  `json:"class_id"`
	ClassName   string     `json:"class_name"`
	Students    int32      `json:"students"`
	Marked      bool       `json:"marked"`
	TakenAt     *time.Time `json:"taken_at"`
	Counts      Counts     `json:"counts"`
	Percentage  *float64   `json:"percentage"`
}

// Daily is a branch's attendance on a date: which registers are taken and the totals.
type Daily struct {
	BranchID       uuid.UUID      `json:"branch_id"`
	Date           Date           `json:"date"`
	ClosedReason   *string        `json:"closed_reason"`
	SectionsTotal  int            `json:"sections_total"`
	SectionsMarked int            `json:"sections_marked"`
	Totals         Counts         `json:"totals"`
	Percentage     *float64       `json:"percentage"`
	Sections       []DailySection `json:"sections"`
}

// Daily returns every section of a branch on a date (default today) with its counts.
func (s *Service) Daily(ctx context.Context, p *auth.Principal, branchID uuid.UUID, date *time.Time) (Daily, error) {
	out := Daily{BranchID: branchID, Sections: []DailySection{}}
	if !p.CanAccessBranch(branchID) {
		return out, errBranchScope
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		d := s.today(ctx, q, p.TenantID)
		if date != nil {
			d = *date
		}
		out.Date = Date{d}
		var err error
		if out.ClosedReason, err = s.closedReason(ctx, tx, p.TenantID, branchID, d); err != nil {
			return err
		}
		secs, err := q.AttDailySections(ctx, sqlc.AttDailySectionsParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(d)})
		if err != nil {
			return err
		}
		counts, err := q.AttDailyCounts(ctx, sqlc.AttDailyCountsParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(d)})
		if err != nil {
			return err
		}
		by := map[uuid.UUID]*Counts{}
		for _, c := range counts {
			if by[c.SectionID] == nil {
				by[c.SectionID] = &Counts{}
			}
			by[c.SectionID].add(c.Status, c.N)
		}
		for _, r := range secs {
			ds := DailySection{SectionID: r.ID, SectionName: r.Name, ClassID: r.ClassID, ClassName: r.ClassName,
				Students: r.Students, Marked: r.SessionID != nil, TakenAt: r.TakenAt}
			if c := by[r.ID]; c != nil {
				ds.Counts = *c
			}
			ds.Percentage = ds.Counts.Percentage()
			if ds.Marked {
				out.SectionsMarked++
			}
			out.Totals.merge(ds.Counts)
			out.Sections = append(out.Sections, ds)
		}
		out.SectionsTotal = len(out.Sections)
		out.Percentage = out.Totals.Percentage()
		return nil
	})
	return out, err
}

// ── Staff ───────────────────────────────────────────────────────────────

// StaffRow is one employee's mark on a date.
type StaffRow struct {
	EmployeeID      uuid.UUID `json:"employee_id"`
	EmployeeCode    string    `json:"employee_code"`
	FullName        string    `json:"full_name"`
	DesignationName string    `json:"designation_name"`
	Status          *string   `json:"status"`
	Remarks         *string   `json:"remarks"`
	EarlyLeave      bool      `json:"early_leave"`
	OvertimeMinutes int       `json:"overtime_minutes"`
}

// StaffDay is a branch's staff attendance for one date.
type StaffDay struct {
	BranchID     uuid.UUID  `json:"branch_id"`
	Date         Date       `json:"date"`
	ClosedReason *string    `json:"closed_reason"`
	EditBlock    *string    `json:"edit_block"`
	Editable     bool       `json:"editable"`
	CanOverride  bool       `json:"can_override"`
	Marked       bool       `json:"marked"`
	Counts       Counts     `json:"counts"`
	Employees    []StaffRow `json:"employees"`
}

func (s *Service) staffView(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, date *time.Time) (StaffDay, string, error) {
	out := StaffDay{BranchID: branchID, Employees: []StaffRow{}, CanOverride: p.Can(permOverride)}
	today := s.today(ctx, q, p.TenantID)
	d := today
	if date != nil {
		d = *date
	}
	out.Date = Date{d}
	var err error
	if out.ClosedReason, err = s.closedReason(ctx, tx, p.TenantID, branchID, d); err != nil {
		return out, "", err
	}
	rows, err := q.AttStaffDay(ctx, sqlc.AttStaffDayParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(d)})
	if err != nil {
		return out, "", err
	}
	for _, r := range rows {
		out.Employees = append(out.Employees, StaffRow{EmployeeID: r.ID, EmployeeCode: r.EmployeeCode, FullName: r.FullName,
			DesignationName: r.DesignationName, Status: r.Status, Remarks: r.Remarks, EarlyLeave: r.EarlyLeave,
			OvertimeMinutes: int(r.OvertimeMinutes)})
		if r.Status != nil {
			out.Marked = true
			out.Counts.add(*r.Status, 1)
		}
	}
	block := editRules{date: d, today: today, closedDay: out.ClosedReason != nil,
		windowDays: setting(ctx, q, p.TenantID, branchID, "attendance.edit_window_days", 7)}.block()
	if block != "" {
		out.EditBlock = &block
	}
	out.Editable = p.Can("attendance.staff.manage") && (block == "" || (!hardBlock(block) && out.CanOverride))
	return out, block, nil
}

// StaffDay returns a branch's staff attendance for a date (default today).
func (s *Service) StaffDay(ctx context.Context, p *auth.Principal, branchID uuid.UUID, date *time.Time) (StaffDay, error) {
	if !p.CanAccessBranch(branchID) {
		return StaffDay{}, errBranchScope
	}
	var out StaffDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, _, err = s.staffView(ctx, tx, q, p, branchID, date)
		return err
	})
	return out, err
}

// MarkStaff saves a branch's staff attendance for a date.
func (s *Service) MarkStaff(ctx context.Context, p *auth.Principal, branchID uuid.UUID, in MarkInput, m audit.Meta) (StaffDay, error) {
	if !p.CanAccessBranch(branchID) {
		return StaffDay{}, errBranchScope
	}
	var out StaffDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		view, block, err := s.staffView(ctx, tx, q, p, branchID, &in.Date)
		if err != nil {
			return err
		}
		if block != "" && (hardBlock(block) || !p.Can(permOverride)) {
			return blockErrors[block]
		}
		roster := make([]uuid.UUID, len(view.Employees))
		for i, e := range view.Employees {
			roster[i] = e.EmployeeID
		}
		if len(roster) == 0 {
			return apperr.Rule("no_staff", "This branch has no staff on this date.")
		}
		marks, unknown, dup := fill(roster, toMarks(in.Records), in.DefaultStatus)
		if err := rosterErrors("employee_id", unknown, dup); err != nil {
			return err
		}
		arg := sqlc.AttUpsertStaffParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(in.Date), MarkedBy: p.UserID}
		for _, mk := range marks {
			arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
			arg.EmployeeIds = append(arg.EmployeeIds, mk.id)
			arg.Statuses = append(arg.Statuses, mk.status)
			arg.Remarks = append(arg.Remarks, mk.remarks)
			arg.EarlyLeaves = append(arg.EarlyLeaves, mk.early)
			arg.OvertimeMinutes = append(arg.OvertimeMinutes, int32(mk.overtime)) //nolint:gosec // validated ≤ 960
		}
		if err := q.AttUpsertStaff(ctx, arg); err != nil {
			return err
		}
		if out, _, err = s.staffView(ctx, tx, q, p, branchID, &in.Date); err != nil {
			return err
		}
		after := map[string]any{"date": in.Date.Format(time.DateOnly), "counts": out.Counts}
		if block != "" {
			after["override"] = block
		}
		var before any
		if view.Marked {
			before = map[string]any{"counts": view.Counts}
		}
		return s.audit(ctx, tx, p, "attendance.staff.mark", "branch", branchID, &branchID, before, after, m)
	})
	return out, err
}

// MarkStaffLeave marks approved leave days as `leave` on staff attendance inside the caller's transaction (HR, D047).
func (s *Service) MarkStaffLeave(ctx context.Context, tx pgx.Tx, tenantID, branchID, employeeID uuid.UUID, dates []time.Time, remarks string, by uuid.UUID) error {
	arg := sqlc.AttMarkStaffLeaveParams{TenantID: tenantID, BranchID: branchID, EmployeeID: employeeID, Remarks: remarks, MarkedBy: by}
	for _, d := range dates {
		arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
		arg.Dates = append(arg.Dates, pgDate(d))
	}
	return sqlc.New(tx).AttMarkStaffLeave(ctx, arg)
}

// ClearStaffLeave removes the `leave` marks of a cancelled leave (other marks stay).
func (s *Service) ClearStaffLeave(ctx context.Context, tx pgx.Tx, tenantID, employeeID uuid.UUID, dates []time.Time) error {
	arg := sqlc.AttClearStaffLeaveParams{TenantID: tenantID, EmployeeID: employeeID}
	for _, d := range dates {
		arg.Dates = append(arg.Dates, pgDate(d))
	}
	return sqlc.New(tx).AttClearStaffLeave(ctx, arg)
}
