package exams

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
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
	"github.com/haroon218/school-management-system-backend/internal/core/pdf"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M10 exams (2.3): setup, exams and date sheets, marks entry and moderation.
type Service struct {
	db     *pgxpool.Pool
	clock  clock.Clock
	pdf    pdf.Renderer
	notify Notifier
	dues   Dues            // nil: admit cards are never held
	store  storage.Storage // nil: admit cards print without photos
	appURL string          // the web app, for admit card verification links
}

// ResultNotice tells one student's guardians that a result is published.
type ResultNotice struct {
	StudentID  uuid.UUID
	ExamName   string
	Percentage string
	Grade      string
	Outcome    string
}

// Notifier sends guardian notifications (Communication), adapted in internal/app. ref de-duplicates
// (one notice per published exam or aggregation).
type Notifier interface {
	ResultsPublished(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []ResultNotice) error
	// MarksDue reminds subject teachers of draft mark sheets (E2).
	MarksDue(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []MarksDueNotice) error
	// DateSheetPublished tells guardians a date sheet is out (E3).
	DateSheetPublished(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []DateSheetNotice) error
	// RecheckDecided tells guardians the outcome of a paper recheck they asked for (E9).
	RecheckDecided(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, ref string, notices []RecheckNotice) error
}

var (
	errBranchScope   = apperr.ForbiddenCode("branch_scope", "You can only manage exams in your own branches.")
	errExam          = apperr.NotFound("Exam")
	errPaper         = apperr.NotFound("Paper")
	errSection       = apperr.NotFound("Section")
	errScale         = apperr.NotFound("Grading scale")
	errType          = apperr.NotFound("Assessment type")
	errYear          = apperr.NotFound("Academic year")
	errYearClosed    = apperr.Conflict("academic_year_closed", "This academic year is closed; its exams can't change.")
	errNameTaken     = apperr.Conflict("name_taken", "That name is already in use.")
	errScaleInUse    = apperr.Conflict("scale_in_use", "Exams use this grading scale.")
	errScaleDefault  = apperr.Conflict("scale_default", "Make another scale the default first.")
	errTypeInUse     = apperr.Conflict("type_in_use", "Exams use this assessment type.")
	errExamHasMarks  = apperr.Conflict("exam_has_marks", "Marks have been entered for this exam.")
	errClassMarks    = apperr.Conflict("class_has_marks", "Marks have been entered for a class you removed.")
	errMarksClosed   = apperr.Conflict("marks_closed", "Marks entry isn't open for this exam.")
	errSheetSubmit   = apperr.Conflict("sheet_submitted", "This mark sheet has been submitted; ask an approver to return it.")
	errSheetApproved = apperr.Conflict("sheet_approved", "This mark sheet is approved; return it to draft to change marks.")
	errNotYours      = apperr.ForbiddenCode("not_your_section", "You can only enter marks for the sections and subjects you teach.")
	errDateSheet     = apperr.Conflict("date_sheet_incomplete", "Give every paper a date before scheduling the exam.")
	errNoPapers      = apperr.Conflict("no_papers", "Add papers to the date sheet first.")
)

const (
	permView    = "exams.exam.view"
	permManage  = "exams.exam.manage"
	permSetup   = "exams.setup.manage"
	permEnter   = "exams.marks.enter"
	permApprove = "exams.marks.approve"
)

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

func pgDate(d *time.Time) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: *d, Valid: true}
}

func dateOf(d pgtype.Date) *Date {
	if !d.Valid {
		return nil
	}
	return &Date{d.Time}
}

func nilIfZero(id *uuid.UUID) uuid.UUID {
	if id == nil {
		return uuid.Nil
	}
	return *id
}

// optText reads ” as nil.
func optText(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func dup(err error) bool {
	_, ok := database.IsUniqueViolation(err)
	return ok
}

// ── Setup ───────────────────────────────────────────────────────────────

// Scale is a grading scale with its bands (highest first).
type Scale struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	IsDefault bool      `json:"is_default"`
	InUse     bool      `json:"in_use"`
	Bands     []Band    `json:"bands"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ScaleInput creates or replaces a grading scale.
type ScaleInput struct {
	Name      string
	Type      string
	IsDefault bool
	Bands     []Band
}

// AssessmentType is a kind of exam with an optional default weight in aggregates.
type AssessmentType struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Code          string    `json:"code"`
	DefaultWeight *Score    `json:"default_weight"`
	InUse         bool      `json:"in_use"`
}

// TypeInput creates or replaces an assessment type.
type TypeInput struct {
	Name          string
	Code          string
	DefaultWeight *Score
}

// ensureDefaults seeds a standard grading scale and assessment types the first time a school uses exams (D035).
func (s *Service) ensureDefaults(ctx context.Context, q *sqlc.Queries, p *auth.Principal) error {
	c, err := q.ExSetupCounts(ctx, p.TenantID)
	if err != nil {
		return err
	}
	if c.Scales == 0 {
		id := newID()
		if err := q.ExInsertScale(ctx, sqlc.ExInsertScaleParams{ID: id, TenantID: p.TenantID, Name: "Standard",
			Type: "grade", IsDefault: true, UserID: &p.UserID}); err != nil {
			return err
		}
		if err := s.insertBands(ctx, q, p.TenantID, id, defaultBands()); err != nil {
			return err
		}
	}
	if c.Types == 0 {
		for _, t := range defaultTypes() {
			if err := q.ExInsertAssessmentType(ctx, sqlc.ExInsertAssessmentTypeParams{ID: newID(), TenantID: p.TenantID,
				Name: t.name, Code: t.code, WeightX100: t.weight}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) insertBands(ctx context.Context, q *sqlc.Queries, tenantID, scaleID uuid.UUID, bands []Band) error {
	arg := sqlc.ExInsertBandsParams{TenantID: tenantID, GradingScaleID: scaleID}
	for _, b := range bands {
		arg.Ids = append(arg.Ids, newID())
		arg.MinX100 = append(arg.MinX100, int64(b.Min))
		arg.MaxX100 = append(arg.MaxX100, int64(b.Max))
		arg.Grades = append(arg.Grades, strings.TrimSpace(b.Grade))
		arg.PointX100 = append(arg.PointX100, scoreOr(b.GradePoint, -1))
		arg.Remarks = append(arg.Remarks, strings.TrimSpace(b.Remark))
		arg.IsFail = append(arg.IsFail, b.IsFail)
	}
	return q.ExInsertBands(ctx, arg)
}

func (s *Service) scales(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) ([]Scale, error) {
	rows, err := q.ExScales(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]Scale, len(rows))
	ids := make([]uuid.UUID, len(rows))
	idx := map[uuid.UUID]int{}
	for i, r := range rows {
		out[i] = Scale{ID: r.ID, Name: r.Name, Type: r.Type, IsDefault: r.IsDefault, InUse: r.InUse, Bands: []Band{},
			UpdatedAt: r.UpdatedAt}
		ids[i] = r.ID
		idx[r.ID] = i
	}
	bands, err := q.ExBands(ctx, sqlc.ExBandsParams{TenantID: tenantID, ScaleIds: ids})
	if err != nil {
		return nil, err
	}
	for _, b := range bands {
		i := idx[b.GradingScaleID]
		out[i].Bands = append(out[i].Bands, Band{Min: Score(b.MinX100), Max: Score(b.MaxX100), Grade: b.Grade,
			GradePoint: optScore(b.PointX100), Remark: b.Remark, IsFail: b.IsFail})
	}
	return out, nil
}

func (s *Service) types(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) ([]AssessmentType, error) {
	rows, err := q.ExAssessmentTypes(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	out := make([]AssessmentType, len(rows))
	for i, r := range rows {
		out[i] = AssessmentType{ID: r.ID, Name: r.Name, Code: r.Code, DefaultWeight: optScore(r.WeightX100), InUse: r.InUse}
	}
	return out, nil
}

// Scales lists the school's grading scales (seeding the standard one on first use).
func (s *Service) Scales(ctx context.Context, p *auth.Principal) ([]Scale, error) {
	var out []Scale
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		var err error
		out, err = s.scales(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

// SaveScale creates (id nil) or replaces a grading scale.
func (s *Service) SaveScale(ctx context.Context, p *auth.Principal, id *uuid.UUID, in ScaleInput, m audit.Meta) (Scale, error) {
	in.Name = strings.TrimSpace(in.Name)
	if errs := validateBands(in.Type, in.Bands); errs != nil {
		return Scale{}, apperr.Validation(errs)
	}
	var out Scale
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		sid := newID()
		action := "exams.scale.create"
		if id != nil {
			sid, action = *id, "exams.scale.update"
			list, err := s.scales(ctx, q, p.TenantID)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(list, func(x Scale) bool { return x.ID == sid })
			if i < 0 {
				return errScale
			}
			if list[i].IsDefault && !in.IsDefault {
				return errScaleDefault
			}
		}
		if in.IsDefault {
			if err := q.ExClearDefaultScale(ctx, sqlc.ExClearDefaultScaleParams{TenantID: p.TenantID, KeepID: sid}); err != nil {
				return err
			}
		}
		var err error
		if id == nil {
			err = q.ExInsertScale(ctx, sqlc.ExInsertScaleParams{ID: sid, TenantID: p.TenantID, Name: in.Name, Type: in.Type,
				IsDefault: in.IsDefault, UserID: &p.UserID})
		} else {
			_, err = q.ExUpdateScale(ctx, sqlc.ExUpdateScaleParams{ID: sid, TenantID: p.TenantID, Name: in.Name, Type: in.Type,
				IsDefault: in.IsDefault, UserID: &p.UserID})
		}
		if dup(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := q.ExDeleteBands(ctx, sqlc.ExDeleteBandsParams{TenantID: p.TenantID, GradingScaleID: sid}); err != nil {
			return err
		}
		if err := s.insertBands(ctx, q, p.TenantID, sid, in.Bands); err != nil {
			return err
		}
		list, err := s.scales(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		out = list[slices.IndexFunc(list, func(x Scale) bool { return x.ID == sid })]
		return s.audit(ctx, tx, p, action, "grading_scale", sid, nil, nil, out, m)
	})
	return out, err
}

// DeleteScale removes a grading scale no exam uses.
func (s *Service) DeleteScale(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		list, err := s.scales(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(x Scale) bool { return x.ID == id })
		switch {
		case i < 0:
			return errScale
		case list[i].IsDefault:
			return errScaleDefault
		case list[i].InUse:
			return errScaleInUse
		}
		if _, err := q.ExDeleteScale(ctx, sqlc.ExDeleteScaleParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.scale.delete", "grading_scale", id, nil, list[i], nil, m)
	})
}

// Types lists assessment types (seeding the standard set on first use).
func (s *Service) Types(ctx context.Context, p *auth.Principal) ([]AssessmentType, error) {
	var out []AssessmentType
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		var err error
		out, err = s.types(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

func validateType(in TypeInput) error {
	var errs []apperr.FieldError
	if !slices.Contains(AssessmentCodes, in.Code) {
		errs = append(errs, fe("code", "oneof", "Pick a kind of assessment."))
	}
	if in.DefaultWeight != nil && (*in.DefaultWeight < 0 || *in.DefaultWeight > 10000) {
		errs = append(errs, fe("default_weight", "range", "Weight runs from 0 to 100%."))
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	return nil
}

// SaveType creates (id nil) or updates an assessment type.
func (s *Service) SaveType(ctx context.Context, p *auth.Principal, id *uuid.UUID, in TypeInput, m audit.Meta) (AssessmentType, error) {
	in.Name = strings.TrimSpace(in.Name)
	if err := validateType(in); err != nil {
		return AssessmentType{}, err
	}
	var out AssessmentType
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		tid := newID()
		action := "exams.assessment_type.create"
		var err error
		if id == nil {
			err = q.ExInsertAssessmentType(ctx, sqlc.ExInsertAssessmentTypeParams{ID: tid, TenantID: p.TenantID, Name: in.Name,
				Code: in.Code, WeightX100: scoreOr(in.DefaultWeight, -1)})
		} else {
			tid, action = *id, "exams.assessment_type.update"
			var n int64
			n, err = q.ExUpdateAssessmentType(ctx, sqlc.ExUpdateAssessmentTypeParams{ID: tid, TenantID: p.TenantID,
				Name: in.Name, Code: in.Code, WeightX100: scoreOr(in.DefaultWeight, -1)})
			if err == nil && n == 0 {
				return errType
			}
		}
		if dup(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		list, err := s.types(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		out = list[slices.IndexFunc(list, func(x AssessmentType) bool { return x.ID == tid })]
		return s.audit(ctx, tx, p, action, "assessment_type", tid, nil, nil, out, m)
	})
	return out, err
}

// DeleteType removes an assessment type no exam uses.
func (s *Service) DeleteType(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		list, err := s.types(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(list, func(x AssessmentType) bool { return x.ID == id })
		switch {
		case i < 0:
			return errType
		case list[i].InUse:
			return errTypeInUse
		}
		if _, err := q.ExDeleteAssessmentType(ctx, sqlc.ExDeleteAssessmentTypeParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.assessment_type.delete", "assessment_type", id, nil, list[i], nil, m)
	})
}

// ── Lookups ─────────────────────────────────────────────────────────────

// ClassSubject is a subject taught in a class, with its default marks.
type ClassSubject struct {
	SubjectID      uuid.UUID `json:"subject_id"`
	Name           string    `json:"name"`
	Code           string    `json:"code"`
	AssessmentMode string    `json:"assessment_mode"`
	MaxMarks       Score     `json:"max_marks"`
	PassMarks      Score     `json:"pass_marks"`
}

// LookupClass is a class with its sections and subjects for the year.
type LookupClass struct {
	ID       uuid.UUID      `json:"id"`
	Name     string         `json:"name"`
	Sections []IDName       `json:"sections"`
	Subjects []ClassSubject `json:"subjects"`
}

// IDName is a small reference.
type IDName struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Term is an academic term.
type Term struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	StartDate *Date     `json:"start_date"`
	EndDate   *Date     `json:"end_date"`
}

// Staff is an employee who can invigilate.
type Staff struct {
	ID           uuid.UUID `json:"id"`
	FullName     string    `json:"full_name"`
	EmployeeCode string    `json:"employee_code"`
}

// Room is an exam room.
type Room struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Code     string    `json:"code"`
	Capacity *int32    `json:"capacity"`
}

// Lookups is everything the exam screens pick from.
type Lookups struct {
	Terms           []Term           `json:"terms"`
	Classes         []LookupClass    `json:"classes"`
	Staff           []Staff          `json:"staff"`
	Rooms           []Room           `json:"rooms"`
	GradingScales   []Scale          `json:"grading_scales"`
	AssessmentTypes []AssessmentType `json:"assessment_types"`
}

func defaultPass(max int64, pass int64) Score {
	if pass >= 0 && pass <= max {
		return Score(pass)
	}
	return Score((max*33 + 50) / 100) // 33 % rounded to the hundredth
}

func (s *Service) classSubjects(ctx context.Context, q *sqlc.Queries, tenantID, branchID, yearID uuid.UUID) (map[uuid.UUID][]ClassSubject, error) {
	rows, err := q.ExClassSubjects(ctx, sqlc.ExClassSubjectsParams{TenantID: tenantID, BranchID: branchID, AcademicYearID: yearID})
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID][]ClassSubject{}
	for _, r := range rows {
		out[r.ClassID] = append(out[r.ClassID], ClassSubject{SubjectID: r.SubjectID, Name: r.Name, Code: r.Code,
			AssessmentMode: r.AssessmentMode, MaxMarks: Score(r.MaxX100), PassMarks: defaultPass(r.MaxX100, r.PassX100)})
	}
	return out, nil
}

func (s *Service) year(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID, yearID uuid.UUID) (sqlc.ExYearRow, error) {
	if !p.CanAccessBranch(branchID) {
		return sqlc.ExYearRow{}, errBranchScope
	}
	y, err := q.ExYear(ctx, sqlc.ExYearParams{TenantID: p.TenantID, ID: yearID})
	if database.IsNoRows(err) || (err == nil && y.BranchID != branchID) {
		return y, errYear
	}
	return y, err
}

// Lookups returns terms, classes (sections, subjects), staff, rooms, scales and types for a branch's year.
func (s *Service) Lookups(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID) (Lookups, error) {
	out := Lookups{Terms: []Term{}, Classes: []LookupClass{}, Staff: []Staff{}, Rooms: []Room{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.year(ctx, q, p, branchID, yearID); err != nil {
			return err
		}
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		terms, err := q.ExTerms(ctx, sqlc.ExTermsParams{TenantID: p.TenantID, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		for _, t := range terms {
			out.Terms = append(out.Terms, Term{ID: t.ID, Name: t.Name, StartDate: dateOf(t.StartDate), EndDate: dateOf(t.EndDate)})
		}
		secs, err := q.ExSections(ctx, sqlc.ExSectionsParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		subj, err := s.classSubjects(ctx, q, p.TenantID, branchID, yearID)
		if err != nil {
			return err
		}
		idx := map[uuid.UUID]int{}
		for _, sc := range secs {
			i, ok := idx[sc.ClassID]
			if !ok {
				i = len(out.Classes)
				idx[sc.ClassID] = i
				subs := subj[sc.ClassID]
				if subs == nil {
					subs = []ClassSubject{}
				}
				out.Classes = append(out.Classes, LookupClass{ID: sc.ClassID, Name: sc.ClassName, Sections: []IDName{}, Subjects: subs})
			}
			out.Classes[i].Sections = append(out.Classes[i].Sections, IDName{ID: sc.ID, Name: sc.Name})
		}
		staff, err := q.ExStaff(ctx, sqlc.ExStaffParams{TenantID: p.TenantID, BranchID: branchID})
		if err != nil {
			return err
		}
		for _, e := range staff {
			out.Staff = append(out.Staff, Staff{ID: e.ID, FullName: e.FullName, EmployeeCode: e.EmployeeCode})
		}
		rooms, err := q.ExRooms(ctx, sqlc.ExRoomsParams{TenantID: p.TenantID, BranchID: branchID})
		if err != nil {
			return err
		}
		for _, r := range rooms {
			out.Rooms = append(out.Rooms, Room{ID: r.ID, Name: r.Name, Code: r.Code, Capacity: r.Capacity})
		}
		if out.GradingScales, err = s.scales(ctx, q, p.TenantID); err != nil {
			return err
		}
		out.AssessmentTypes, err = s.types(ctx, q, p.TenantID)
		return err
	})
	return out, err
}

// ── Exams ───────────────────────────────────────────────────────────────

// ExamSummary is a row of the exams list.
type ExamSummary struct {
	ID                 uuid.UUID  `json:"id"`
	Name               string     `json:"name"`
	Status             string     `json:"status"`
	StartDate          *Date      `json:"start_date"`
	EndDate            *Date      `json:"end_date"`
	TermID             *uuid.UUID `json:"term_id"`
	TermName           string     `json:"term_name"`
	AssessmentTypeID   uuid.UUID  `json:"assessment_type_id"`
	AssessmentTypeName string     `json:"assessment_type_name"`
	AssessmentTypeCode string     `json:"assessment_type_code"`
	GradingScaleID     uuid.UUID  `json:"grading_scale_id"`
	GradingScaleName   string     `json:"grading_scale_name"`
	BlockDefaulters    bool       `json:"block_defaulters"`
	MarksDueOn         *Date      `json:"marks_due_on"`
	// DateSheetPublishedAt is when families were first told about the date sheet (E3).
	DateSheetPublishedAt *time.Time `json:"date_sheet_published_at"`
	// Kind is regular, supplementary or improvement; the latter two re-examine ParentExamID's students (E5).
	Kind         string     `json:"kind"`
	ParentExamID *uuid.UUID `json:"parent_exam_id"`
	Candidates   int32      `json:"candidates"`
	Classes      int32      `json:"classes"`
	Papers       int32      `json:"papers"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// List returns a branch's exams for a year, optionally by status.
func (s *Service) List(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID, status string) ([]ExamSummary, error) {
	out := []ExamSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.year(ctx, q, p, branchID, yearID); err != nil {
			return err
		}
		rows, err := q.ExList(ctx, sqlc.ExListParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID, Status: status})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, ExamSummary{ID: r.ID, Name: r.Name, Status: r.Status, StartDate: dateOf(r.StartDate),
				EndDate: dateOf(r.EndDate), TermID: r.TermID, TermName: r.TermName, AssessmentTypeID: r.AssessmentTypeID,
				AssessmentTypeName: r.AssessmentTypeName, AssessmentTypeCode: r.AssessmentTypeCode,
				GradingScaleID: r.GradingScaleID, GradingScaleName: r.GradingScaleName, BlockDefaulters: r.BlockDefaulters,
				MarksDueOn: dateOf(r.MarksDueOn), DateSheetPublishedAt: r.DateSheetPublishedAt, Classes: r.Classes, Papers: r.Papers, UpdatedAt: r.UpdatedAt,
				Kind: r.Kind, ParentExamID: r.ParentExamID, Candidates: r.Candidates})
		}
		return nil
	})
	return out, err
}

// Invigilator is a member of staff supervising a paper.
type Invigilator struct {
	EmployeeID uuid.UUID  `json:"employee_id"`
	FullName   string     `json:"full_name"`
	RoomID     *uuid.UUID `json:"room_id"`
}

// Paper is one subject of one class on the date sheet.
type Paper struct {
	ID             uuid.UUID     `json:"id"`
	ClassID        uuid.UUID     `json:"class_id"`
	ClassName      string        `json:"class_name"`
	SubjectID      uuid.UUID     `json:"subject_id"`
	SubjectName    string        `json:"subject_name"`
	SubjectCode    string        `json:"subject_code"`
	AssessmentMode string        `json:"assessment_mode"`
	Date           *Date         `json:"date"`
	StartTime      string        `json:"start_time"`
	EndTime        string        `json:"end_time"`
	RoomID         *uuid.UUID    `json:"room_id"`
	RoomName       string        `json:"room_name"`
	MaxMarks       Score         `json:"max_marks"`
	PassMarks      Score         `json:"pass_marks"`
	Components     []Component   `json:"components"`
	HasMarks       bool          `json:"has_marks"`
	Invigilators   []Invigilator `json:"invigilators"`
}

// SheetProgress is the state of one paper's marks for one section.
type SheetProgress struct {
	ExamID      uuid.UUID  `json:"exam_id"`
	ExamName    string     `json:"exam_name"`
	ExamStatus  string     `json:"exam_status"`
	PaperID     uuid.UUID  `json:"paper_id"`
	ClassID     uuid.UUID  `json:"class_id"`
	ClassName   string     `json:"class_name"`
	SubjectID   uuid.UUID  `json:"subject_id"`
	SubjectName string     `json:"subject_name"`
	Date        *Date      `json:"date"`
	SectionID   uuid.UUID  `json:"section_id"`
	SectionName string     `json:"section_name"`
	TeacherID   *uuid.UUID `json:"teacher_id"`
	TeacherName string     `json:"teacher_name"`
	Status      string     `json:"status"`
	Students    int32      `json:"students"`
	Entered     int32      `json:"entered"`
	// E2: the exam's marks deadline; overdue = still a draft after it; late = submitted after it.
	MarksDueOn      *Date  `json:"marks_due_on"`
	Overdue         bool   `json:"overdue"`
	SubmittedLate   bool   `json:"submitted_late"`
	UnlockRequested bool   `json:"unlock_requested"`
	UnlockReason    string `json:"unlock_reason"`
}

// ExamDetail is an exam with its classes, date sheet and marks progress.
type ExamDetail struct {
	ExamSummary
	// ReportIssueDate is printed on report cards (E7); nil = the publish date.
	ReportIssueDate *string         `json:"report_issue_date"`
	BranchID        uuid.UUID       `json:"branch_id"`
	AcademicYearID  uuid.UUID       `json:"academic_year_id"`
	YearName        string          `json:"academic_year_name"`
	YearClosed      bool            `json:"year_closed"`
	ClassList       []IDName        `json:"class_list"`
	PaperList       []Paper         `json:"paper_list"`
	Sheets          []SheetProgress `json:"sheets"`
	Transitions     []string        `json:"transitions"`
	Sessions        []Session       `json:"sessions"`
	ParentName      string          `json:"parent_name"`
	// Reexams are the supplementary and improvement exams of this exam (E5).
	Reexams []ReexamLink `json:"reexams"`
}

func (s *Service) exam(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.ExGetRow, error) {
	x, err := q.ExGet(ctx, sqlc.ExGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return x, errExam
	}
	if err != nil {
		return x, err
	}
	if !p.CanAccessBranch(x.BranchID) {
		return x, errExam
	}
	return x, nil
}

func parseComponents(b []byte) []Component {
	var cs []Component
	if len(b) > 0 {
		_ = json.Unmarshal(b, &cs)
	}
	if cs == nil {
		cs = []Component{}
	}
	return cs
}

func (s *Service) sheets(ctx context.Context, q *sqlc.Queries, tenantID, branchID, yearID, examID, userID uuid.UUID) ([]SheetProgress, error) {
	rows, err := q.ExSheets(ctx, sqlc.ExSheetsParams{TenantID: tenantID, BranchID: branchID, AcademicYearID: yearID,
		ExamID: examID, UserID: userID})
	if err != nil {
		return nil, err
	}
	today, loc := s.today(ctx, q, tenantID)
	out := make([]SheetProgress, len(rows))
	for i, r := range rows {
		out[i] = SheetProgress{ExamID: r.ExamID, ExamName: r.ExamName, ExamStatus: r.ExamStatus, PaperID: r.PaperID,
			ClassID: r.ClassID, ClassName: r.ClassName, SubjectID: r.SubjectID, SubjectName: r.SubjectName,
			Date: dateOf(r.Date), SectionID: r.SectionID, SectionName: r.SectionName, TeacherName: r.TeacherName,
			Status: r.Status, Students: r.Students, Entered: r.Entered, MarksDueOn: dateOf(r.MarksDueOn),
			UnlockRequested: r.UnlockRequested, UnlockReason: r.UnlockReason}
		if r.TeacherID != uuid.Nil {
			id := r.TeacherID
			out[i].TeacherID = &id
		}
		out[i].Overdue, out[i].SubmittedLate = deadlineFlags(r.MarksDueOn, r.Status, r.SubmittedAt, today, loc)
	}
	return out, nil
}

func (s *Service) detail(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow) (ExamDetail, error) {
	d := ExamDetail{
		ExamSummary: ExamSummary{ID: x.ID, Name: x.Name, Status: x.Status, StartDate: dateOf(x.StartDate),
			EndDate: dateOf(x.EndDate), TermID: x.TermID, TermName: x.TermName, AssessmentTypeID: x.AssessmentTypeID,
			AssessmentTypeName: x.AssessmentTypeName, AssessmentTypeCode: x.AssessmentTypeCode,
			GradingScaleID: x.GradingScaleID, GradingScaleName: x.GradingScaleName, BlockDefaulters: x.BlockDefaulters,
			MarksDueOn: dateOf(x.MarksDueOn), DateSheetPublishedAt: x.DateSheetPublishedAt, UpdatedAt: x.UpdatedAt,
			Kind: x.Kind, ParentExamID: x.ParentExamID, Candidates: x.Candidates},
		Sessions: parseSessions(x.Sessions), ParentName: x.ParentName, ReportIssueDate: optText(x.ReportIssueDate),
		BranchID: x.BranchID, AcademicYearID: x.AcademicYearID, YearName: x.YearName, YearClosed: x.YearStatus == "closed",
		ClassList: []IDName{}, PaperList: []Paper{}, Transitions: []string{}, Reexams: []ReexamLink{},
	}
	kids, err := q.ExChildExams(ctx, sqlc.ExChildExamsParams{TenantID: p.TenantID, ExamID: &x.ID})
	if err != nil {
		return d, err
	}
	for _, k := range kids {
		d.Reexams = append(d.Reexams, ReexamLink{ID: k.ID, Name: k.Name, Kind: k.Kind, Status: k.Status})
	}
	if !d.YearClosed {
		d.Transitions = append(d.Transitions, transitions[x.Status]...)
	}
	classes, err := q.ExClasses(ctx, sqlc.ExClassesParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return d, err
	}
	for _, c := range classes {
		d.ClassList = append(d.ClassList, IDName{ID: c.ClassID, Name: c.ClassName})
	}
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return d, err
	}
	idx := map[uuid.UUID]int{}
	for i, r := range papers {
		idx[r.ID] = i
		d.PaperList = append(d.PaperList, Paper{ID: r.ID, ClassID: r.ClassID, ClassName: r.ClassName, SubjectID: r.SubjectID,
			SubjectName: r.SubjectName, SubjectCode: r.SubjectCode, AssessmentMode: r.AssessmentMode, Date: dateOf(r.Date),
			StartTime: r.StartTime, EndTime: r.EndTime, RoomID: r.RoomID, RoomName: r.RoomName, MaxMarks: Score(r.MaxX100),
			PassMarks: Score(r.PassX100), Components: parseComponents(r.Components), HasMarks: r.HasMarks,
			Invigilators: []Invigilator{}})
	}
	invs, err := q.ExInvigilators(ctx, sqlc.ExInvigilatorsParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return d, err
	}
	for _, v := range invs {
		i := idx[v.ExamPaperID]
		d.PaperList[i].Invigilators = append(d.PaperList[i].Invigilators, Invigilator{EmployeeID: v.EmployeeID,
			FullName: v.FullName, RoomID: v.RoomID})
	}
	d.Classes, d.Papers = int32(len(d.ClassList)), int32(len(d.PaperList))
	// Approvers and exam managers see every sheet; teachers see their own.
	user := uuid.Nil
	if !p.Can(permApprove) && !p.Can(permManage) {
		user = p.UserID
	}
	d.Sheets, err = s.sheets(ctx, q, p.TenantID, x.BranchID, x.AcademicYearID, x.ID, user)
	return d, err
}

// Get returns an exam with its date sheet and marks progress.
func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.detail(ctx, q, p, x)
		return err
	})
	return out, err
}

// ExamInput creates or updates an exam.
type ExamInput struct {
	BranchID         uuid.UUID
	AcademicYearID   uuid.UUID
	TermID           *uuid.UUID
	AssessmentTypeID uuid.UUID
	Name             string
	StartDate        *time.Time
	EndDate          *time.Time
	GradingScaleID   *uuid.UUID
	BlockDefaulters  bool
	MarksDueOn       *time.Time // marks entry deadline (E2); reminders and overdue flags use it
	Sessions         []Session  // named sittings (morning, afternoon) the date sheet picks times from (E3)
	ClassIDs         []uuid.UUID
	// WithPapers (create only) adds a paper for every subject of every class, with the class's default marks.
	WithPapers bool
	// Kind (create only): regular, or a supplementary/improvement exam of ParentExamID (E5).
	Kind         string
	ParentExamID *uuid.UUID
}

func (s *Service) checkExamInput(ctx context.Context, q *sqlc.Queries, p *auth.Principal, y sqlc.ExYearRow, in *ExamInput) error {
	var errs []apperr.FieldError
	in.Name = strings.TrimSpace(in.Name)
	errs = append(errs, checkSessions(in.Sessions)...)
	if in.StartDate != nil && in.EndDate != nil && in.EndDate.Before(*in.StartDate) {
		errs = append(errs, fe("end_date", "after", "The exam must end on or after its start date."))
	}
	if in.MarksDueOn != nil && in.StartDate != nil && in.MarksDueOn.Before(*in.StartDate) {
		errs = append(errs, fe("marks_due_on", "after", "The marks deadline can't be before the exam starts."))
	}
	for _, d := range []struct {
		f string
		v *time.Time
	}{{"start_date", in.StartDate}, {"end_date", in.EndDate}, {"marks_due_on", in.MarksDueOn}} {
		if d.v != nil && (d.v.Before(y.StartDate.Time) || d.v.After(y.EndDate.Time)) {
			errs = append(errs, fe(d.f, "out_of_year", "Pick a date inside the academic year."))
		}
	}
	types, err := s.types(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(types, func(t AssessmentType) bool { return t.ID == in.AssessmentTypeID }) {
		errs = append(errs, fe("assessment_type_id", "not_found", "Pick an assessment type."))
	}
	if in.GradingScaleID == nil {
		def, err := q.ExDefaultScale(ctx, p.TenantID)
		if err != nil {
			return err
		}
		in.GradingScaleID = &def
	} else {
		scales, err := s.scales(ctx, q, p.TenantID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(scales, func(sc Scale) bool { return sc.ID == *in.GradingScaleID }) {
			errs = append(errs, fe("grading_scale_id", "not_found", "Pick a grading scale."))
		}
	}
	if in.TermID != nil {
		terms, err := q.ExTerms(ctx, sqlc.ExTermsParams{TenantID: p.TenantID, AcademicYearID: y.ID})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(terms, func(t sqlc.ExTermsRow) bool { return t.ID == *in.TermID }) {
			errs = append(errs, fe("term_id", "not_found", "Pick a term of this academic year."))
		}
	}
	slices.SortFunc(in.ClassIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	in.ClassIDs = slices.Compact(in.ClassIDs)
	if len(in.ClassIDs) == 0 {
		errs = append(errs, fe("class_ids", "required", "Pick at least one class."))
	} else {
		found, err := q.ExClassesByIDs(ctx, sqlc.ExClassesByIDsParams{TenantID: p.TenantID, BranchID: y.BranchID, Ids: in.ClassIDs})
		if err != nil {
			return err
		}
		if len(found) != len(in.ClassIDs) {
			errs = append(errs, fe("class_ids", "not_found", "Pick classes of this branch."))
		}
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	return nil
}

// Create adds a draft exam.
func (s *Service) Create(ctx context.Context, p *auth.Principal, in ExamInput, m audit.Meta) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		y, err := s.year(ctx, q, p, in.BranchID, in.AcademicYearID)
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		if err := s.ensureDefaults(ctx, q, p); err != nil {
			return err
		}
		if err := s.checkExamInput(ctx, q, p, y, &in); err != nil {
			return err
		}
		if err := s.checkParent(ctx, q, p, &in); err != nil {
			return err
		}
		id := newID()
		err = q.ExInsert(ctx, sqlc.ExInsertParams{ID: id, TenantID: p.TenantID, BranchID: in.BranchID,
			AcademicYearID: in.AcademicYearID, TermID: in.TermID, AssessmentTypeID: in.AssessmentTypeID, Name: in.Name,
			StartDate: pgDate(in.StartDate), EndDate: pgDate(in.EndDate), GradingScaleID: *in.GradingScaleID,
			BlockDefaulters: in.BlockDefaulters, MarksDueOn: pgDate(in.MarksDueOn), Sessions: sessionsJSON(in.Sessions),
			Kind: in.Kind, ParentExamID: in.ParentExamID, UserID: &p.UserID})
		if dup(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := s.setClasses(ctx, q, p, id, in.ClassIDs); err != nil {
			return err
		}
		if in.WithPapers {
			subj, err := s.classSubjects(ctx, q, p.TenantID, in.BranchID, in.AcademicYearID)
			if err != nil {
				return err
			}
			arg := sqlc.ExUpsertPapersParams{TenantID: p.TenantID, ExamID: id}
			for _, c := range in.ClassIDs {
				for _, sj := range subj[c] {
					addPaper(&arg, PaperInput{ClassID: c, SubjectID: sj.SubjectID, MaxMarks: sj.MaxMarks, PassMarks: sj.PassMarks})
				}
			}
			if len(arg.Ids) > 0 {
				if err := q.ExUpsertPapers(ctx, arg); err != nil {
					return err
				}
			}
		}
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.detail(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.exam.create", "exam", id, &in.BranchID, nil, out.ExamSummary, m)
	})
	return out, err
}

func (s *Service) setClasses(ctx context.Context, q *sqlc.Queries, p *auth.Principal, examID uuid.UUID, classIDs []uuid.UUID) error {
	gone, err := q.ExRemovedClassesWithMarks(ctx, sqlc.ExRemovedClassesWithMarksParams{TenantID: p.TenantID, ExamID: examID, Keep: classIDs})
	if err != nil {
		return err
	}
	if len(gone) > 0 {
		return errClassMarks
	}
	if err := q.ExDeleteClasses(ctx, sqlc.ExDeleteClassesParams{TenantID: p.TenantID, ExamID: examID, Keep: classIDs}); err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(classIDs))
	for i := range ids {
		ids[i] = newID()
	}
	return q.ExInsertClasses(ctx, sqlc.ExInsertClassesParams{TenantID: p.TenantID, ExamID: examID, Ids: ids, ClassIds: classIDs})
}

// Update changes an exam's details and classes (removing a class drops its papers unless they have marks).
func (s *Service) Update(ctx context.Context, p *auth.Principal, id uuid.UUID, in ExamInput, m audit.Meta) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		y, err := s.year(ctx, q, p, x.BranchID, x.AcademicYearID)
		if err != nil {
			return err
		}
		if err := s.checkExamInput(ctx, q, p, y, &in); err != nil {
			return err
		}
		if in.GradingScaleID != nil && *in.GradingScaleID != x.GradingScaleID && !marksAllowedToRegrade(x.Status) {
			return apperr.Conflict("scale_locked", "Results are out; the grading scale can't change.")
		}
		err = q.ExUpdate(ctx, sqlc.ExUpdateParams{ID: id, TenantID: p.TenantID, TermID: in.TermID,
			AssessmentTypeID: in.AssessmentTypeID, Name: in.Name, StartDate: pgDate(in.StartDate), EndDate: pgDate(in.EndDate),
			GradingScaleID: *in.GradingScaleID, BlockDefaulters: in.BlockDefaulters, MarksDueOn: pgDate(in.MarksDueOn),
			Sessions: sessionsJSON(in.Sessions), UserID: &p.UserID})
		if dup(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		if err := s.setClasses(ctx, q, p, id, in.ClassIDs); err != nil {
			return err
		}
		after, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.detail(ctx, q, p, after); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.exam.update", "exam", id, &x.BranchID, x, out.ExamSummary, m)
	})
	return out, err
}

// marksAllowedToRegrade: the scale can change until results are computed (2.4).
func marksAllowedToRegrade(status string) bool { return dateSheetEditable(status) }

// Delete removes an exam that has no marks.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		has, err := q.ExHasMarks(ctx, sqlc.ExHasMarksParams{TenantID: p.TenantID, ExamID: id})
		if err != nil {
			return err
		}
		if has {
			return errExamHasMarks
		}
		if err := q.ExDelete(ctx, sqlc.ExDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.exam.delete", "exam", id, &x.BranchID, x, nil, m)
	})
}

// SetStatus moves an exam along draft → scheduled → ongoing → marks_entry (and back).
func (s *Service) SetStatus(ctx context.Context, p *auth.Principal, id uuid.UUID, to string, m audit.Meta) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		if x.Status == to {
			out, err = s.detail(ctx, q, p, x)
			return err
		}
		if !canMove(x.Status, to) {
			return apperr.Conflict("invalid_transition", fmt.Sprintf("An exam can't move from %s to %s.", x.Status, to))
		}
		if to != StatusDraft && x.ParentExamID != nil {
			cands, err := q.ExCandidates(ctx, sqlc.ExCandidatesParams{TenantID: p.TenantID, ExamID: id})
			if err != nil {
				return err
			}
			if len(cands) == 0 {
				return apperr.Conflict("no_candidates", "Enter the students sitting this re-exam first.")
			}
		}
		if to != StatusDraft {
			papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: id})
			if err != nil {
				return err
			}
			if len(papers) == 0 {
				return errNoPapers
			}
			if slices.ContainsFunc(papers, func(r sqlc.ExPapersRow) bool { return !r.Date.Valid }) {
				return errDateSheet
			}
		} else {
			has, err := q.ExHasMarks(ctx, sqlc.ExHasMarksParams{TenantID: p.TenantID, ExamID: id})
			if err != nil {
				return err
			}
			if has {
				return errExamHasMarks
			}
		}
		if err := q.ExSetStatus(ctx, sqlc.ExSetStatusParams{ID: id, TenantID: p.TenantID, Status: to, UserID: &p.UserID}); err != nil {
			return err
		}
		// The first time the date sheet goes out, families hear about it (E3).
		if to != StatusDraft {
			n, err := q.ExMarkDateSheetPublished(ctx, sqlc.ExMarkDateSheetPublishedParams{TenantID: p.TenantID, ID: id})
			if err != nil {
				return err
			}
			if n == 1 {
				if _, err := s.notifyDateSheet(ctx, tx, q, p, id, "date-sheet:"+id.String()); err != nil {
					return err
				}
			}
		}
		after, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.detail(ctx, q, p, after); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.exam.status", "exam", id, &x.BranchID,
			map[string]any{"status": x.Status}, map[string]any{"status": to}, m)
	})
	return out, err
}

// ── Date sheet ──────────────────────────────────────────────────────────

// InvigilatorInput assigns staff to a paper.
type InvigilatorInput struct {
	EmployeeID uuid.UUID
	RoomID     *uuid.UUID
}

// PaperInput is one row of the date sheet.
type PaperInput struct {
	ClassID      uuid.UUID
	SubjectID    uuid.UUID
	Date         *time.Time
	StartTime    string
	EndTime      string
	RoomID       *uuid.UUID
	MaxMarks     Score
	PassMarks    Score
	Components   []Component
	Invigilators []InvigilatorInput
}

func addPaper(arg *sqlc.ExUpsertPapersParams, in PaperInput) {
	date := ""
	if in.Date != nil {
		date = in.Date.Format(time.DateOnly)
	}
	comps := ""
	if len(in.Components) > 0 {
		b, _ := json.Marshal(in.Components)
		comps = string(b)
	}
	arg.Ids = append(arg.Ids, newID())
	arg.ClassIds = append(arg.ClassIds, in.ClassID)
	arg.SubjectIds = append(arg.SubjectIds, in.SubjectID)
	arg.Dates = append(arg.Dates, date)
	arg.StartTimes = append(arg.StartTimes, in.StartTime)
	arg.EndTimes = append(arg.EndTimes, in.EndTime)
	arg.RoomIds = append(arg.RoomIds, nilIfZero(in.RoomID))
	arg.MaxX100 = append(arg.MaxX100, int64(in.MaxMarks))
	arg.PassX100 = append(arg.PassX100, int64(in.PassMarks))
	arg.Components = append(arg.Components, comps)
}

func sameComponents(a, b []Component) bool {
	return slices.EqualFunc(a, b, func(x, y Component) bool { return x.Code == y.Code && x.Max == y.Max })
}

// SavePapers replaces an exam's date sheet: papers (class × subject), times, rooms, marks and invigilators.
func (s *Service) SavePapers(ctx context.Context, p *auth.Principal, id uuid.UUID, papers []PaperInput, m audit.Meta) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		if !dateSheetEditable(x.Status) {
			return apperr.Conflict("date_sheet_locked", "Results are out; the date sheet can't change.")
		}
		cur, err := s.detail(ctx, q, p, x)
		if err != nil {
			return err
		}
		y, err := s.year(ctx, q, p, x.BranchID, x.AcademicYearID)
		if err != nil {
			return err
		}
		if err := s.validatePapers(ctx, q, p, x, y, cur, papers); err != nil {
			return err
		}
		arg := sqlc.ExUpsertPapersParams{TenantID: p.TenantID, ExamID: id}
		inv := sqlc.ExInsertInvigilatorsParams{TenantID: p.TenantID, ExamID: id}
		del := sqlc.ExDeletePapersExceptParams{TenantID: p.TenantID, ExamID: id}
		for _, pp := range papers {
			addPaper(&arg, pp)
			del.ClassIds = append(del.ClassIds, pp.ClassID)
			del.SubjectIds = append(del.SubjectIds, pp.SubjectID)
			for _, v := range pp.Invigilators {
				inv.Ids = append(inv.Ids, newID())
				inv.ClassIds = append(inv.ClassIds, pp.ClassID)
				inv.SubjectIds = append(inv.SubjectIds, pp.SubjectID)
				inv.EmployeeIds = append(inv.EmployeeIds, v.EmployeeID)
				inv.RoomIds = append(inv.RoomIds, nilIfZero(v.RoomID))
			}
		}
		if err := q.ExDeletePapersExcept(ctx, del); err != nil {
			return err
		}
		if len(arg.Ids) > 0 {
			if err := q.ExUpsertPapers(ctx, arg); err != nil {
				return err
			}
		}
		if err := q.ExDeleteInvigilators(ctx, sqlc.ExDeleteInvigilatorsParams{TenantID: p.TenantID, ExamID: id}); err != nil {
			return err
		}
		if len(inv.Ids) > 0 {
			if err := q.ExInsertInvigilators(ctx, inv); err != nil {
				return err
			}
		}
		if err := q.ExTouch(ctx, sqlc.ExTouchParams{TenantID: p.TenantID, ID: id, UserID: &p.UserID}); err != nil {
			return err
		}
		after, err := s.exam(ctx, q, p, id)
		if err != nil {
			return err
		}
		if out, err = s.detail(ctx, q, p, after); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.date_sheet.save", "exam", id, &x.BranchID, nil,
			map[string]any{"papers": len(papers), "invigilators": len(inv.Ids)}, m)
	})
	return out, err
}

func (s *Service) validatePapers(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow, y sqlc.ExYearRow,
	cur ExamDetail, papers []PaperInput) error {
	var errs []apperr.FieldError
	if len(papers) > 400 {
		return apperr.Validation([]apperr.FieldError{fe("papers", "max", "Too many papers.")})
	}
	subj, err := s.classSubjects(ctx, q, p.TenantID, x.BranchID, x.AcademicYearID)
	if err != nil {
		return err
	}
	inExam := map[uuid.UUID]bool{}
	for _, c := range cur.ClassList {
		inExam[c.ID] = true
	}
	type key struct{ class, subject uuid.UUID }
	existing := map[key]Paper{}
	for _, pp := range cur.PaperList {
		existing[key{pp.ClassID, pp.SubjectID}] = pp
	}
	seen := map[key]bool{}
	var staffIDs, roomIDs []uuid.UUID
	var dates []pgtype.Date
	for i, pp := range papers {
		f := fmt.Sprintf("papers[%d]", i)
		k := key{pp.ClassID, pp.SubjectID}
		switch {
		case !inExam[pp.ClassID]:
			errs = append(errs, fe(f+".class_id", "not_in_exam", "Add the class to the exam first."))
		case !slices.ContainsFunc(subj[pp.ClassID], func(c ClassSubject) bool { return c.SubjectID == pp.SubjectID }):
			errs = append(errs, fe(f+".subject_id", "not_taught", "This subject isn't taught in the class this year."))
		case seen[k]:
			errs = append(errs, fe(f+".subject_id", "duplicate", "This subject appears twice for the class."))
		}
		seen[k] = true
		if pp.MaxMarks <= 0 || pp.MaxMarks > 100000 {
			errs = append(errs, fe(f+".max_marks", "range", "Maximum marks run from 0.01 to 1000."))
		}
		if pp.PassMarks < 0 || pp.PassMarks > pp.MaxMarks {
			errs = append(errs, fe(f+".pass_marks", "range", "Pass marks can't exceed the maximum."))
		}
		errs = append(errs, validateComponents(f+".components", pp.MaxMarks, pp.Components)...)
		if old, ok := existing[k]; ok && old.HasMarks && (old.MaxMarks != pp.MaxMarks || !sameComponents(old.Components, pp.Components)) {
			errs = append(errs, fe(f+".max_marks", "paper_has_marks", "Marks have been entered; the maximum and components can't change."))
		}
		if (pp.StartTime == "") != (pp.EndTime == "") {
			errs = append(errs, fe(f+".end_time", "required", "Give both a start and an end time, or neither."))
		} else if pp.StartTime != "" {
			st, ok1 := hhmm(pp.StartTime)
			et, ok2 := hhmm(pp.EndTime)
			switch {
			case !ok1 || !ok2:
				errs = append(errs, fe(f+".start_time", "format", "Use HH:MM times."))
			case et <= st:
				errs = append(errs, fe(f+".end_time", "after", "The paper must end after it starts."))
			case pp.Date == nil:
				errs = append(errs, fe(f+".date", "required", "Give the paper a date before its time."))
			}
		}
		if pp.Date != nil {
			d := *pp.Date
			if d.Before(y.StartDate.Time) || d.After(y.EndDate.Time) {
				errs = append(errs, fe(f+".date", "out_of_year", "Pick a date inside the academic year."))
			} else if (x.StartDate.Valid && d.Before(x.StartDate.Time)) || (x.EndDate.Valid && d.After(x.EndDate.Time)) {
				errs = append(errs, fe(f+".date", "out_of_exam", "Pick a date between the exam's start and end."))
			}
			dates = append(dates, pgtype.Date{Time: d, Valid: true})
		}
		if pp.RoomID != nil {
			roomIDs = append(roomIDs, *pp.RoomID)
		}
		staffSeen := map[uuid.UUID]bool{}
		for j, v := range pp.Invigilators {
			if staffSeen[v.EmployeeID] {
				errs = append(errs, fe(fmt.Sprintf("%s.invigilators[%d]", f, j), "duplicate", "This invigilator appears twice."))
			}
			staffSeen[v.EmployeeID] = true
			staffIDs = append(staffIDs, v.EmployeeID)
			if v.RoomID != nil {
				roomIDs = append(roomIDs, *v.RoomID)
			}
		}
	}
	// Removed papers must not carry marks.
	for k, old := range existing {
		if old.HasMarks && !seen[k] {
			errs = append(errs, fe("papers", "paper_has_marks", fmt.Sprintf("%s %s has marks and can't be removed.", old.ClassName, old.SubjectName)))
		}
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	if err := s.checkRefs(ctx, q, p, x.BranchID, staffIDs, roomIDs); err != nil {
		return err
	}
	// Clashes: a class sits one paper at a time; an invigilator is in one room at a time.
	type slot struct {
		i          int
		date       time.Time
		start, end string
		room       uuid.UUID
	}
	byClass := map[uuid.UUID][]slot{}
	byStaff := map[uuid.UUID][]slot{}
	for i, pp := range papers {
		if pp.Date == nil || pp.StartTime == "" {
			continue
		}
		sl := slot{i, *pp.Date, pp.StartTime, pp.EndTime, nilIfZero(pp.RoomID)}
		for _, o := range byClass[pp.ClassID] {
			if o.date.Equal(sl.date) && overlaps(o.start, o.end, sl.start, sl.end) {
				errs = append(errs, fe(fmt.Sprintf("papers[%d].start_time", i), "class_clash",
					fmt.Sprintf("The class already sits another paper at this time (row %d).", o.i+1)))
			}
		}
		byClass[pp.ClassID] = append(byClass[pp.ClassID], sl)
		for _, v := range pp.Invigilators {
			vs := sl
			if v.RoomID != nil {
				vs.room = *v.RoomID
			}
			for _, o := range byStaff[v.EmployeeID] {
				// Supervising several classes in one hall is fine; two rooms at once is not.
				if o.date.Equal(vs.date) && overlaps(o.start, o.end, vs.start, vs.end) && (o.room != vs.room || vs.room == uuid.Nil) {
					errs = append(errs, fe(fmt.Sprintf("papers[%d].invigilators", i), "invigilator_clash",
						fmt.Sprintf("An invigilator is already supervising row %d at this time.", o.i+1)))
				}
			}
			byStaff[v.EmployeeID] = append(byStaff[v.EmployeeID], vs)
		}
	}
	if len(staffIDs) > 0 && len(dates) > 0 {
		others, err := q.ExOtherInvigilations(ctx, sqlc.ExOtherInvigilationsParams{TenantID: p.TenantID, EmployeeIds: staffIDs,
			ExamID: x.ID, Dates: dates})
		if err != nil {
			return err
		}
		for _, o := range others {
			for _, sl := range byStaff[o.EmployeeID] {
				if sl.date.Equal(o.Date.Time) && overlaps(sl.start, sl.end, o.StartTime, o.EndTime) {
					errs = append(errs, fe(fmt.Sprintf("papers[%d].invigilators", sl.i), "invigilator_clash",
						fmt.Sprintf("%s is invigilating %s %s (%s) at this time.", o.FullName, o.ClassName, o.SubjectName, o.ExamName)))
				}
			}
		}
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	return nil
}

func (s *Service) checkRefs(ctx context.Context, q *sqlc.Queries, p *auth.Principal, branchID uuid.UUID, staff, rooms []uuid.UUID) error {
	uniq := func(ids []uuid.UUID) []uuid.UUID {
		slices.SortFunc(ids, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
		return slices.Compact(ids)
	}
	staff, rooms = uniq(slices.Clone(staff)), uniq(slices.Clone(rooms))
	var errs []apperr.FieldError
	if len(staff) > 0 {
		found, err := q.ExStaffByIDs(ctx, sqlc.ExStaffByIDsParams{TenantID: p.TenantID, BranchID: branchID, Ids: staff})
		if err != nil {
			return err
		}
		if len(found) != len(staff) {
			errs = append(errs, fe("papers", "invigilator_not_found", "Pick invigilators from this branch's staff."))
		}
	}
	if len(rooms) > 0 {
		found, err := q.ExRoomsByIDs(ctx, sqlc.ExRoomsByIDsParams{TenantID: p.TenantID, BranchID: branchID, Ids: rooms})
		if err != nil {
			return err
		}
		if len(found) != len(rooms) {
			errs = append(errs, fe("papers", "room_not_found", "Pick rooms of this branch."))
		}
	}
	if errs != nil {
		return apperr.Validation(errs)
	}
	return nil
}
