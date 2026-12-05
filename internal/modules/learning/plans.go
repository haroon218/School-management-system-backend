package learning

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// ── Rights ──

func seesAllPlans(p *auth.Principal) bool { return p.Can(permPlanView) || p.Can(permPlanManage) }

// mayEditSyllabus: managers edit any syllabus; teachers those of a class subject they teach in some section.
func mayEditSyllabus(ctx context.Context, q *sqlc.Queries, p *auth.Principal, classID, subjectID uuid.UUID) (bool, error) {
	if p.Can(permPlanManage) {
		return true, nil
	}
	if !p.Can(permPlanAssign) {
		return false, nil
	}
	return q.LnTeachesClass(ctx, sqlc.LnTeachesClassParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID, UserID: &p.UserID})
}

// mayEditPlan: managers edit any lesson plan; teachers those of a section subject they teach, or that they wrote.
func mayEditPlan(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sectionID, subjectID uuid.UUID, createdBy *uuid.UUID) (bool, error) {
	if p.Can(permPlanManage) {
		return true, nil
	}
	if !p.Can(permPlanAssign) {
		return false, nil
	}
	if createdBy != nil && *createdBy == p.UserID {
		return true, nil
	}
	return q.LnTeaches(ctx, sqlc.LnTeachesParams{TenantID: p.TenantID, SectionID: sectionID, SubjectID: subjectID, UserID: &p.UserID})
}

func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) time.Time {
	now := s.clock.Now().In(s.zone(ctx, q, tenantID))
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func pgDate(t time.Time) pgtype.Date { return pgtype.Date{Time: t, Valid: true} }

func optInt16(v *int) *int16 {
	if v == nil {
		return nil
	}
	x := int16(*v) //nolint:gosec // validated ≤ 500
	return &x
}

func optUUID(s *string) *uuid.UUID {
	if s == nil || *s == "" {
		return nil
	}
	id := uuid.MustParse(*s)
	return &id
}

// PlanTargets lists the section subjects of active years the caller may plan lessons for.
func (s *Service) PlanTargets(ctx context.Context, p *auth.Principal) ([]Target, error) {
	arg := sqlc.LnContentTargetsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs}
	if !p.Can(permPlanManage) {
		arg.UserID = &p.UserID
	}
	out := []Target{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnContentTargets(ctx, arg)
		for _, r := range rows {
			out = append(out, Target(r))
		}
		return err
	})
	return out, err
}

// ── Syllabus ──

// SyllabusQuery picks a class subject (in its active year unless a year is given) and optionally a section.
type SyllabusQuery struct {
	ClassID, SubjectID uuid.UUID
	SectionID, YearID  *uuid.UUID
}

func (s *Service) classYear(ctx context.Context, q *sqlc.Queries, p *auth.Principal, classID, subjectID uuid.UUID, yearID *uuid.UUID) (sqlc.LnClassYearRow, error) {
	c, err := q.LnClassYear(ctx, sqlc.LnClassYearParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID, AcademicYearID: yearID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(c.BranchID) {
		return c, apperr.NotFound("Class subject")
	}
	return c, err
}

func (s *Service) syllabus(ctx context.Context, q *sqlc.Queries, p *auth.Principal, f SyllabusQuery) (Syllabus, error) {
	if f.SectionID != nil {
		sec, err := q.LnSection(ctx, sqlc.LnSectionParams{TenantID: p.TenantID, ID: *f.SectionID})
		if database.IsNoRows(err) || err == nil && sec.ClassID != f.ClassID {
			return Syllabus{}, apperr.NotFound("Section")
		}
		if err != nil {
			return Syllabus{}, err
		}
		f.YearID = &sec.AcademicYearID
	}
	c, err := s.classYear(ctx, q, p, f.ClassID, f.SubjectID, f.YearID)
	if err != nil {
		return Syllabus{}, err
	}
	edit, err := mayEditSyllabus(ctx, q, p, f.ClassID, f.SubjectID)
	if err != nil {
		return Syllabus{}, err
	}
	if !edit && !seesAllPlans(p) {
		return Syllabus{}, apperr.NotFound("Class subject")
	}
	rows, err := q.LnUnits(ctx, sqlc.LnUnitsParams{TenantID: p.TenantID, ClassID: f.ClassID, SubjectID: f.SubjectID,
		AcademicYearID: c.AcademicYearID, SectionID: f.SectionID})
	if err != nil {
		return Syllabus{}, err
	}
	urows := make([]unitRow, len(rows))
	for i, r := range rows {
		urows[i] = unitRow(r)
	}
	out := Syllabus{ClassID: f.ClassID, ClassName: c.Name, SubjectID: f.SubjectID, SubjectName: c.SubjectName,
		AcademicYearID: c.AcademicYearID, SectionID: f.SectionID, Editable: edit && c.YearStatus != "closed"}
	out.Units, out.TopicCount, out.CoveredCount, out.PlannedPeriods, out.DonePeriods = buildSyllabus(urows, f.SectionID != nil)
	if f.SectionID == nil {
		out.DonePeriods = 0
	}
	out.Percent = percent(out.CoveredCount, out.TopicCount)
	return out, nil
}

// Syllabus returns a class subject's units and topics, with a section's coverage when one is given.
func (s *Service) Syllabus(ctx context.Context, p *auth.Principal, f SyllabusQuery) (Syllabus, error) {
	var out Syllabus
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.syllabus(ctx, q, p, f)
		return err
	})
	return out, err
}

// editableUnit loads a unit the caller may change in an open year.
func (s *Service) editableUnit(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LnUnitRow, error) {
	u, err := q.LnUnit(ctx, sqlc.LnUnitParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(u.BranchID) {
		return u, errUnit
	}
	if err != nil {
		return u, err
	}
	ok, err := mayEditSyllabus(ctx, q, p, u.ClassID, u.SubjectID)
	if err != nil {
		return u, err
	}
	if !ok {
		if seesAllPlans(p) {
			return u, errNotYourPlan
		}
		return u, errUnit
	}
	if u.YearStatus == "closed" {
		return u, errYearClosed
	}
	return u, nil
}

// CreateUnit adds a unit (or, with parent_id, a topic under a unit) at the end of the active year's syllabus.
func (s *Service) CreateUnit(ctx context.Context, p *auth.Principal, in unitRequest, m audit.Meta) (SyllabusUnit, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return SyllabusUnit{}, fieldErr("title", "required", "Enter a title.")
	}
	classID, subjectID, parentID := uuid.MustParse(in.ClassID), uuid.MustParse(in.SubjectID), optUUID(in.ParentID)
	var out SyllabusUnit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.classYear(ctx, q, p, classID, subjectID, nil)
		if err != nil {
			return err
		}
		ok, err := mayEditSyllabus(ctx, q, p, classID, subjectID)
		if err != nil {
			return err
		}
		if !ok {
			return errNotYourPlan
		}
		if parentID != nil {
			parent, err := q.LnUnit(ctx, sqlc.LnUnitParams{TenantID: p.TenantID, ID: *parentID})
			if database.IsNoRows(err) || err == nil && (parent.ClassID != classID || parent.SubjectID != subjectID ||
				parent.AcademicYearID != c.AcademicYearID) {
				return fieldErr("parent_id", "not_found", "Choose a unit of this syllabus.")
			}
			if err != nil {
				return err
			}
			if parent.ParentID != nil {
				return errUnitDepth
			}
		}
		sort, err := q.LnNextUnitSort(ctx, sqlc.LnNextUnitSortParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID,
			AcademicYearID: c.AcademicYearID, ParentID: parentID})
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LnInsertUnit(ctx, sqlc.LnInsertUnitParams{ID: id, TenantID: p.TenantID, BranchID: c.BranchID,
			AcademicYearID: c.AcademicYearID, ClassID: classID, SubjectID: subjectID, ParentID: parentID, Title: title,
			Sort: sort, PlannedPeriods: optInt16(in.PlannedPeriods), CreatedBy: &p.UserID}); err != nil {
			return err
		}
		out = SyllabusUnit{ID: id, ParentID: parentID, Title: title, Sort: int(sort), PlannedPeriods: in.PlannedPeriods, Topics: []SyllabusUnit{}}
		return s.contentAudit(ctx, tx, p, "syllabus_unit", "learning.syllabus.create", id, &c.BranchID, nil, out, m)
	})
	return out, err
}

// UpdateUnit renames a unit or changes its planned periods.
func (s *Service) UpdateUnit(ctx context.Context, p *auth.Principal, id uuid.UUID, in unitUpdateRequest, m audit.Meta) (SyllabusUnit, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return SyllabusUnit{}, fieldErr("title", "required", "Enter a title.")
	}
	var out SyllabusUnit
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		u, err := s.editableUnit(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.LnUpdateUnit(ctx, sqlc.LnUpdateUnitParams{TenantID: p.TenantID, ID: id, Title: title,
			PlannedPeriods: optInt16(in.PlannedPeriods)}); err != nil {
			return err
		}
		out = SyllabusUnit{ID: id, ParentID: u.ParentID, Title: title, Sort: int(u.Sort), PlannedPeriods: in.PlannedPeriods, Topics: []SyllabusUnit{}}
		before := map[string]any{"title": u.Title, "planned_periods": u.PlannedPeriods}
		return s.contentAudit(ctx, tx, p, "syllabus_unit", "learning.syllabus.update", id, &u.BranchID, before, out, m)
	})
	return out, err
}

// DeleteUnit removes a unit with its topics, unless lesson plans point at them.
func (s *Service) DeleteUnit(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		u, err := s.editableUnit(ctx, q, p, id)
		if err != nil {
			return err
		}
		used, err := q.LnUnitUsed(ctx, sqlc.LnUnitUsedParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if used {
			return errUnitInUse
		}
		if err := q.LnDeleteUnit(ctx, sqlc.LnDeleteUnitParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "syllabus_unit", "learning.syllabus.delete", id, &u.BranchID,
			map[string]any{"title": u.Title, "parent_id": u.ParentID}, nil, m)
	})
}

// OrderUnits puts the units of a syllabus (or the topics of one unit) in the given order.
func (s *Service) OrderUnits(ctx context.Context, p *auth.Principal, in orderRequest, m audit.Meta) (Syllabus, error) {
	classID, subjectID, parentID := uuid.MustParse(in.ClassID), uuid.MustParse(in.SubjectID), optUUID(in.ParentID)
	ids := make([]uuid.UUID, len(in.IDs))
	for i, v := range in.IDs {
		ids[i] = uuid.MustParse(v)
	}
	var out Syllabus
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.classYear(ctx, q, p, classID, subjectID, nil)
		if err != nil {
			return err
		}
		ok, err := mayEditSyllabus(ctx, q, p, classID, subjectID)
		if err != nil {
			return err
		}
		if !ok {
			return errNotYourPlan
		}
		current, err := q.LnSiblingUnits(ctx, sqlc.LnSiblingUnitsParams{TenantID: p.TenantID, ClassID: classID,
			SubjectID: subjectID, AcademicYearID: c.AcademicYearID, ParentID: parentID})
		if err != nil {
			return err
		}
		if !sameIDs(current, ids) {
			return fieldErr("ids", "mismatch", "List every unit at this level exactly once.")
		}
		for i, id := range ids {
			if err := q.LnSetUnitSort(ctx, sqlc.LnSetUnitSortParams{TenantID: p.TenantID, ID: id, Sort: int16(i)}); err != nil { //nolint:gosec // ≤ 200
				return err
			}
		}
		if out, err = s.syllabus(ctx, q, p, SyllabusQuery{ClassID: classID, SubjectID: subjectID}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "learning.syllabus.reorder",
			EntityType: "syllabus", EntityID: &classID, BranchID: &c.BranchID, After: map[string]any{"subject_id": subjectID,
				"parent_id": parentID, "ids": ids}}, m)
	})
	return out, err
}

// CopySyllabus copies the newest earlier year's syllabus of the class subject into its empty active-year syllabus.
func (s *Service) CopySyllabus(ctx context.Context, p *auth.Principal, in copyRequest, m audit.Meta) (Syllabus, error) {
	classID, subjectID := uuid.MustParse(in.ClassID), uuid.MustParse(in.SubjectID)
	var out Syllabus
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.classYear(ctx, q, p, classID, subjectID, nil)
		if err != nil {
			return err
		}
		ok, err := mayEditSyllabus(ctx, q, p, classID, subjectID)
		if err != nil {
			return err
		}
		if !ok {
			return errNotYourPlan
		}
		existing, err := q.LnSiblingUnits(ctx, sqlc.LnSiblingUnitsParams{TenantID: p.TenantID, ClassID: classID,
			SubjectID: subjectID, AcademicYearID: c.AcademicYearID})
		if err != nil {
			return err
		}
		if len(existing) > 0 {
			return errSyllabusExists
		}
		from, err := q.LnPreviousYear(ctx, sqlc.LnPreviousYearParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID,
			AcademicYearID: c.AcademicYearID})
		if database.IsNoRows(err) {
			return errNothingToCopy
		}
		if err != nil {
			return err
		}
		rows, err := q.LnCopyUnits(ctx, sqlc.LnCopyUnitsParams{TenantID: p.TenantID, ClassID: classID, SubjectID: subjectID,
			AcademicYearID: from})
		if err != nil {
			return err
		}
		ids := map[uuid.UUID]uuid.UUID{}
		for _, r := range rows { // parents come first
			var parent *uuid.UUID
			if r.ParentID != nil {
				np, ok := ids[*r.ParentID]
				if !ok {
					continue
				}
				parent = &np
			}
			id := uuid.Must(uuid.NewV7())
			ids[r.ID] = id
			if err := q.LnInsertUnit(ctx, sqlc.LnInsertUnitParams{ID: id, TenantID: p.TenantID, BranchID: c.BranchID,
				AcademicYearID: c.AcademicYearID, ClassID: classID, SubjectID: subjectID, ParentID: parent, Title: r.Title,
				Sort: r.Sort, PlannedPeriods: r.PlannedPeriods, CreatedBy: &p.UserID}); err != nil {
				return err
			}
		}
		if out, err = s.syllabus(ctx, q, p, SyllabusQuery{ClassID: classID, SubjectID: subjectID}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "learning.syllabus.copy",
			EntityType: "syllabus", EntityID: &classID, BranchID: &c.BranchID, After: map[string]any{"subject_id": subjectID,
				"from_year_id": from, "units": len(ids)}}, m)
	})
	return out, err
}

// Coverage lists syllabus coverage per section subject of active years. Teachers without view see their own.
func (s *Service) Coverage(ctx context.Context, p *auth.Principal, classID, sectionID, subjectID *uuid.UUID) ([]Coverage, error) {
	arg := sqlc.LnCoverageParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, ClassID: classID, SectionID: sectionID, SubjectID: subjectID}
	if !seesAllPlans(p) {
		arg.UserID = &p.UserID
	}
	out := []Coverage{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg.Today = pgDate(s.today(ctx, q, p.TenantID))
		rows, err := q.LnCoverage(ctx, arg)
		for _, r := range rows {
			c := Coverage{SectionID: r.SectionID, SectionName: r.SectionName, ClassID: r.ClassID, ClassName: r.ClassName,
				BranchID: r.BranchID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Topics: int(r.Topics),
				Covered: int(r.Covered), Percent: percent(int(r.Covered), int(r.Topics)), PlannedPeriods: int(r.PlannedPeriods),
				DonePeriods: int(r.DonePeriods), Overdue: int(r.Overdue), Upcoming: int(r.Upcoming)}
			if r.LastDone != "" {
				v := r.LastDone
				c.LastDone = &v
			}
			out = append(out, c)
		}
		return err
	})
	return out, err
}

// ── Lesson plans ──

// PlanFilter narrows the planner. From/To default to the current week ± 4 weeks.
type PlanFilter struct {
	SectionID, SubjectID *uuid.UUID
	Status               string
	From, To             *time.Time
	Mine                 bool
}

// Plans lists lesson plans in a date range, oldest first (at most 500).
func (s *Service) Plans(ctx context.Context, p *auth.Principal, f PlanFilter) ([]LessonPlanSummary, error) {
	out := []LessonPlanSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		today := s.today(ctx, q, p.TenantID)
		from, to := today.AddDate(0, 0, -7), today.AddDate(0, 0, 28)
		if f.From != nil {
			from = *f.From
		}
		if f.To != nil {
			to = *f.To
		}
		if to.Before(from) {
			return apperr.BadRequest("invalid_range", "to must not be before from.")
		}
		if to.Sub(from) > maxPlanRangeDays*24*time.Hour {
			return errPlanRangeTooBig
		}
		arg := sqlc.LnPlanListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, SectionID: f.SectionID, SubjectID: f.SubjectID,
			DateFrom: pgDate(from), DateTo: pgDate(to)}
		if f.Status != "" {
			arg.Status = &f.Status
		}
		if f.Mine || !seesAllPlans(p) {
			arg.TeacherID = &p.UserID
		}
		rows, err := q.LnPlanList(ctx, arg)
		for _, r := range rows {
			out = append(out, LessonPlanSummary{ID: r.ID, BranchID: r.BranchID, SectionID: r.SectionID, SectionName: r.SectionName,
				ClassName: r.ClassName, SubjectID: r.SubjectID, SubjectName: r.SubjectName, SyllabusUnitID: r.SyllabusUnitID,
				UnitTitle: r.UnitTitle, PlannedDate: Date{r.PlannedDate.Time}, Periods: int(r.Periods), Title: r.Title,
				Status: r.Status, CompletedAt: r.CompletedAt, Overdue: r.Status == PlanPlanned && r.PlannedDate.Time.Before(today)})
		}
		return err
	})
	return out, err
}

func (s *Service) loadPlan(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LnPlanRow, bool, error) {
	r, err := q.LnPlan(ctx, sqlc.LnPlanParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, false, errPlan
	}
	if err != nil {
		return r, false, err
	}
	edit, err := mayEditPlan(ctx, q, p, r.SectionID, r.SubjectID, r.CreatedBy)
	if err != nil {
		return r, false, err
	}
	if !edit && !seesAllPlans(p) {
		return r, false, errPlan
	}
	return r, edit && r.YearStatus != "closed", nil
}

func planView(r sqlc.LnPlanRow, edit bool, today time.Time) LessonPlan {
	return LessonPlan{LessonPlanSummary: LessonPlanSummary{ID: r.ID, BranchID: r.BranchID, SectionID: r.SectionID,
		SectionName: r.SectionName, ClassName: r.ClassName, SubjectID: r.SubjectID, SubjectName: r.SubjectName,
		SyllabusUnitID: r.SyllabusUnitID, UnitTitle: r.UnitTitle, PlannedDate: Date{r.PlannedDate.Time}, Periods: int(r.Periods),
		Title: r.Title, Status: r.Status, CompletedAt: r.CompletedAt,
		Overdue: r.Status == PlanPlanned && r.PlannedDate.Time.Before(today)},
		ClassID: r.ClassID, ParentUnitTitle: r.ParentUnitTitle, Objectives: r.Objectives, Content: r.Content,
		Resources: r.Resources, Reflection: r.Reflection, CreatedByName: r.CreatedByName, CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt, Editable: edit}
}

func (s *Service) reloadPlan(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (LessonPlan, error) {
	r, edit, err := s.loadPlan(ctx, q, p, id)
	if err != nil {
		return LessonPlan{}, err
	}
	return planView(r, edit, s.today(ctx, q, p.TenantID)), nil
}

// Plan returns one lesson plan.
func (s *Service) Plan(ctx context.Context, p *auth.Principal, id uuid.UUID) (LessonPlan, error) {
	var out LessonPlan
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.reloadPlan(ctx, q, p, id)
		return err
	})
	return out, err
}

type parsedPlan struct {
	sectionID, subjectID uuid.UUID
	unitID               *uuid.UUID
	date                 time.Time
	periods              int16
	title                string
	objectives, content  *string
	resources            *string
}

func parsePlan(in planRequest) (parsedPlan, error) {
	x := parsedPlan{sectionID: uuid.MustParse(in.SectionID), subjectID: uuid.MustParse(in.SubjectID), unitID: optUUID(in.SyllabusUnitID),
		periods: 1, title: strings.TrimSpace(in.Title), objectives: trimPtr(in.Objectives), content: trimPtr(in.Content),
		resources: trimPtr(in.Resources)}
	if x.title == "" {
		return x, fieldErr("title", "required", "Enter a title.")
	}
	if in.Periods > 0 {
		x.periods = int16(in.Periods) //nolint:gosec // validated 1..10
	}
	var err error
	if x.date, err = time.Parse(time.DateOnly, in.PlannedDate); err != nil {
		return x, fieldErr("planned_date", "date", "Must be a date (YYYY-MM-DD).")
	}
	return x, nil
}

// planTarget checks the section, subject and unit, and the caller's right to plan there.
func (s *Service) planTarget(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x parsedPlan, createdBy *uuid.UUID) (sqlc.LnSectionRow, error) {
	sec, err := q.LnSection(ctx, sqlc.LnSectionParams{TenantID: p.TenantID, ID: x.sectionID})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(sec.BranchID) {
		return sec, fieldErr("section_id", "not_found", "Choose a section.")
	}
	if err != nil {
		return sec, err
	}
	if sec.YearStatus == "closed" {
		return sec, errYearClosed
	}
	if _, err := q.LnClassSubject(ctx, sqlc.LnClassSubjectParams{TenantID: p.TenantID, ClassID: sec.ClassID,
		AcademicYearID: sec.AcademicYearID, SubjectID: x.subjectID}); database.IsNoRows(err) {
		return sec, fieldErr("subject_id", "not_taught", "This subject isn't taught in the section's class.")
	} else if err != nil {
		return sec, err
	}
	if x.unitID != nil {
		u, err := q.LnUnit(ctx, sqlc.LnUnitParams{TenantID: p.TenantID, ID: *x.unitID})
		if database.IsNoRows(err) || err == nil && (u.ClassID != sec.ClassID || u.SubjectID != x.subjectID ||
			u.AcademicYearID != sec.AcademicYearID) {
			return sec, fieldErr("syllabus_unit_id", "not_found", "Choose a unit of this class subject's syllabus.")
		}
		if err != nil {
			return sec, err
		}
	}
	ok, err := mayEditPlan(ctx, q, p, x.sectionID, x.subjectID, createdBy)
	if err != nil {
		return sec, err
	}
	if !ok {
		return sec, errNotYourPlan
	}
	return sec, nil
}

// CreatePlan plans a lesson.
func (s *Service) CreatePlan(ctx context.Context, p *auth.Principal, in planRequest, m audit.Meta) (LessonPlan, error) {
	x, err := parsePlan(in)
	if err != nil {
		return LessonPlan{}, err
	}
	var out LessonPlan
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.planTarget(ctx, q, p, x, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := q.LnInsertPlan(ctx, sqlc.LnInsertPlanParams{ID: id, TenantID: p.TenantID, BranchID: sec.BranchID,
			AcademicYearID: sec.AcademicYearID, SectionID: x.sectionID, SubjectID: x.subjectID, SyllabusUnitID: x.unitID,
			PlannedDate: pgDate(x.date), Periods: x.periods, Title: x.title, Objectives: x.objectives, Content: x.content,
			Resources: x.resources, CreatedBy: &p.UserID}); err != nil {
			return err
		}
		if out, err = s.reloadPlan(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "lesson_plan", "learning.plan.create", id, &sec.BranchID, nil, out, m)
	})
	return out, err
}

// UpdatePlan edits a lesson plan (any status).
func (s *Service) UpdatePlan(ctx context.Context, p *auth.Principal, id uuid.UUID, in planRequest, m audit.Meta) (LessonPlan, error) {
	x, err := parsePlan(in)
	if err != nil {
		return LessonPlan{}, err
	}
	var out LessonPlan
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadPlan(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			if r.YearStatus == "closed" {
				return errYearClosed
			}
			return errNotYourPlan
		}
		if r.Status == PlanDone && x.date.After(s.today(ctx, q, p.TenantID)) {
			return errFutureLesson
		}
		sec, err := s.planTarget(ctx, q, p, x, r.CreatedBy)
		if err != nil {
			return err
		}
		before := planView(r, edit, time.Time{})
		if err := q.LnUpdatePlan(ctx, sqlc.LnUpdatePlanParams{TenantID: p.TenantID, ID: id, SectionID: x.sectionID,
			SubjectID: x.subjectID, BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID, SyllabusUnitID: x.unitID,
			PlannedDate: pgDate(x.date), Periods: x.periods, Title: x.title, Objectives: x.objectives, Content: x.content,
			Resources: x.resources}); err != nil {
			return err
		}
		if out, err = s.reloadPlan(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "lesson_plan", "learning.plan.update", id, &sec.BranchID, before, out, m)
	})
	return out, err
}

// SetPlanStatus marks a lesson done (on or after its date), skipped, or planned again, with an optional reflection.
func (s *Service) SetPlanStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, in planStatusRequest, m audit.Meta) (LessonPlan, error) {
	var out LessonPlan
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadPlan(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			if r.YearStatus == "closed" {
				return errYearClosed
			}
			return errNotYourPlan
		}
		arg := sqlc.LnSetPlanStatusParams{TenantID: p.TenantID, ID: id, Status: in.Status, Reflection: trimPtr(in.Reflection)}
		if in.Reflection == nil {
			arg.Reflection = r.Reflection
		}
		if in.Status == PlanDone {
			if r.PlannedDate.Time.After(s.today(ctx, q, p.TenantID)) {
				return errFutureLesson
			}
			arg.CompletedAt = r.CompletedAt
			if arg.CompletedAt == nil {
				now := s.clock.Now()
				arg.CompletedAt = &now
			}
		}
		if err := q.LnSetPlanStatus(ctx, arg); err != nil {
			return err
		}
		if out, err = s.reloadPlan(ctx, q, p, id); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "lesson_plan", "learning.plan.status", id, &r.BranchID,
			map[string]any{"status": r.Status}, map[string]any{"status": in.Status, "reflection": arg.Reflection}, m)
	})
	return out, err
}

// DeletePlan removes a lesson plan that isn't marked done.
func (s *Service) DeletePlan(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.loadPlan(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			if r.YearStatus == "closed" {
				return errYearClosed
			}
			return errNotYourPlan
		}
		if r.Status == PlanDone {
			return errPlanDone
		}
		if err := q.LnDeletePlan(ctx, sqlc.LnDeletePlanParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.contentAudit(ctx, tx, p, "lesson_plan", "learning.plan.delete", id, &r.BranchID,
			planView(r, edit, time.Time{}), nil, m)
	})
}
