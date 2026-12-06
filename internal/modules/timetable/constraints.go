package timetable

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Teacher constraints (5.12, D088) ───────────────────────────────────

// Unavailable is a period a teacher can't teach.
type Unavailable struct {
	Weekday    int16     `json:"weekday"`
	PeriodID   uuid.UUID `json:"period_id"`
	PeriodName string    `json:"period_name"`
	StartTime  string    `json:"start_time"`
	EndTime    string    `json:"end_time"`
}

// TeacherConstraint is a teacher's limits with their current week (published timetables, this year).
type TeacherConstraint struct {
	EmployeeID       uuid.UUID     `json:"employee_id"`
	FullName         string        `json:"full_name"`
	EmployeeCode     string        `json:"employee_code"`
	Teaches          bool          `json:"teaches"`
	MaxPeriodsPerDay *int16        `json:"max_periods_per_day"`
	Note             *string       `json:"note"`
	Unavailable      []Unavailable `json:"unavailable"`
	// Load is lessons per weekday, index 0 = Sunday.
	Load [7]int32 `json:"load"`
}

// ConstraintInput is PUT /timetable/teacher-constraints/{employee_id}.
type ConstraintInput struct {
	AcademicYearID   uuid.UUID
	MaxPeriodsPerDay *int16
	Note             *string
	Unavailable      []struct {
		Weekday  int16
		PeriodID uuid.UUID
	}
}

// TeacherConstraints lists a branch's staff with their limits for an academic year.
func (s *Service) TeacherConstraints(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID) ([]TeacherConstraint, error) {
	if !p.CanAccessBranch(branchID) {
		return nil, errBranchScope
	}
	var out []TeacherConstraint
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		staff, err := q.TtLookupStaff(ctx, sqlc.TtLookupStaffParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(staff))
		out = make([]TeacherConstraint, len(staff))
		idx := map[uuid.UUID]int{}
		for i, st := range staff {
			ids[i] = st.ID
			idx[st.ID] = i
			out[i] = TeacherConstraint{EmployeeID: st.ID, FullName: st.FullName, EmployeeCode: st.EmployeeCode,
				Teaches: st.Teaches, Unavailable: []Unavailable{}}
		}
		cons, err := q.TtConstraints(ctx, sqlc.TtConstraintsParams{TenantID: p.TenantID, EmployeeIds: ids})
		if err != nil {
			return err
		}
		for _, c := range cons {
			out[idx[c.EmployeeID]].MaxPeriodsPerDay, out[idx[c.EmployeeID]].Note = c.MaxPeriodsPerDay, c.Note
		}
		yearPeriods, err := s.yearPeriods(ctx, q, p.TenantID, branchID, yearID)
		if err != nil {
			return err
		}
		un, err := q.TtUnavailable(ctx, sqlc.TtUnavailableParams{TenantID: p.TenantID, EmployeeIds: ids})
		if err != nil {
			return err
		}
		for _, u := range un {
			if _, ok := yearPeriods[u.PeriodID]; ok {
				i := idx[u.EmployeeID]
				out[i].Unavailable = append(out[i].Unavailable, Unavailable{Weekday: u.Weekday, PeriodID: u.PeriodID,
					PeriodName: u.PeriodName, StartTime: u.StartTime, EndTime: u.EndTime})
			}
		}
		load, err := q.TtYearLoad(ctx, sqlc.TtYearLoadParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		for _, l := range load {
			if i, ok := idx[*l.EmployeeID]; ok && l.Weekday >= 0 && l.Weekday < 7 {
				out[i].Load[l.Weekday] = l.Lessons
			}
		}
		return nil
	})
	return out, err
}

type yearPeriod struct {
	isBreak  bool
	weekdays []int16
}

// yearPeriods maps every period of a branch's bell schedules for a year.
func (s *Service) yearPeriods(ctx context.Context, q *sqlc.Queries, tenantID, branchID, yearID uuid.UUID) (map[uuid.UUID]yearPeriod, error) {
	scheds, err := s.schedules(ctx, q, tenantID, branchID, yearID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]yearPeriod{}
	for _, sc := range scheds {
		for _, pr := range sc.Periods {
			out[pr.ID] = yearPeriod{isBreak: pr.IsBreak, weekdays: sc.Weekdays}
		}
	}
	return out, nil
}

// SetTeacherConstraint replaces a teacher's limit, note and unavailable periods for one academic year.
func (s *Service) SetTeacherConstraint(ctx context.Context, p *auth.Principal, employeeID uuid.UUID, in ConstraintInput, m audit.Meta) (TeacherConstraint, error) {
	var branchID uuid.UUID
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		emp, err := q.TtBranchEmployee(ctx, sqlc.TtBranchEmployeeParams{TenantID: p.TenantID, ID: employeeID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(emp.BranchID)) {
			return apperr.NotFound("Staff member")
		}
		if err != nil {
			return err
		}
		branchID = emp.BranchID
		if _, err := q.TtYear(ctx, sqlc.TtYearParams{TenantID: p.TenantID, ID: in.AcademicYearID}); err != nil {
			if database.IsNoRows(err) {
				return apperr.Validation([]apperr.FieldError{fe("academic_year_id", "invalid", "Pick an academic year.")})
			}
			return err
		}
		var errs []apperr.FieldError
		if in.MaxPeriodsPerDay != nil && (*in.MaxPeriodsPerDay < 1 || *in.MaxPeriodsPerDay > maxPeriods) {
			errs = append(errs, fe("max_periods_per_day", "range", fmt.Sprintf("Between 1 and %d periods.", maxPeriods)))
		}
		if in.Note != nil {
			n := strings.TrimSpace(*in.Note)
			if len([]rune(n)) > 200 {
				errs = append(errs, fe("note", "max", "Keep the note under 200 characters."))
			}
			if n == "" {
				in.Note = nil
			} else {
				in.Note = &n
			}
		}
		periods, err := s.yearPeriods(ctx, q, p.TenantID, emp.BranchID, in.AcademicYearID)
		if err != nil {
			return err
		}
		arg := sqlc.TtInsertUnavailableParams{TenantID: p.TenantID, EmployeeID: employeeID}
		seen := map[[2]any]bool{}
		for i, u := range in.Unavailable {
			f := "unavailable." + strconv.Itoa(i)
			pr, ok := periods[u.PeriodID]
			switch {
			case !ok || !slices.Contains(pr.weekdays, u.Weekday):
				errs = append(errs, fe(f, "invalid", "This period isn't in the branch's bell schedule for that day."))
				continue
			case pr.isBreak:
				errs = append(errs, fe(f, "break", "Breaks aren't teaching periods."))
				continue
			}
			k := [2]any{u.Weekday, u.PeriodID}
			if seen[k] {
				continue
			}
			seen[k] = true
			arg.Ids = append(arg.Ids, uuid.Must(uuid.NewV7()))
			arg.Weekdays = append(arg.Weekdays, u.Weekday)
			arg.PeriodIds = append(arg.PeriodIds, u.PeriodID)
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := q.TtUpsertConstraint(ctx, sqlc.TtUpsertConstraintParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			EmployeeID: employeeID, MaxPeriodsPerDay: in.MaxPeriodsPerDay, Note: in.Note, UpdatedBy: &p.UserID}); err != nil {
			return err
		}
		if err := q.TtDeleteUnavailable(ctx, sqlc.TtDeleteUnavailableParams{TenantID: p.TenantID, EmployeeID: employeeID,
			AcademicYearID: in.AcademicYearID}); err != nil {
			return err
		}
		if len(arg.Ids) > 0 {
			if err := q.TtInsertUnavailable(ctx, arg); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "timetable.constraint.set", "employee", employeeID, &emp.BranchID, nil,
			map[string]any{"max_periods_per_day": in.MaxPeriodsPerDay, "unavailable": len(arg.Ids)}, m)
	})
	if err != nil {
		return TeacherConstraint{}, err
	}
	all, err := s.TeacherConstraints(ctx, p, branchID, in.AcademicYearID)
	if err != nil {
		return TeacherConstraint{}, err
	}
	for _, c := range all {
		if c.EmployeeID == employeeID {
			return c, nil
		}
	}
	return TeacherConstraint{}, apperr.NotFound("Staff member")
}

// ── Constraint clashes ────────────────────────────────────────────────

var weekdayNames = [7]string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

// constraintConflicts finds lessons that break a teacher's limits: over their maximum periods on a day (counting
// other sections' published lessons) or in a period they can't teach.
func (s *Service) constraintConflicts(ctx context.Context, q *sqlc.Queries, tenantID, sectionID uuid.UUID, slots []Slot) ([]Conflict, error) {
	var ids []uuid.UUID
	for _, sl := range slots {
		if sl.EmployeeID != nil && !slices.Contains(ids, *sl.EmployeeID) {
			ids = append(ids, *sl.EmployeeID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	cons, err := q.TtConstraints(ctx, sqlc.TtConstraintsParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return nil, err
	}
	un, err := q.TtUnavailable(ctx, sqlc.TtUnavailableParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return nil, err
	}
	if len(cons) == 0 && len(un) == 0 {
		return nil, nil
	}
	maxOf := map[uuid.UUID]int{}
	for _, c := range cons {
		if c.MaxPeriodsPerDay != nil {
			maxOf[c.EmployeeID] = int(*c.MaxPeriodsPerDay)
		}
	}
	load := map[uuid.UUID]map[int16]int{}
	if len(maxOf) > 0 {
		busy, err := q.TtBusySlots(ctx, sqlc.TtBusySlotsParams{TenantID: tenantID, SectionID: sectionID, EmployeeIds: ids})
		if err != nil {
			return nil, err
		}
		for _, b := range busy {
			if b.EmployeeID == nil {
				continue
			}
			if load[*b.EmployeeID] == nil {
				load[*b.EmployeeID] = map[int16]int{}
			}
			load[*b.EmployeeID][b.Weekday]++
		}
		for _, sl := range slots {
			if sl.EmployeeID != nil {
				if load[*sl.EmployeeID] == nil {
					load[*sl.EmployeeID] = map[int16]int{}
				}
				load[*sl.EmployeeID][sl.Weekday]++
			}
		}
	}
	var out []Conflict
	for _, sl := range slots {
		if sl.EmployeeID == nil {
			continue
		}
		e := *sl.EmployeeID
		if m, ok := maxOf[e]; ok && load[e][sl.Weekday] > m {
			out = append(out, Conflict{Weekday: sl.Weekday, PeriodID: sl.PeriodID, Kind: "max_periods",
				Detail: fmt.Sprintf("%s would teach %d periods on %s (limit %d).", sl.EmployeeName, load[e][sl.Weekday],
					weekdayNames[sl.Weekday], m)})
		}
		for _, u := range un {
			if u.EmployeeID == e && u.Weekday == sl.Weekday && overlaps(u.StartTime, u.EndTime, sl.StartTime, sl.EndTime) {
				out = append(out, Conflict{Weekday: sl.Weekday, PeriodID: sl.PeriodID, Kind: "unavailable",
					Detail: fmt.Sprintf("%s can't teach in %s on %s.", sl.EmployeeName, u.PeriodName, weekdayNames[sl.Weekday])})
				break
			}
		}
	}
	return out, nil
}

// ── Generation ───────────────────────────────────────────────────────

// GenerateInput is POST /timetable/sections/{id}/generate.
type GenerateInput struct {
	// Mode "fill" keeps the current lessons and adds what's missing; "replace" starts from an empty week.
	Mode string
}

// Unplaced is a subject the generator couldn't fit in full.
type Unplaced struct {
	SubjectID   uuid.UUID `json:"subject_id"`
	SubjectName string    `json:"subject_name"`
	Missing     int       `json:"missing"`
	Reason      string    `json:"reason"`
}

// GenerateResult is the section after generation, with what didn't fit.
type GenerateResult struct {
	Timetable  SectionTimetable `json:"timetable"`
	Placed     int              `json:"placed"`
	Unplaced   []Unplaced       `json:"unplaced"`
	NoTeacher  []string         `json:"no_teacher"`
	NoTargets  bool             `json:"no_targets"`
	DurationMS int64            `json:"duration_ms"`
}

const generateBudget = 200_000

// Generate fills the section's draft from the class's weekly periods per subject and its teacher assignments,
// around other sections' published timetables and teachers' limits. It saves the draft (never publishes).
func (s *Service) Generate(ctx context.Context, p *auth.Principal, sectionID uuid.UUID, in GenerateInput, m audit.Meta) (GenerateResult, error) {
	if in.Mode == "" {
		in.Mode = "fill"
	}
	if in.Mode != "fill" && in.Mode != "replace" {
		return GenerateResult{}, apperr.Validation([]apperr.FieldError{fe("mode", "oneof", "Use fill or replace.")})
	}
	started := s.clock.Now()
	var res GenerateResult
	var slots []SlotInput
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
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
		if len(cur.Schedules) == 0 {
			return apperr.Rule("no_bell_schedule", "Set up a bell schedule for this branch and year first.")
		}
		var kept []Slot
		if in.Mode == "fill" {
			if cur.Draft != nil {
				kept = cur.Draft.Slots
			} else if cur.Published != nil {
				kept = cur.Published.Slots
			}
		}
		gin, subjects, err := s.genInput(ctx, q, p.TenantID, sec, cur, kept)
		if err != nil {
			return err
		}
		if len(subjects) == 0 {
			res.NoTargets = true
		}
		placed, missing := generate(gin, generateBudget)
		res.Placed = len(placed)
		res.Unplaced = []Unplaced{}
		res.NoTeacher = []string{}
		for _, sub := range subjects {
			if sub.Teacher == nil && sub.Need > 0 {
				res.NoTeacher = append(res.NoTeacher, sub.Name)
			}
			if n := missing[sub.ID]; n > 0 {
				reason := "Not enough free periods left in the week."
				if sub.Teacher != nil {
					reason = "No free period fits the teacher's other classes and limits."
				}
				res.Unplaced = append(res.Unplaced, Unplaced{SubjectID: sub.ID, SubjectName: sub.Name, Missing: n, Reason: reason})
			}
		}
		room, err := q.TtSectionRoom(ctx, sqlc.TtSectionRoomParams{TenantID: p.TenantID, ID: sec.ID})
		if err != nil {
			return err
		}
		for _, k := range kept {
			slots = append(slots, SlotInput{Weekday: int(k.Weekday), PeriodID: k.PeriodID, SubjectID: k.SubjectID,
				EmployeeID: k.EmployeeID, RoomID: k.RoomID})
		}
		for _, pl := range placed {
			sid := pl.Subject
			slots = append(slots, SlotInput{Weekday: int(pl.Cell.Day), PeriodID: pl.Cell.PeriodID, SubjectID: &sid,
				EmployeeID: pl.Teacher, RoomID: room})
		}
		return nil
	})
	if err != nil {
		return GenerateResult{}, err
	}
	if res.Timetable, err = s.SaveDraft(ctx, p, sectionID, slots, m); err != nil {
		return GenerateResult{}, err
	}
	res.DurationMS = s.clock.Now().Sub(started).Milliseconds()
	return res, nil
}

// genInput gathers the generator's view of a section: free cells, subjects still short, and what's taken elsewhere.
func (s *Service) genInput(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, sec sqlc.TtSectionRow,
	cur SectionTimetable, kept []Slot) (genInput, []genSubject, error) {
	in := genInput{TeacherBusy: map[uuid.UUID][]genBusy{}, TeacherLoad: map[uuid.UUID]map[int16]int{},
		TeacherMax: map[uuid.UUID]int{}, Taken: map[int16]map[int]uuid.UUID{}}
	type cellKey struct {
		day    int16
		period uuid.UUID
	}
	index := map[cellKey]int{}
	occupied := map[cellKey]bool{}
	for _, k := range kept {
		occupied[cellKey{k.Weekday, k.PeriodID}] = true
	}
	for _, sc := range cur.Schedules {
		in.Days += len(sc.Weekdays)
		for _, d := range sc.Weekdays {
			i := 0
			for _, pr := range sc.Periods {
				if pr.IsBreak {
					continue
				}
				index[cellKey{d, pr.ID}] = i
				if !occupied[cellKey{d, pr.ID}] {
					in.Cells = append(in.Cells, genCell{Day: d, PeriodID: pr.ID, Start: pr.StartTime, End: pr.EndTime, Index: i})
				}
				i++
			}
		}
	}
	// Subjects with a weekly target, minus what the kept lessons already give them.
	assign, err := q.TtSectionAssignments(ctx, sqlc.TtSectionAssignmentsParams{TenantID: tenantID, SectionID: sec.ID})
	if err != nil {
		return in, nil, err
	}
	teacherOf := map[uuid.UUID]*uuid.UUID{}
	for _, a := range assign {
		if _, ok := teacherOf[a.SubjectID]; !ok {
			e := a.EmployeeID
			teacherOf[a.SubjectID] = &e
		}
	}
	var subjects []genSubject
	for _, l := range cur.SubjectLoad {
		if l.PeriodsPerWeek == nil || *l.PeriodsPerWeek == 0 {
			continue
		}
		sub := genSubject{ID: l.SubjectID, Name: l.SubjectName, Teacher: teacherOf[l.SubjectID], Already: map[int16]int{}}
		have := 0
		for _, k := range kept {
			if k.SubjectID != nil && *k.SubjectID == l.SubjectID {
				have++
				sub.Already[k.Weekday]++
			}
		}
		sub.Need = max(int(*l.PeriodsPerWeek)-have, 0)
		subjects = append(subjects, sub)
	}
	for _, k := range kept {
		if in.Taken[k.Weekday] == nil {
			in.Taken[k.Weekday] = map[int]uuid.UUID{}
		}
		if k.SubjectID != nil {
			in.Taken[k.Weekday][index[cellKey{k.Weekday, k.PeriodID}]] = *k.SubjectID
		}
	}
	in.Subjects = subjects
	// Teachers: lessons elsewhere, limits and unavailable periods.
	var ids []uuid.UUID
	for _, sub := range subjects {
		if sub.Teacher != nil && !slices.Contains(ids, *sub.Teacher) {
			ids = append(ids, *sub.Teacher)
		}
	}
	room, err := q.TtSectionRoom(ctx, sqlc.TtSectionRoomParams{TenantID: tenantID, ID: sec.ID})
	if err != nil {
		return in, nil, err
	}
	busy, err := q.TtBusySlots(ctx, sqlc.TtBusySlotsParams{TenantID: tenantID, SectionID: sec.ID, EmployeeIds: ids, RoomID: room})
	if err != nil {
		return in, nil, err
	}
	for _, b := range busy {
		gb := genBusy{Day: b.Weekday, Start: b.StartTime, End: b.EndTime}
		if b.EmployeeID != nil && slices.Contains(ids, *b.EmployeeID) {
			in.TeacherBusy[*b.EmployeeID] = append(in.TeacherBusy[*b.EmployeeID], gb)
			if in.TeacherLoad[*b.EmployeeID] == nil {
				in.TeacherLoad[*b.EmployeeID] = map[int16]int{}
			}
			in.TeacherLoad[*b.EmployeeID][b.Weekday]++
		}
		if room != nil && b.RoomID != nil && *b.RoomID == *room {
			in.RoomBusy = append(in.RoomBusy, gb)
		}
	}
	for _, k := range kept {
		if k.EmployeeID != nil {
			if in.TeacherLoad[*k.EmployeeID] == nil {
				in.TeacherLoad[*k.EmployeeID] = map[int16]int{}
			}
			in.TeacherLoad[*k.EmployeeID][k.Weekday]++
			// A teacher of a kept lesson is busy then too (matters if they teach another subject here).
			in.TeacherBusy[*k.EmployeeID] = append(in.TeacherBusy[*k.EmployeeID], genBusy{Day: k.Weekday, Start: k.StartTime, End: k.EndTime})
		}
	}
	cons, err := q.TtConstraints(ctx, sqlc.TtConstraintsParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return in, nil, err
	}
	for _, c := range cons {
		if c.MaxPeriodsPerDay != nil {
			in.TeacherMax[c.EmployeeID] = int(*c.MaxPeriodsPerDay)
		}
	}
	un, err := q.TtUnavailable(ctx, sqlc.TtUnavailableParams{TenantID: tenantID, EmployeeIds: ids})
	if err != nil {
		return in, nil, err
	}
	for _, u := range un {
		in.TeacherBusy[u.EmployeeID] = append(in.TeacherBusy[u.EmployeeID], genBusy{Day: u.Weekday, Start: u.StartTime, End: u.EndTime})
	}
	return in, subjects, nil
}
