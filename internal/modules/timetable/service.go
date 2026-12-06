package timetable

import (
	"context"
	"slices"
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

// Calendar is School Setup's list of non-working days, adapted in internal/app. Date (UTC midnight) → reason.
type Calendar interface {
	ClosedDays(ctx context.Context, tx pgx.Tx, tenantID, branchID uuid.UUID, from, to time.Time) (map[time.Time]string, error)
}

// Service implements M09 (timetable).
type Service struct {
	db       *pgxpool.Pool
	clock    clock.Clock
	calendar Calendar
}

var (
	errBranchScope = apperr.ForbiddenCode("branch_scope", "You can only manage timetables in your own branches.")
	errSchedule    = apperr.NotFound("Bell schedule")
	errSection     = apperr.NotFound("Section")
	errEmployee    = apperr.NotFound("Employee")
	errRoom        = apperr.NotFound("Room")
	errSlot        = apperr.NotFound("Lesson")
	errSub         = apperr.NotFound("Substitution")
	errYearClosed  = apperr.Conflict("academic_year_closed", "This academic year is closed; its timetable can't change.")
	errNoDraft     = apperr.Conflict("no_draft", "There is no draft to publish. Edit the timetable first.")
)

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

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

// ── Bell schedules ──────────────────────────────────────────────────────

// Period is one row of a bell schedule.
type Period struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	StartTime string    `json:"start_time"`
	EndTime   string    `json:"end_time"`
	IsBreak   bool      `json:"is_break"`
	Sort      int32     `json:"sort"`
}

// Schedule is a bell schedule with its periods.
type Schedule struct {
	ID             uuid.UUID `json:"id"`
	BranchID       uuid.UUID `json:"branch_id"`
	AcademicYearID uuid.UUID `json:"academic_year_id"`
	Name           string    `json:"name"`
	Weekdays       []int16   `json:"weekdays"`
	Periods        []Period  `json:"periods"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (s *Service) schedules(ctx context.Context, q *sqlc.Queries, tenantID, branchID, yearID uuid.UUID) ([]Schedule, error) {
	rows, err := q.TtSchedules(ctx, sqlc.TtSchedulesParams{TenantID: tenantID, BranchID: branchID, AcademicYearID: yearID})
	if err != nil {
		return nil, err
	}
	out := make([]Schedule, len(rows))
	ids := make([]uuid.UUID, len(rows))
	idx := map[uuid.UUID]int{}
	for i, r := range rows {
		out[i] = Schedule{ID: r.ID, BranchID: r.BranchID, AcademicYearID: r.AcademicYearID, Name: r.Name,
			Weekdays: r.Weekdays, Periods: []Period{}, UpdatedAt: r.UpdatedAt}
		ids[i] = r.ID
		idx[r.ID] = i
	}
	periods, err := q.TtPeriods(ctx, sqlc.TtPeriodsParams{TenantID: tenantID, ScheduleIds: ids})
	if err != nil {
		return nil, err
	}
	for _, p := range periods {
		i := idx[p.BellScheduleID]
		out[i].Periods = append(out[i].Periods, Period{ID: p.ID, Name: p.Name, StartTime: p.StartTime,
			EndTime: p.EndTime, IsBreak: p.IsBreak, Sort: p.Sort})
	}
	return out, nil
}

// ListSchedules returns a branch's bell schedules for an academic year.
func (s *Service) ListSchedules(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID) ([]Schedule, error) {
	if !p.CanAccessBranch(branchID) {
		return nil, errBranchScope
	}
	var out []Schedule
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.schedules(ctx, q, p.TenantID, branchID, yearID)
		return err
	})
	return out, err
}

func (s *Service) findSchedule(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Schedule, error) {
	r, err := q.TtGetSchedule(ctx, sqlc.TtGetScheduleParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return Schedule{}, errSchedule
	}
	if err != nil {
		return Schedule{}, err
	}
	all, err := s.schedules(ctx, q, p.TenantID, r.BranchID, r.AcademicYearID)
	if err != nil {
		return Schedule{}, err
	}
	for _, sc := range all {
		if sc.ID == id {
			return sc, nil
		}
	}
	return Schedule{}, errSchedule
}

// checkWeekdays: one schedule per weekday per branch and year.
func checkWeekdays(others []Schedule, self uuid.UUID, days []int) error {
	for _, o := range others {
		if o.ID == self {
			continue
		}
		for _, d := range o.Weekdays {
			if slices.Contains(days, int(d)) {
				return apperr.Conflict("weekday_taken", time.Weekday(d).String()+" already follows the "+o.Name+" schedule.")
			}
		}
	}
	return nil
}

func int16s(in []int) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		out[i] = int16(v)
	}
	return out
}

func (s *Service) savePeriods(ctx context.Context, q *sqlc.Queries, p *auth.Principal, scheduleID uuid.UUID,
	existing []Period, in []PeriodInput) error {
	known := map[uuid.UUID]bool{}
	for _, e := range existing {
		known[e.ID] = true
	}
	arg := sqlc.TtUpsertPeriodsParams{TenantID: p.TenantID, BellScheduleID: scheduleID}
	keep := map[uuid.UUID]bool{}
	var errs []apperr.FieldError
	for i, pi := range in {
		id := uuid.Must(uuid.NewV7())
		if pi.ID != nil {
			if !known[*pi.ID] {
				errs = append(errs, fe("periods."+strconv.Itoa(i)+".id", "unknown", "This period isn't in the schedule."))
				continue
			}
			id = *pi.ID
			keep[id] = true
		}
		arg.Ids = append(arg.Ids, id)
		arg.Names = append(arg.Names, pi.Name)
		arg.StartTimes = append(arg.StartTimes, pi.Start)
		arg.EndTimes = append(arg.EndTimes, pi.End)
		arg.IsBreaks = append(arg.IsBreaks, pi.IsBreak)
		arg.Sorts = append(arg.Sorts, int32(i))
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	var drop []uuid.UUID
	for _, e := range existing {
		if !keep[e.ID] {
			drop = append(drop, e.ID)
		}
	}
	if len(drop) > 0 {
		used, err := q.TtPeriodsInUse(ctx, sqlc.TtPeriodsInUseParams{TenantID: p.TenantID, Ids: drop})
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return apperr.Conflict("period_in_use", "A period you removed is used by a timetable or an attendance register.")
		}
		if err := q.TtDeletePeriods(ctx, sqlc.TtDeletePeriodsParams{TenantID: p.TenantID, Ids: drop}); err != nil {
			return err
		}
	}
	// Breaks can't hold lessons: refuse turning a used period into a break.
	var toBreak []uuid.UUID
	for i, pi := range in {
		if pi.IsBreak && pi.ID != nil {
			for _, e := range existing {
				if e.ID == *pi.ID && !e.IsBreak {
					toBreak = append(toBreak, arg.Ids[i])
				}
			}
		}
	}
	if len(toBreak) > 0 {
		used, err := q.TtPeriodsInUse(ctx, sqlc.TtPeriodsInUseParams{TenantID: p.TenantID, Ids: toBreak})
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return apperr.Conflict("period_in_use", "A period with lessons can't become a break.")
		}
	}
	return q.TtUpsertPeriods(ctx, arg)
}

// CreateSchedule adds a bell schedule.
func (s *Service) CreateSchedule(ctx context.Context, p *auth.Principal, in ScheduleInput, m audit.Meta) (Schedule, error) {
	days, errs := validateSchedule(in)
	if errs != nil {
		return Schedule{}, apperr.Validation(errs)
	}
	if !p.CanAccessBranch(in.BranchID) {
		return Schedule{}, errBranchScope
	}
	id := uuid.Must(uuid.NewV7())
	var out Schedule
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := q.TtYear(ctx, sqlc.TtYearParams{TenantID: p.TenantID, ID: in.AcademicYearID})
		if database.IsNoRows(err) || (err == nil && y.BranchID != in.BranchID) {
			return apperr.Validation([]apperr.FieldError{fe("academic_year_id", "invalid", "Pick an academic year of this branch.")})
		}
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		others, err := s.schedules(ctx, q, p.TenantID, in.BranchID, in.AcademicYearID)
		if err != nil {
			return err
		}
		if err := checkWeekdays(others, uuid.Nil, days); err != nil {
			return err
		}
		err = q.TtInsertSchedule(ctx, sqlc.TtInsertScheduleParams{ID: id, TenantID: p.TenantID, BranchID: in.BranchID,
			AcademicYearID: in.AcademicYearID, Name: in.Name, Weekdays: int16s(days), CreatedBy: &p.UserID})
		if _, dup := database.IsUniqueViolation(err); dup {
			return apperr.Conflict("name_taken", "A schedule with this name already exists.")
		}
		if err != nil {
			return err
		}
		if err := s.savePeriods(ctx, q, p, id, nil, in.Periods); err != nil {
			return err
		}
		if out, err = s.findSchedule(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.schedule.create", "bell_schedule", id, &in.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateSchedule replaces a schedule's name, weekdays and periods (existing periods keep their ids).
func (s *Service) UpdateSchedule(ctx context.Context, p *auth.Principal, id uuid.UUID, in ScheduleInput, m audit.Meta) (Schedule, error) {
	var out Schedule
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.findSchedule(ctx, q, p, id)
		if err != nil {
			return err
		}
		in.BranchID, in.AcademicYearID = before.BranchID, before.AcademicYearID
		days, errs := validateSchedule(in)
		if errs != nil {
			return apperr.Validation(errs)
		}
		y, err := q.TtYear(ctx, sqlc.TtYearParams{TenantID: p.TenantID, ID: before.AcademicYearID})
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		others, err := s.schedules(ctx, q, p.TenantID, before.BranchID, before.AcademicYearID)
		if err != nil {
			return err
		}
		if err := checkWeekdays(others, id, days); err != nil {
			return err
		}
		used, err := q.TtScheduleWeekdaysUsed(ctx, sqlc.TtScheduleWeekdaysUsedParams{TenantID: p.TenantID, BellScheduleID: id})
		if err != nil {
			return err
		}
		for _, d := range used {
			if !slices.Contains(days, int(d)) {
				return apperr.Conflict("weekday_in_use", "Timetables have lessons on "+time.Weekday(d).String()+" in this schedule.")
			}
		}
		err = q.TtUpdateSchedule(ctx, sqlc.TtUpdateScheduleParams{TenantID: p.TenantID, ID: id, Name: in.Name,
			Weekdays: int16s(days), UpdatedBy: &p.UserID})
		if _, dup := database.IsUniqueViolation(err); dup {
			return apperr.Conflict("name_taken", "A schedule with this name already exists.")
		}
		if err != nil {
			return err
		}
		if err := s.savePeriods(ctx, q, p, id, before.Periods, in.Periods); err != nil {
			return err
		}
		if out, err = s.findSchedule(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.schedule.update", "bell_schedule", id, &before.BranchID, before, out, m)
	})
	return out, err
}

// DeleteSchedule removes a schedule none of whose periods are used.
func (s *Service) DeleteSchedule(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.findSchedule(ctx, q, p, id)
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(before.Periods))
		for i, pr := range before.Periods {
			ids[i] = pr.ID
		}
		used, err := q.TtPeriodsInUse(ctx, sqlc.TtPeriodsInUseParams{TenantID: p.TenantID, Ids: ids})
		if err != nil {
			return err
		}
		if len(used) > 0 {
			return apperr.Conflict("schedule_in_use", "Timetables or attendance registers use this schedule's periods.")
		}
		if err := q.TtDeleteSchedule(ctx, sqlc.TtDeleteScheduleParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.schedule.delete", "bell_schedule", id, &before.BranchID, before, nil, m)
	})
}

// ── Section timetables ──────────────────────────────────────────────────

// SectionRef names a section.
type SectionRef struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	ClassID          uuid.UUID `json:"class_id"`
	ClassName        string    `json:"class_name"`
	BranchID         uuid.UUID `json:"branch_id"`
	AcademicYearID   uuid.UUID `json:"academic_year_id"`
	AcademicYearName string    `json:"academic_year_name"`
	YearClosed       bool      `json:"year_closed"`
}

// Slot is one lesson: weekday × period → subject, teacher, room.
type Slot struct {
	ID           uuid.UUID  `json:"id"`
	Weekday      int16      `json:"weekday"`
	PeriodID     uuid.UUID  `json:"period_id"`
	PeriodName   string     `json:"period_name"`
	StartTime    string     `json:"start_time"`
	EndTime      string     `json:"end_time"`
	SectionID    uuid.UUID  `json:"section_id"`
	SectionName  string     `json:"section_name"`
	ClassName    string     `json:"class_name"`
	SubjectID    *uuid.UUID `json:"subject_id"`
	SubjectName  string     `json:"subject_name"`
	SubjectColor *string    `json:"subject_color"`
	EmployeeID   *uuid.UUID `json:"employee_id"`
	EmployeeName string     `json:"employee_name"`
	RoomID       *uuid.UUID `json:"room_id"`
	RoomName     string     `json:"room_name"`
	timetableID  uuid.UUID
}

func slotOf(r sqlc.TtSlotsRow) Slot {
	return Slot{ID: r.ID, Weekday: r.Weekday, PeriodID: r.PeriodID, PeriodName: r.PeriodName, StartTime: r.StartTime,
		EndTime: r.EndTime, SectionID: r.SectionID, SectionName: r.SectionName, ClassName: r.ClassName,
		SubjectID: r.SubjectID, SubjectName: r.SubjectName, SubjectColor: r.SubjectColor, EmployeeID: r.EmployeeID,
		EmployeeName: r.EmployeeName, RoomID: r.RoomID, RoomName: r.RoomName, timetableID: r.TimetableID}
}

func slotsOf[T sqlc.TtSlotsRow | sqlc.TtEffectiveSlotsRow | sqlc.TtSlotsByIDsRow](rows []T) []Slot {
	out := make([]Slot, len(rows))
	for i, r := range rows {
		out[i] = slotOf(sqlc.TtSlotsRow(r))
	}
	return out
}

// Version is one timetable version; Slots is empty in the history list.
type Version struct {
	ID              uuid.UUID  `json:"id"`
	Version         int32      `json:"version"`
	Status          string     `json:"status"`
	EffectiveFrom   *Date      `json:"effective_from"`
	PublishedAt     *time.Time `json:"published_at"`
	PublishedByName string     `json:"published_by_name"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Slots           []Slot     `json:"slots,omitempty"`
}

// Conflict is a lesson that breaks a hard rule: it clashes with another section's published timetable (teacher,
// room) or with the teacher's limits (max_periods, unavailable; D088). Detail explains the limit ones.
type Conflict struct {
	Weekday          int16      `json:"weekday"`
	PeriodID         uuid.UUID  `json:"period_id"`
	Kind             string     `json:"kind"` // teacher | room | max_periods | unavailable
	OtherSectionID   *uuid.UUID `json:"other_section_id"`
	OtherSectionName string     `json:"other_section_name"`
	OtherClassName   string     `json:"other_class_name"`
	OtherPeriodName  string     `json:"other_period_name"`
	Detail           string     `json:"detail,omitempty"`
}

// SubjectLoad compares a subject's weekly target with the lessons it gets.
type SubjectLoad struct {
	SubjectID      uuid.UUID `json:"subject_id"`
	SubjectName    string    `json:"subject_name"`
	PeriodsPerWeek *int16    `json:"periods_per_week"`
	Scheduled      int32     `json:"scheduled"`
}

// SectionTimetable is everything the section editor needs.
type SectionTimetable struct {
	Section     SectionRef    `json:"section"`
	Schedules   []Schedule    `json:"schedules"`
	Published   *Version      `json:"published"`
	Draft       *Version      `json:"draft"`
	History     []Version     `json:"history"`
	Conflicts   []Conflict    `json:"conflicts"`
	SubjectLoad []SubjectLoad `json:"subject_load"`
}

func (s *Service) section(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.TtSectionRow, error) {
	r, err := q.TtSection(ctx, sqlc.TtSectionParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
		return r, errSection
	}
	return r, err
}

func (s *Service) loadSection(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sec sqlc.TtSectionRow) (SectionTimetable, error) {
	out := SectionTimetable{
		Section: SectionRef{ID: sec.ID, Name: sec.Name, ClassID: sec.ClassID, ClassName: sec.ClassName,
			BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID, AcademicYearName: sec.YearName,
			YearClosed: sec.YearStatus == "closed"},
		History: []Version{}, Conflicts: []Conflict{},
	}
	var err error
	if out.Schedules, err = s.schedules(ctx, q, p.TenantID, sec.BranchID, sec.AcademicYearID); err != nil {
		return out, err
	}
	versions, err := q.TtTimetables(ctx, sqlc.TtTimetablesParams{TenantID: p.TenantID, SectionID: sec.ID})
	if err != nil {
		return out, err
	}
	var ids []uuid.UUID
	byID := map[uuid.UUID]*Version{}
	for _, v := range versions {
		ver := Version{ID: v.ID, Version: v.Version, Status: v.Status, EffectiveFrom: dateOf(v.EffectiveFrom),
			PublishedAt: v.PublishedAt, PublishedByName: v.PublishedByName, UpdatedAt: v.UpdatedAt}
		switch v.Status {
		case "draft":
			out.Draft = &ver
		case "published":
			out.Published = &ver
		}
		if v.Status != "draft" {
			out.History = append(out.History, ver)
		}
	}
	for _, v := range []*Version{out.Draft, out.Published} {
		if v != nil {
			v.Slots = []Slot{}
			ids = append(ids, v.ID)
			byID[v.ID] = v
		}
	}
	rows, err := q.TtSlots(ctx, sqlc.TtSlotsParams{TenantID: p.TenantID, TimetableIds: ids})
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		v := byID[r.TimetableID]
		v.Slots = append(v.Slots, slotOf(r))
	}
	working := out.Draft
	if working == nil {
		working = out.Published
	}
	loadID := uuid.Nil
	if working != nil {
		loadID = working.ID
		cs, err := q.TtConflicts(ctx, sqlc.TtConflictsParams{TenantID: p.TenantID, TimetableID: working.ID})
		if err != nil {
			return out, err
		}
		for _, c := range cs {
			other := c.OtherSectionID
			out.Conflicts = append(out.Conflicts, Conflict{Weekday: c.Weekday, PeriodID: c.PeriodID, Kind: c.Kind,
				OtherSectionID: &other, OtherSectionName: c.OtherSectionName, OtherClassName: c.OtherClassName,
				OtherPeriodName: c.OtherPeriodName})
		}
		limits, err := s.constraintConflicts(ctx, q, p.TenantID, sec.ID, working.Slots)
		if err != nil {
			return out, err
		}
		out.Conflicts = append(out.Conflicts, limits...)
	}
	load, err := q.TtSubjectLoad(ctx, sqlc.TtSubjectLoadParams{TenantID: p.TenantID, TimetableID: loadID,
		ClassID: sec.ClassID, AcademicYearID: sec.AcademicYearID})
	if err != nil {
		return out, err
	}
	out.SubjectLoad = make([]SubjectLoad, len(load))
	for i, l := range load {
		out.SubjectLoad[i] = SubjectLoad(l)
	}
	return out, nil
}

// SectionTimetable returns a section's schedules, published and draft versions, clashes and subject load.
func (s *Service) SectionTimetable(ctx context.Context, p *auth.Principal, sectionID uuid.UUID) (SectionTimetable, error) {
	var out SectionTimetable
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		out, err = s.loadSection(ctx, q, p, sec)
		return err
	})
	return out, err
}

// SlotInput is one lesson in a draft. Nil ids mean "none".
type SlotInput struct {
	Weekday    int
	PeriodID   uuid.UUID
	SubjectID  *uuid.UUID
	EmployeeID *uuid.UUID
	RoomID     *uuid.UUID
}

func orNil(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// SaveDraft replaces the section's draft lessons (creating the draft if needed). Clashes are reported, not refused;
// publishing refuses them.
func (s *Service) SaveDraft(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, slots []SlotInput, m audit.Meta) (SectionTimetable, error) {
	var out SectionTimetable
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		if sec.YearStatus == "closed" {
			return errYearClosed
		}
		cur, err := s.loadSection(ctx, q, p, sec)
		if err != nil {
			return err
		}
		if err := s.validateSlots(ctx, q, p, sec, cur, slots); err != nil {
			return err
		}
		draftID := uuid.Nil
		if cur.Draft != nil {
			draftID = cur.Draft.ID
			if err := q.TtTouchTimetable(ctx, sqlc.TtTouchTimetableParams{TenantID: p.TenantID, ID: draftID, UpdatedBy: &p.UserID}); err != nil {
				return err
			}
		} else {
			draftID = uuid.Must(uuid.NewV7())
			if _, err := q.TtInsertTimetable(ctx, sqlc.TtInsertTimetableParams{ID: draftID, TenantID: p.TenantID,
				BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID, SectionID: sec.ID, CreatedBy: &p.UserID}); err != nil {
				return err
			}
		}
		if err := q.TtDeleteSlots(ctx, sqlc.TtDeleteSlotsParams{TenantID: p.TenantID, TimetableID: draftID}); err != nil {
			return err
		}
		arg := sqlc.TtInsertSlotsParams{TenantID: p.TenantID, TimetableID: draftID}
		for _, sl := range slots {
			if sl.SubjectID == nil && sl.EmployeeID == nil && sl.RoomID == nil {
				continue
			}
			arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
			arg.Weekdays = append(arg.Weekdays, int16(sl.Weekday))
			arg.PeriodIds = append(arg.PeriodIds, sl.PeriodID)
			arg.SubjectIds = append(arg.SubjectIds, orNil(sl.SubjectID))
			arg.EmployeeIds = append(arg.EmployeeIds, orNil(sl.EmployeeID))
			arg.RoomIds = append(arg.RoomIds, orNil(sl.RoomID))
		}
		if len(arg.Ids) > 0 {
			if err := q.TtInsertSlots(ctx, arg); err != nil {
				return err
			}
		}
		if out, err = s.loadSection(ctx, q, p, sec); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.draft.save", "timetable", draftID, &sec.BranchID, nil,
			map[string]any{"section_id": sec.ID, "lessons": len(arg.Ids)}, m)
	})
	return out, err
}

func (s *Service) validateSlots(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sec sqlc.TtSectionRow,
	cur SectionTimetable, slots []SlotInput) error {
	if len(slots) > 7*maxPeriods {
		return apperr.Validation([]apperr.FieldError{fe("slots", "max", "Too many lessons.")})
	}
	type period struct{ isBreak bool }
	byDay := map[int]map[uuid.UUID]period{}
	for _, sc := range cur.Schedules {
		ps := map[uuid.UUID]period{}
		for _, pr := range sc.Periods {
			ps[pr.ID] = period{pr.IsBreak}
		}
		for _, d := range sc.Weekdays {
			byDay[int(d)] = ps
		}
	}
	subjects := map[uuid.UUID]bool{}
	for _, l := range cur.SubjectLoad {
		subjects[l.SubjectID] = true
	}
	var empIDs, roomIDs []uuid.UUID
	for _, sl := range slots {
		if sl.EmployeeID != nil {
			empIDs = append(empIDs, *sl.EmployeeID)
		}
		if sl.RoomID != nil {
			roomIDs = append(roomIDs, *sl.RoomID)
		}
	}
	emps, err := q.TtActiveEmployees(ctx, sqlc.TtActiveEmployeesParams{TenantID: p.TenantID, Ids: empIDs})
	if err != nil {
		return err
	}
	okEmp := map[uuid.UUID]bool{}
	for _, e := range emps {
		okEmp[e.ID] = true
	}
	rooms, err := q.TtBranchRooms(ctx, sqlc.TtBranchRoomsParams{TenantID: p.TenantID, BranchID: sec.BranchID, Ids: roomIDs})
	if err != nil {
		return err
	}
	okRoom := map[uuid.UUID]bool{}
	for _, r := range rooms {
		okRoom[r] = true
	}
	var errs []apperr.FieldError
	seen := map[[2]any]bool{}
	for i, sl := range slots {
		f := "slots." + strconv.Itoa(i)
		ps, ok := byDay[sl.Weekday]
		pr, okP := ps[sl.PeriodID]
		switch {
		case sl.Weekday < 0 || sl.Weekday > 6 || !ok:
			errs = append(errs, fe(f+".weekday", "no_schedule", "No bell schedule covers this day."))
			continue
		case !okP:
			errs = append(errs, fe(f+".period_id", "invalid", "This period isn't in the day's bell schedule."))
			continue
		case pr.isBreak:
			errs = append(errs, fe(f+".period_id", "break", "Lessons can't be put in a break."))
			continue
		}
		key := [2]any{sl.Weekday, sl.PeriodID}
		if seen[key] {
			errs = append(errs, fe(f, "duplicate", "Two lessons in the same period."))
		}
		seen[key] = true
		if sl.SubjectID != nil && !subjects[*sl.SubjectID] {
			errs = append(errs, fe(f+".subject_id", "not_in_class", "This subject isn't taught in the class this year."))
		}
		if sl.EmployeeID != nil && !okEmp[*sl.EmployeeID] {
			errs = append(errs, fe(f+".employee_id", "invalid", "Pick an active staff member."))
		}
		if sl.RoomID != nil && !okRoom[*sl.RoomID] {
			errs = append(errs, fe(f+".room_id", "invalid", "Pick a room of this branch."))
		}
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	return nil
}

// DiscardDraft drops the section's draft.
func (s *Service) DiscardDraft(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, m audit.Meta) (SectionTimetable, error) {
	var out SectionTimetable
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		cur, err := s.loadSection(ctx, q, p, sec)
		if err != nil {
			return err
		}
		if cur.Draft == nil {
			out = cur
			return nil
		}
		if err := q.TtDeleteTimetable(ctx, sqlc.TtDeleteTimetableParams{TenantID: p.TenantID, ID: cur.Draft.ID}); err != nil {
			return err
		}
		if out, err = s.loadSection(ctx, q, p, sec); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.draft.discard", "timetable", cur.Draft.ID, &sec.BranchID, nil, nil, m)
	})
	return out, err
}

// Publish makes the draft the section's timetable from effectiveFrom (default today); the previous version is
// archived and stays in effect for earlier dates. Clashes with other published timetables block publishing.
func (s *Service) Publish(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, effectiveFrom *time.Time, m audit.Meta) (SectionTimetable, error) {
	var out SectionTimetable
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.section(ctx, q, p, sectionID)
		if err != nil {
			return err
		}
		if sec.YearStatus == "closed" {
			return errYearClosed
		}
		cur, err := s.loadSection(ctx, q, p, sec)
		if err != nil {
			return err
		}
		if cur.Draft == nil {
			return errNoDraft
		}
		if len(cur.Draft.Slots) == 0 {
			return apperr.Rule("timetable_empty", "Add lessons before publishing.")
		}
		if n := len(cur.Conflicts); n > 0 {
			return apperr.Conflict("timetable_conflicts", strconv.Itoa(n)+" lesson(s) clash with other timetables or break a teacher's limits. Resolve them first.")
		}
		from := s.today(ctx, q, p.TenantID)
		if effectiveFrom != nil {
			from = *effectiveFrom
		}
		if pub := cur.Published; pub != nil && pub.EffectiveFrom != nil && from.Before(pub.EffectiveFrom.Time) {
			return apperr.Validation([]apperr.FieldError{fe("effective_from", "before_current",
				"The new version can't start before the current one ("+pub.EffectiveFrom.Format(time.DateOnly)+").")})
		}
		if err := q.TtArchivePublished(ctx, sqlc.TtArchivePublishedParams{TenantID: p.TenantID, SectionID: sec.ID}); err != nil {
			return err
		}
		if err := q.TtPublish(ctx, sqlc.TtPublishParams{TenantID: p.TenantID, ID: cur.Draft.ID,
			EffectiveFrom: pgDate(from), PublishedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.loadSection(ctx, q, p, sec); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.publish", "timetable", cur.Draft.ID, &sec.BranchID, nil,
			map[string]any{"section_id": sec.ID, "version": cur.Draft.Version, "effective_from": from.Format(time.DateOnly)}, m)
	})
	return out, err
}

// ── Teacher and room views ──────────────────────────────────────────────

// SubLesson is a lesson moved to a substitute on a date.
type SubLesson struct {
	ID                     uuid.UUID  `json:"id"`
	Date                   Date       `json:"date"`
	Slot                   Slot       `json:"slot"`
	OriginalEmployeeID     *uuid.UUID `json:"original_employee_id"`
	OriginalEmployeeName   string     `json:"original_employee_name"`
	SubstituteEmployeeID   uuid.UUID  `json:"substitute_employee_id"`
	SubstituteEmployeeName string     `json:"substitute_employee_name"`
	Reason                 *string    `json:"reason"`
}

// Week is a teacher's or room's lessons for the week around a date.
type Week struct {
	Date          Date        `json:"date"`
	WeekStart     Date        `json:"week_start"`
	Employee      *Person     `json:"employee,omitempty"`
	Room          *RoomRef    `json:"room,omitempty"`
	Slots         []Slot      `json:"slots"`
	Substitutions []SubLesson `json:"substitutions"`
}

// Person names a staff member.
type Person struct {
	ID       uuid.UUID `json:"id"`
	FullName string    `json:"full_name"`
	Code     string    `json:"employee_code"`
}

// RoomRef names a room.
type RoomRef struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Code     string    `json:"code"`
	Capacity *int32    `json:"capacity"`
}

func (s *Service) subLessons(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, rows []sqlc.TtSubstitutionsRow) ([]SubLesson, error) {
	out := make([]SubLesson, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, len(rows))
	for i, r := range rows {
		ids[i] = r.TimetableSlotID
	}
	slotRows, err := q.TtSlotsByIDs(ctx, sqlc.TtSlotsByIDsParams{TenantID: tenantID, Ids: ids})
	if err != nil {
		return nil, err
	}
	slots := map[uuid.UUID]Slot{}
	for _, sl := range slotsOf(slotRows) {
		slots[sl.ID] = sl
	}
	for _, r := range rows {
		out = append(out, SubLesson{ID: r.ID, Date: Date{r.Date.Time}, Slot: slots[r.TimetableSlotID],
			OriginalEmployeeID: r.OriginalEmployeeID, OriginalEmployeeName: r.OriginalEmployeeName,
			SubstituteEmployeeID: r.SubstituteEmployeeID, SubstituteEmployeeName: r.SubstituteEmployeeName, Reason: r.Reason})
	}
	return out, nil
}

func (s *Service) week(ctx context.Context, q *sqlc.Queries, p *auth.Principal, date *time.Time,
	employee, room *uuid.UUID) (Week, error) {
	d := s.today(ctx, q, p.TenantID)
	if date != nil {
		d = *date
	}
	start := weekStart(d)
	w := Week{Date: Date{d}, WeekStart: Date{start}, Substitutions: []SubLesson{}}
	rows, err := q.TtEffectiveSlots(ctx, sqlc.TtEffectiveSlotsParams{TenantID: p.TenantID, Date: pgDate(d),
		EmployeeID: employee, RoomID: room})
	if err != nil {
		return w, err
	}
	w.Slots = slotsOf(rows)
	if employee != nil {
		subs, err := q.TtSubstitutions(ctx, sqlc.TtSubstitutionsParams{TenantID: p.TenantID, FromDate: pgDate(start),
			ToDate: pgDate(start.AddDate(0, 0, 6)), EmployeeID: employee})
		if err != nil {
			return w, err
		}
		if w.Substitutions, err = s.subLessons(ctx, q, p.TenantID, subs); err != nil {
			return w, err
		}
	}
	return w, nil
}

// TeacherWeek is a teacher's timetable for the week around date, with substitutions they give or cover.
func (s *Service) TeacherWeek(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, date *time.Time) (Week, error) {
	var out Week
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		e, err := q.TtEmployee(ctx, sqlc.TtEmployeeParams{TenantID: p.TenantID, ID: employeeID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(e.BranchID)) {
			return errEmployee
		}
		if err != nil {
			return err
		}
		if out, err = s.week(ctx, q, p, date, &employeeID, nil); err != nil {
			return err
		}
		out.Employee = &Person{ID: e.ID, FullName: e.FullName, Code: e.EmployeeCode}
		return nil
	})
	return out, err
}

// RoomWeek is a room's timetable for the week around date.
func (s *Service) RoomWeek(ctx context.Context, p *auth.Principal, roomID uuid.UUID, date *time.Time) (Week, error) {
	var out Week
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := q.TtRoom(ctx, sqlc.TtRoomParams{TenantID: p.TenantID, ID: roomID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(r.BranchID)) {
			return errRoom
		}
		if err != nil {
			return err
		}
		if out, err = s.week(ctx, q, p, date, nil, &roomID); err != nil {
			return err
		}
		out.Room = &RoomRef{ID: r.ID, Name: r.Name, Code: r.Code, Capacity: r.Capacity}
		return nil
	})
	return out, err
}

// ── Substitutions ───────────────────────────────────────────────────────

// AbsentTeacher is a staff member marked absent or on leave, with how many lessons they had.
type AbsentTeacher struct {
	EmployeeID uuid.UUID `json:"employee_id"`
	FullName   string    `json:"full_name"`
	Status     string    `json:"status"`
	Lessons    int       `json:"lessons"`
	Covered    int       `json:"covered"`
}

// DayLesson is a lesson that needs (or has) cover on the day.
type DayLesson struct {
	Slot          Slot       `json:"slot"`
	TeacherAbsent bool       `json:"teacher_absent"`
	Substitution  *SubLesson `json:"substitution"`
}

// SubstitutionDay is a branch's cover board for a date.
type SubstitutionDay struct {
	Date         Date            `json:"date"`
	Weekday      int             `json:"weekday"`
	ClosedReason *string         `json:"closed_reason"`
	Absent       []AbsentTeacher `json:"absent"`
	Lessons      []DayLesson     `json:"lessons"`
}

func (s *Service) substitutionDay(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal,
	branchID uuid.UUID, d time.Time) (SubstitutionDay, error) {
	out := SubstitutionDay{Date: Date{d}, Weekday: int(d.Weekday()), Absent: []AbsentTeacher{}, Lessons: []DayLesson{}}
	closed, err := s.calendar.ClosedDays(ctx, tx, p.TenantID, branchID, d, d)
	if err != nil {
		return out, err
	}
	if r, ok := closed[d]; ok {
		out.ClosedReason = &r
	}
	absentRows, err := q.TtAbsentStaff(ctx, sqlc.TtAbsentStaffParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(d)})
	if err != nil {
		return out, err
	}
	absent := map[uuid.UUID]int{}
	for i, a := range absentRows {
		absent[a.EmployeeID] = i
		out.Absent = append(out.Absent, AbsentTeacher{EmployeeID: a.EmployeeID, FullName: a.FullName, Status: a.Status})
	}
	wd := int16(d.Weekday())
	rows, err := q.TtEffectiveSlots(ctx, sqlc.TtEffectiveSlotsParams{TenantID: p.TenantID, Date: pgDate(d),
		BranchID: &branchID, Weekday: &wd})
	if err != nil {
		return out, err
	}
	subRows, err := q.TtSubstitutions(ctx, sqlc.TtSubstitutionsParams{TenantID: p.TenantID, FromDate: pgDate(d),
		ToDate: pgDate(d), BranchID: &branchID})
	if err != nil {
		return out, err
	}
	subs, err := s.subLessons(ctx, q, p.TenantID, subRows)
	if err != nil {
		return out, err
	}
	bySlot := map[uuid.UUID]*SubLesson{}
	for i := range subs {
		bySlot[subs[i].Slot.ID] = &subs[i]
	}
	for _, sl := range slotsOf(rows) {
		i, away := -1, false
		if sl.EmployeeID != nil {
			i, away = absent[*sl.EmployeeID]
		}
		sub := bySlot[sl.ID]
		if away {
			out.Absent[i].Lessons++
			if sub != nil {
				out.Absent[i].Covered++
			}
		}
		if away || sub != nil {
			out.Lessons = append(out.Lessons, DayLesson{Slot: sl, TeacherAbsent: away, Substitution: sub})
		}
	}
	return out, nil
}

// SubstitutionDay lists the lessons of absent teachers (and any arranged cover) in a branch on a date.
func (s *Service) SubstitutionDay(ctx context.Context, p *auth.Principal, branchID uuid.UUID, date *time.Time) (SubstitutionDay, error) {
	if !p.CanAccessBranch(branchID) {
		return SubstitutionDay{}, errBranchScope
	}
	var out SubstitutionDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		d := s.today(ctx, q, p.TenantID)
		if date != nil {
			d = *date
		}
		var err error
		out, err = s.substitutionDay(ctx, tx, q, p, branchID, d)
		return err
	})
	return out, err
}

// lessonOn loads a lesson and checks it is held on date (right weekday, its timetable in effect).
func (s *Service) lessonOn(ctx context.Context, q *sqlc.Queries, p *auth.Principal, slotID uuid.UUID, d time.Time) (Slot, uuid.UUID, error) {
	o, err := q.TtSlotOwner(ctx, sqlc.TtSlotOwnerParams{TenantID: p.TenantID, ID: slotID})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(o.BranchID)) {
		return Slot{}, uuid.Nil, errSlot
	}
	if err != nil {
		return Slot{}, uuid.Nil, err
	}
	cur, err := q.TtTimetableInEffect(ctx, sqlc.TtTimetableInEffectParams{TenantID: p.TenantID, SectionID: o.SectionID, Date: pgDate(d)})
	if database.IsNoRows(err) || (err == nil && (cur != o.TimetableID || int(o.Weekday) != int(d.Weekday()))) {
		return Slot{}, uuid.Nil, apperr.Rule("not_on_date", "This lesson isn't held on that date.")
	}
	if err != nil {
		return Slot{}, uuid.Nil, err
	}
	rows, err := q.TtSlotsByIDs(ctx, sqlc.TtSlotsByIDsParams{TenantID: p.TenantID, Ids: []uuid.UUID{slotID}})
	if err != nil || len(rows) == 0 {
		return Slot{}, uuid.Nil, errSlot
	}
	return slotsOf(rows)[0], o.BranchID, nil
}

// candidates lists the branch's teachers for a lesson on a date: whether each is free then, teaches the subject,
// and how many lessons they have that day.
func (s *Service) candidates(ctx context.Context, q *sqlc.Queries, p *auth.Principal, lesson Slot, branchID uuid.UUID, d time.Time) ([]Candidate, error) {
	teachers, err := q.TtBranchTeachers(ctx, sqlc.TtBranchTeachersParams{TenantID: p.TenantID, BranchID: branchID})
	if err != nil {
		return nil, err
	}
	absentRows, err := q.TtAbsentStaff(ctx, sqlc.TtAbsentStaffParams{TenantID: p.TenantID, BranchID: branchID, Date: pgDate(d)})
	if err != nil {
		return nil, err
	}
	absent := map[uuid.UUID]bool{}
	for _, a := range absentRows {
		absent[a.EmployeeID] = true
	}
	wd := int16(d.Weekday())
	dayRows, err := q.TtEffectiveSlots(ctx, sqlc.TtEffectiveSlotsParams{TenantID: p.TenantID, Date: pgDate(d), Weekday: &wd})
	if err != nil {
		return nil, err
	}
	subRows, err := q.TtSubstitutions(ctx, sqlc.TtSubstitutionsParams{TenantID: p.TenantID, FromDate: pgDate(d), ToDate: pgDate(d)})
	if err != nil {
		return nil, err
	}
	subs, err := s.subLessons(ctx, q, p.TenantID, subRows)
	if err != nil {
		return nil, err
	}
	// Who teaches what today: own lessons not handed over, plus cover taken (except this lesson's own cover).
	given := map[uuid.UUID]bool{}
	var day []Slot
	for _, su := range subs {
		given[su.Slot.ID] = true
		if su.Slot.ID != lesson.ID {
			sl := su.Slot
			sl.EmployeeID = &su.SubstituteEmployeeID
			day = append(day, sl)
		}
	}
	for _, sl := range slotsOf(dayRows) {
		if !given[sl.ID] {
			day = append(day, sl)
		}
	}
	out := make([]Candidate, 0, len(teachers))
	for _, t := range teachers {
		if absent[t.ID] || (lesson.EmployeeID != nil && *lesson.EmployeeID == t.ID) {
			continue
		}
		c := Candidate{EmployeeID: t.ID, FullName: t.FullName, Free: true,
			TeachesSubject: lesson.SubjectID != nil && slices.Contains(t.SubjectIds, *lesson.SubjectID)}
		for _, sl := range day {
			if sl.EmployeeID == nil || *sl.EmployeeID != t.ID {
				continue
			}
			c.PeriodsToday++
			if overlaps(sl.StartTime, sl.EndTime, lesson.StartTime, lesson.EndTime) {
				c.Free = false
			}
		}
		out = append(out, c)
	}
	rankCandidates(out)
	return out, nil
}

// Candidates suggests substitutes for a lesson on a date (free teachers first, subject teachers first).
func (s *Service) Candidates(ctx context.Context, p *auth.Principal, slotID uuid.UUID, d time.Time) ([]Candidate, error) {
	var out []Candidate
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		lesson, branchID, err := s.lessonOn(ctx, q, p, slotID, d)
		if err != nil {
			return err
		}
		out, err = s.candidates(ctx, q, p, lesson, branchID, d)
		return err
	})
	return out, err
}

// SubstituteInput arranges cover for a lesson on a date.
type SubstituteInput struct {
	SlotID       uuid.UUID
	Date         time.Time
	SubstituteID uuid.UUID
	Reason       *string
}

// Substitute records (or changes) the cover for a lesson on a date and returns the day's board.
func (s *Service) Substitute(ctx context.Context, p *auth.Principal, in SubstituteInput, m audit.Meta) (SubstitutionDay, error) {
	var out SubstitutionDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		lesson, branchID, err := s.lessonOn(ctx, q, p, in.SlotID, in.Date)
		if err != nil {
			return err
		}
		if lesson.EmployeeID != nil && *lesson.EmployeeID == in.SubstituteID {
			return apperr.Validation([]apperr.FieldError{fe("substitute_employee_id", "same_teacher", "Pick someone other than the lesson's teacher.")})
		}
		cands, err := s.candidates(ctx, q, p, lesson, branchID, in.Date)
		if err != nil {
			return err
		}
		found := false
		for _, c := range cands {
			if c.EmployeeID == in.SubstituteID {
				if !c.Free {
					return apperr.Conflict("substitute_busy", c.FullName+" teaches another lesson at that time.")
				}
				found = true
			}
		}
		if !found {
			return apperr.Validation([]apperr.FieldError{fe("substitute_employee_id", "unavailable",
				"Pick a teacher of this branch who is present that day.")})
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.TtInsertSubstitution(ctx, sqlc.TtInsertSubstitutionParams{ID: id, TenantID: p.TenantID, BranchID: branchID,
			Date: pgDate(in.Date), TimetableSlotID: lesson.ID, OriginalEmployeeID: lesson.EmployeeID,
			SubstituteEmployeeID: in.SubstituteID, Reason: in.Reason, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.substitutionDay(ctx, tx, q, p, branchID, in.Date); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.substitution.save", "timetable_slot", lesson.ID, &branchID, nil,
			map[string]any{"date": in.Date.Format(time.DateOnly), "substitute_employee_id": in.SubstituteID}, m)
	})
	return out, err
}

// RemoveSubstitution cancels cover and returns the day's board.
func (s *Service) RemoveSubstitution(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (SubstitutionDay, error) {
	var out SubstitutionDay
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		su, err := q.TtGetSubstitution(ctx, sqlc.TtGetSubstitutionParams{TenantID: p.TenantID, ID: id})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(su.BranchID)) {
			return errSub
		}
		if err != nil {
			return err
		}
		if err := q.TtDeleteSubstitution(ctx, sqlc.TtDeleteSubstitutionParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.substitutionDay(ctx, tx, q, p, su.BranchID, su.Date.Time); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "timetable.substitution.delete", "substitution", id, &su.BranchID, su, nil, m)
	})
	return out, err
}

// ── Lookups ─────────────────────────────────────────────────────────────

// Lookups are the pickers the timetable screens need, under timetable permissions (teachers can't list staff).
type Lookups struct {
	Sections    []sqlc.TtLookupSectionsRow    `json:"sections"`
	Staff       []sqlc.TtLookupStaffRow       `json:"staff"`
	Rooms       []sqlc.TtLookupRoomsRow       `json:"rooms"`
	Assignments []sqlc.TtLookupAssignmentsRow `json:"assignments"`
}

// Lookups returns a branch's sections (for a year), staff, rooms and teacher assignments.
func (s *Service) Lookups(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID) (Lookups, error) {
	if !p.CanAccessBranch(branchID) {
		return Lookups{}, errBranchScope
	}
	var out Lookups
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		if out.Sections, err = q.TtLookupSections(ctx, sqlc.TtLookupSectionsParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID}); err != nil {
			return err
		}
		if out.Staff, err = q.TtLookupStaff(ctx, sqlc.TtLookupStaffParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID}); err != nil {
			return err
		}
		if out.Rooms, err = q.TtLookupRooms(ctx, sqlc.TtLookupRoomsParams{TenantID: p.TenantID, BranchID: branchID}); err != nil {
			return err
		}
		out.Assignments, err = q.TtLookupAssignments(ctx, sqlc.TtLookupAssignmentsParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		return err
	})
	return out, err
}
