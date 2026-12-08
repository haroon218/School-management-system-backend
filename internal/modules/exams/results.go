package exams

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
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

// Results (2.4, D036): computed per exam, or per weighted aggregation of exams.

const (
	permResultsView   = "exams.results.view"
	permResultsManage = "exams.results.manage"
	permResultsRemark = "exams.results.remark"

	StatusComputed  = "computed"
	StatusPublished = "published"
	StatusLocked    = "locked"

	settingCompartment = "exams.compartment_max_subjects"
)

var (
	errResult         = apperr.NotFound("Result")
	errAggregation    = apperr.NotFound("Aggregation")
	errNotComputable  = apperr.Conflict("not_computable", "Results can be computed once the exam is in marks entry.")
	errResultsLocked  = apperr.Conflict("results_locked", "These results are locked.")
	errNotYourSection = apperr.ForbiddenCode("not_class_teacher", "Only the section's class teacher can write its remarks.")
	errPrincipalOnly  = apperr.ForbiddenCode("principal_remarks", "Principal remarks need permission to manage results.")
	errAggPublished   = apperr.Conflict("aggregation_published", "Unpublish the result before changing it.")
)

// ResultSubject is one subject line of a student's result.
type ResultSubject struct {
	SubjectID   uuid.UUID `json:"subject_id"`
	SubjectName string    `json:"subject_name"`
	SubjectCode string    `json:"subject_code"`
	Mode        string    `json:"mode"`
	Status      string    `json:"status"`
	Obtained    *Score    `json:"obtained"`
	Max         *Score    `json:"max"`
	PassMarks   *Score    `json:"pass_marks"`
	Percentage  *Score    `json:"percentage"`
	Grade       string    `json:"grade"`
	GradePoint  *Score    `json:"grade_point"`
	IsPass      bool      `json:"is_pass"`
	// Grace marks added by the result rules (D094).
	Grace Score `json:"grace"`
}

// StudentResult is one student's computed result.
type StudentResult struct {
	ID                uuid.UUID       `json:"id"`
	EnrollmentID      uuid.UUID       `json:"enrollment_id"`
	StudentID         uuid.UUID       `json:"student_id"`
	FullName          string          `json:"full_name"`
	AdmissionNo       string          `json:"admission_no"`
	RollNo            string          `json:"roll_no"`
	ClassID           uuid.UUID       `json:"class_id"`
	ClassName         string          `json:"class_name"`
	SectionID         *uuid.UUID      `json:"section_id"`
	SectionName       string          `json:"section_name"`
	Obtained          Score           `json:"total_obtained"`
	Max               Score           `json:"total_max"`
	Percentage        Score           `json:"percentage"`
	Grade             string          `json:"grade"`
	GPA               *Score          `json:"gpa"`
	Result            string          `json:"result"`
	FailedSubjects    int32           `json:"failed_subjects"`
	SectionRank       *int32          `json:"section_rank"`
	ClassRank         *int32          `json:"class_rank"`
	AttendancePercent *Score          `json:"attendance_percent"`
	TeacherRemarks    string          `json:"teacher_remarks"`
	PrincipalRemarks  string          `json:"principal_remarks"`
	PublishedAt       *time.Time      `json:"published_at"`
	Subjects          []ResultSubject `json:"subjects"`
	// GraceTotal and OutcomeNote explain the outcome under the result rules (D094).
	GraceTotal  Score  `json:"grace_total"`
	OutcomeNote string `json:"outcome_note"`
	// AcknowledgedAt is when a guardian confirmed seeing the report card (E7); AckComment is their note.
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AckComment     string     `json:"ack_comment"`
}

// ResultStats summarises a result list.
type ResultStats struct {
	Students    int   `json:"students"`
	Passed      int   `json:"passed"`
	Failed      int   `json:"failed"`
	Compartment int   `json:"compartment"`
	Withheld    int   `json:"withheld"`
	PassRate    Score `json:"pass_rate"`
	Average     Score `json:"average"`
	Highest     Score `json:"highest"`
	// Acknowledged counts report cards a guardian has confirmed seeing (E7).
	Acknowledged int `json:"acknowledged"`
}

// SubjectStat is a subject's performance across the listed students (marks subjects only).
type SubjectStat struct {
	SubjectID uuid.UUID `json:"subject_id"`
	Name      string    `json:"name"`
	Students  int       `json:"students"`
	Average   Score     `json:"average"`
	Highest   Score     `json:"highest"`
	PassRate  Score     `json:"pass_rate"`
}

// ResultSheet is the results of an exam or aggregation, optionally narrowed to a class or section.
type ResultSheet struct {
	Source      string          `json:"source"` // exam | aggregation
	ID          uuid.UUID       `json:"id"`
	Name        string          `json:"name"`
	Status      string          `json:"status"`
	ComputedAt  *time.Time      `json:"computed_at"`
	PublishedAt *time.Time      `json:"published_at"`
	Stale       bool            `json:"stale"` // results exist but marks were reopened / the setup changed
	Actions     []string        `json:"actions"`
	Classes     []IDName        `json:"classes"`
	Sections    []SectionRef    `json:"sections"`
	Stats       ResultStats     `json:"stats"`
	Subjects    []SubjectStat   `json:"subjects"`
	Results     []StudentResult `json:"results"`
	// ReportIssueDate is printed on the report cards (E7); nil = each result's publish date.
	ReportIssueDate *string `json:"report_issue_date"`
	// Recheck is the exam's recheck window (E9); nil for aggregations.
	Recheck *RecheckWindow `json:"recheck"`
}

// SectionRef is a section with its class, for filters.
type SectionRef struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	ClassID uuid.UUID `json:"class_id"`
}

// RemarksInput sets the remarks on a result (nil leaves a remark as it is).
type RemarksInput struct {
	TeacherRemarks   *string `json:"teacher_remarks"`
	PrincipalRemarks *string `json:"principal_remarks"`
}

// resultActions are what an actor may do next to an exam's or aggregation's results.
func resultActions(status string, aggregation bool) []string {
	out := []string{}
	switch status {
	case StatusMarksEntry:
		if !aggregation {
			out = append(out, "compute")
		}
	case "draft":
		if aggregation {
			out = append(out, "compute")
		}
	case StatusComputed:
		out = append(out, "compute", "publish")
		if !aggregation {
			out = append(out, "reopen")
		}
	case StatusPublished:
		out = append(out, "unpublish", "lock")
	}
	return out
}

func nilUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func optRank(n int32) *int32 {
	if n == 0 {
		return nil
	}
	return &n
}

func (s *Service) compartmentMax(ctx context.Context, q *sqlc.Queries, tenantID, branchID uuid.UUID) int {
	raw, err := q.ResSetting(ctx, sqlc.ResSettingParams{TenantID: tenantID, Key: settingCompartment, BranchID: &branchID})
	if err != nil {
		return 0
	}
	var n int
	if json.Unmarshal(raw, &n) != nil || n < 0 {
		return 0
	}
	return n
}

func (s *Service) scaleByID(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID) (Scale, error) {
	all, err := s.scales(ctx, q, tenantID)
	if err != nil {
		return Scale{}, err
	}
	i := slices.IndexFunc(all, func(sc Scale) bool { return sc.ID == id })
	if i < 0 {
		return Scale{}, errScale
	}
	return all[i], nil
}

// attendance returns each student's daily-register attendance % (hundredths) between two dates.
func (s *Service) attendance(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, students []uuid.UUID, from, to time.Time) (map[uuid.UUID]Score, error) {
	out := map[uuid.UUID]Score{}
	if len(students) == 0 || to.Before(from) {
		return out, nil
	}
	rows, err := q.ResAttendance(ctx, sqlc.ResAttendanceParams{TenantID: tenantID, StudentIds: students,
		FromDate: pgtype.Date{Time: from, Valid: true}, ToDate: pgtype.Date{Time: to, Valid: true}})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Days > 0 {
			out[r.StudentID] = Score((r.PresentX100*100*2 + r.Days) / (r.Days * 2))
		}
	}
	return out, nil
}

// saveResults replaces the results of an exam or aggregation, keeping ids (and so remarks) per enrollment.
func (s *Service) saveResults(ctx context.Context, q *sqlc.Queries, tenantID, examID, aggID uuid.UUID, rs []calcResult,
	students map[uuid.UUID]uuid.UUID, att map[uuid.UUID]Score) error {
	existing, err := q.ResExisting(ctx, sqlc.ResExistingParams{TenantID: tenantID, ExamID: examID, AggregationID: aggID})
	if err != nil {
		return err
	}
	ids := map[uuid.UUID]uuid.UUID{}
	for _, e := range existing {
		ids[e.EnrollmentID] = e.ID
	}
	n := len(rs)
	up := sqlc.ResUpsertParams{TenantID: tenantID, ExamID: examID, AggregationID: aggID,
		Ids: make([]uuid.UUID, n), EnrollmentIds: make([]uuid.UUID, n), ClassIds: make([]uuid.UUID, n),
		SectionIds: make([]uuid.UUID, n), Obtained: make([]int64, n), Max: make([]int64, n), Pct: make([]int64, n),
		Grades: make([]string, n), Gpa: make([]int64, n), Results: make([]string, n), Failed: make([]int32, n),
		SectionRanks: make([]int32, n), ClassRanks: make([]int32, n), Attendance: make([]int64, n),
		Grace: make([]int64, n), Notes: make([]string, n), RuleSetIds: make([]uuid.UUID, n)}
	var sub sqlc.ResInsertSubjectsParams
	sub.TenantID = tenantID
	for i, r := range rs {
		id, ok := ids[r.EnrollmentID]
		if !ok {
			id = newID()
		}
		up.Ids[i], up.EnrollmentIds[i], up.ClassIds[i], up.SectionIds[i] = id, r.EnrollmentID, r.ClassID, r.SectionID
		up.Obtained[i], up.Max[i], up.Pct[i], up.Grades[i] = int64(r.Obtained), int64(r.Max), int64(r.Percentage), r.Grade
		up.Gpa[i] = scoreOr(r.GPA, -1)
		up.Results[i], up.Failed[i] = r.Result, int32(r.Failed)
		up.SectionRanks[i], up.ClassRanks[i] = int32(r.SectionRank), int32(r.ClassRank)
		up.Grace[i], up.Notes[i], up.RuleSetIds[i] = int64(r.Grace), r.Note, r.RuleSetID
		up.Attendance[i] = -1
		if a, ok := att[students[r.EnrollmentID]]; ok {
			up.Attendance[i] = int64(a)
		}
		for _, sj := range r.Subjects {
			if sj.SubjectID == uuid.Nil {
				continue
			}
			sub.Ids = append(sub.Ids, newID())
			sub.ResultIds = append(sub.ResultIds, id)
			sub.SubjectIds = append(sub.SubjectIds, sj.SubjectID)
			sub.Modes = append(sub.Modes, sj.Mode)
			obtained, mx, pass := int64(sj.Obtained), int64(sj.Max), int64(sj.Pass)
			if sj.Mode == "grade" || sj.Status == SubjectExempt || sj.Status == SubjectMissing {
				obtained, pass = -1, -1
				if sj.Mode == "grade" {
					mx = -1
				}
			}
			sub.Obtained = append(sub.Obtained, obtained)
			sub.Max = append(sub.Max, mx)
			sub.Pass = append(sub.Pass, pass)
			sub.Pct = append(sub.Pct, scoreOr(sj.Percentage, -1))
			sub.Grades = append(sub.Grades, sj.GradeOut)
			sub.Points = append(sub.Points, scoreOr(sj.Point, -1))
			sub.IsPass = append(sub.IsPass, sj.IsPass)
			sub.Statuses = append(sub.Statuses, sj.Status)
			sub.Grace = append(sub.Grace, int64(sj.Grace))
		}
	}
	if err := q.ResDeleteExcept(ctx, sqlc.ResDeleteExceptParams{TenantID: tenantID, ExamID: examID,
		AggregationID: aggID, Keep: up.Ids}); err != nil {
		return err
	}
	if err := q.ResDeleteSubjects(ctx, sqlc.ResDeleteSubjectsParams{TenantID: tenantID, ResultIds: up.Ids}); err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	if err := q.ResUpsert(ctx, up); err != nil {
		return err
	}
	if len(sub.Ids) == 0 {
		return nil
	}
	return q.ResInsertSubjects(ctx, sub)
}

// sheet loads a result list with subjects and stats.
func (s *Service) resultSheet(ctx context.Context, q *sqlc.Queries, tenantID, examID, aggID, classID, sectionID uuid.UUID, out *ResultSheet) error {
	rows, err := q.ResList(ctx, sqlc.ResListParams{TenantID: tenantID, ExamID: examID, AggregationID: aggID})
	if err != nil {
		return err
	}
	out.Classes, out.Sections, out.Results, out.Subjects = []IDName{}, []SectionRef{}, []StudentResult{}, []SubjectStat{}
	ids := []uuid.UUID{}
	idx := map[uuid.UUID]int{}
	for _, r := range rows {
		if !slices.ContainsFunc(out.Classes, func(c IDName) bool { return c.ID == r.ClassID }) {
			out.Classes = append(out.Classes, IDName{ID: r.ClassID, Name: r.ClassName})
		}
		if r.SectionID != uuid.Nil && !slices.ContainsFunc(out.Sections, func(c SectionRef) bool { return c.ID == r.SectionID }) {
			out.Sections = append(out.Sections, SectionRef{ID: r.SectionID, Name: r.SectionName, ClassID: r.ClassID})
		}
		if (classID != uuid.Nil && r.ClassID != classID) || (sectionID != uuid.Nil && r.SectionID != sectionID) {
			continue
		}
		idx[r.ID] = len(out.Results)
		ids = append(ids, r.ID)
		out.Results = append(out.Results, studentResult(r))
	}
	subs, err := q.ResSubjects(ctx, sqlc.ResSubjectsParams{TenantID: tenantID, ResultIds: ids})
	if err != nil {
		return err
	}
	for _, sj := range subs {
		i := idx[sj.ResultID]
		out.Results[i].Subjects = append(out.Results[i].Subjects, resultSubject(sj))
	}
	out.Stats, out.Subjects = resultStats(out.Results)
	return nil
}

func studentResult(r sqlc.ResListRow) StudentResult {
	return StudentResult{ID: r.ID, EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName,
		AdmissionNo: r.AdmissionNo, RollNo: r.RollNo, ClassID: r.ClassID, ClassName: r.ClassName,
		SectionID: nilUUID(r.SectionID), SectionName: r.SectionName, Obtained: Score(r.ObtainedX100),
		Max: Score(r.MaxX100), Percentage: Score(r.PctX100), Grade: r.Grade, GPA: optScore(r.GpaX100), Result: r.Result,
		FailedSubjects: r.FailedSubjects, SectionRank: optRank(r.SectionRank), ClassRank: optRank(r.ClassRank),
		AttendancePercent: optScore(r.AttendanceX100), TeacherRemarks: r.TeacherRemarks,
		PrincipalRemarks: r.PrincipalRemarks, PublishedAt: r.PublishedAt, Subjects: []ResultSubject{},
		GraceTotal: Score(r.GraceX100), OutcomeNote: r.OutcomeNote, AcknowledgedAt: r.AcknowledgedAt,
		AckComment: r.AckComment}
}

func resultSubject(sj sqlc.ResSubjectsRow) ResultSubject {
	return ResultSubject{SubjectID: sj.SubjectID, SubjectName: sj.SubjectName, SubjectCode: sj.SubjectCode, Mode: sj.Mode,
		Status: sj.Status, Obtained: optScore(sj.ObtainedX100), Max: optScore(sj.MaxX100), PassMarks: optScore(sj.PassX100),
		Percentage: optScore(sj.PctX100), Grade: sj.Grade, GradePoint: optScore(sj.PointX100), IsPass: sj.IsPass,
		Grace: Score(sj.GraceX100)}
}

func ratio(n, d int) Score {
	if d == 0 {
		return 0
	}
	return Score((int64(n)*10000*2 + int64(d)) / (int64(d) * 2))
}

func resultStats(rs []StudentResult) (ResultStats, []SubjectStat) {
	st := ResultStats{Students: len(rs)}
	var sum int64
	ranked := 0
	type acc struct {
		stat       SubjectStat
		sum        int64
		passed     int
		firstOrder int
	}
	subs := map[uuid.UUID]*acc{}
	for _, r := range rs {
		if r.AcknowledgedAt != nil {
			st.Acknowledged++
		}
		switch r.Result {
		case ResultPass:
			st.Passed++
		case ResultFail:
			st.Failed++
		case ResultCompartment:
			st.Compartment++
		case ResultWithheld:
			st.Withheld++
		}
		if r.Result != ResultWithheld && r.Max > 0 {
			sum += int64(r.Percentage)
			ranked++
			st.Highest = max(st.Highest, r.Percentage)
		}
		for _, sj := range r.Subjects {
			if sj.Mode != "marks" || sj.Percentage == nil || (sj.Status != SubjectSat && sj.Status != SubjectAbsent) {
				continue
			}
			a, ok := subs[sj.SubjectID]
			if !ok {
				a = &acc{stat: SubjectStat{SubjectID: sj.SubjectID, Name: sj.SubjectName}, firstOrder: len(subs)}
				subs[sj.SubjectID] = a
			}
			a.stat.Students++
			a.sum += int64(*sj.Percentage)
			a.stat.Highest = max(a.stat.Highest, *sj.Percentage)
			if sj.IsPass {
				a.passed++
			}
		}
	}
	if ranked > 0 {
		st.Average = Score((sum*2 + int64(ranked)) / (int64(ranked) * 2))
	}
	st.PassRate = ratio(st.Passed, st.Students-st.Withheld)
	out := make([]SubjectStat, 0, len(subs))
	for _, a := range subs {
		a.stat.Average = Score((a.sum*2 + int64(a.stat.Students)) / (int64(a.stat.Students) * 2))
		a.stat.PassRate = ratio(a.passed, a.stat.Students)
		out = append(out, a.stat)
	}
	slices.SortFunc(out, func(a, b SubjectStat) int { return strings.Compare(a.Name, b.Name) })
	return st, out
}

// ── Exam results ────────────────────────────────────────────────────────

// ExamResults returns an exam's results, optionally for one class or section.
func (s *Service) ExamResults(ctx context.Context, p *auth.Principal, examID, classID, sectionID uuid.UUID) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		return s.examSheet(ctx, q, p, x, classID, sectionID, &out)
	})
	return out, err
}

func (s *Service) examSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow, classID, sectionID uuid.UUID, out *ResultSheet) error {
	st, err := q.ResExamState(ctx, sqlc.ResExamStateParams{TenantID: p.TenantID, ID: x.ID})
	if err != nil {
		return err
	}
	*out = ResultSheet{Source: "exam", ID: x.ID, Name: x.Name, Status: x.Status, ComputedAt: st.ComputedAt,
		PublishedAt: st.PublishedAt, ReportIssueDate: optText(x.ReportIssueDate)}
	if err := s.resultSheet(ctx, q, p.TenantID, x.ID, uuid.Nil, classID, sectionID, out); err != nil {
		return err
	}
	out.Stale = st.ComputedAt != nil && !slices.Contains([]string{StatusComputed, StatusPublished, StatusLocked}, x.Status)
	if out.Recheck, err = s.recheckWindow(ctx, q, p.TenantID, x, true); err != nil {
		return err
	}
	if p.Can(permResultsManage) && x.YearStatus != "closed" {
		out.Actions = resultActions(x.Status, false)
	} else {
		out.Actions = []string{}
	}
	return nil
}

// ComputeExam computes (or recomputes) an exam's results once every mark sheet is approved.
func (s *Service) ComputeExam(ctx context.Context, p *auth.Principal, examID uuid.UUID, m audit.Meta) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		if x.Status != StatusMarksEntry && x.Status != StatusComputed {
			return errNotComputable
		}
		n, err := s.workOutResults(ctx, q, p, x)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		if err := q.ResSetExamState(ctx, sqlc.ResSetExamStateParams{Status: StatusComputed, ComputedAt: &now,
			UserID: &p.UserID, TenantID: p.TenantID, ID: examID}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.results.compute", "exam", examID, &x.BranchID, nil,
			map[string]any{"students": n}, m); err != nil {
			return err
		}
		x.Status = StatusComputed
		return s.examSheet(ctx, q, p, x, uuid.Nil, uuid.Nil, &out)
	})
	return out, err
}

// workOutResults works an exam's results out from its approved marks and saves them, keeping remarks and
// publication; it changes no exam state (ComputeExam does, a recheck doesn't).
func (s *Service) workOutResults(ctx context.Context, q *sqlc.Queries, p *auth.Principal, x sqlc.ExGetRow) (int, error) {
	papers, err := q.ExPapers(ctx, sqlc.ExPapersParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return 0, err
	}
	if len(papers) == 0 {
		return 0, errNoPapers
	}
	cands, err := q.ResCandidates(ctx, sqlc.ResCandidatesParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return 0, err
	}
	sheets, err := q.ResSheetStatuses(ctx, sqlc.ResSheetStatusesParams{TenantID: p.TenantID, ExamID: x.ID})
	if err != nil {
		return 0, err
	}
	if n := pendingSheets(cands, sheets); n > 0 {
		return 0, apperr.Conflict("sheets_pending", fmt.Sprintf("%d mark %s not approved yet.", n,
			map[bool]string{true: "sheet is", false: "sheets are"}[n == 1]))
	}
	scale, err := s.scaleByID(ctx, q, p.TenantID, x.GradingScaleID)
	if err != nil {
		return 0, err
	}
	students, studentOf := examInputs(papers, cands)
	if x.ParentExamID != nil {
		// A re-exam's result is the parent result with the new marks laid over it (E5).
		if students, studentOf, err = s.reexamInputs(ctx, q, p.TenantID, x, students); err != nil {
			return 0, err
		}
	}
	if err := s.applyRules(ctx, q, p.TenantID, x.BranchID, students); err != nil {
		return 0, err
	}
	if x.ParentExamID != nil {
		noCompartment(students)
	}
	rs := computeResults(students, scale.Bands, scale.Type == "gpa")

	from, to, err := s.examPeriod(ctx, q, p.TenantID, x)
	if err != nil {
		return 0, err
	}
	att, err := s.attendance(ctx, q, p.TenantID, mapValues(studentOf), from, to)
	if err != nil {
		return 0, err
	}
	return len(rs), s.saveResults(ctx, q, p.TenantID, x.ID, uuid.Nil, rs, studentOf, att)
}

type paperKey struct{ paper, section uuid.UUID }

// pendingSheets counts paper × section sheets with students that aren't approved.
func pendingSheets(cands []sqlc.ResCandidatesRow, sheets []sqlc.ResSheetStatusesRow) int {
	approved := map[paperKey]bool{}
	for _, sh := range sheets {
		approved[paperKey{sh.ExamPaperID, sh.SectionID}] = sh.Status == "approved"
	}
	seen := map[paperKey]bool{}
	n := 0
	for _, c := range cands {
		k := paperKey{c.PaperID, c.SectionID}
		if c.SectionID == uuid.Nil || seen[k] {
			continue
		}
		seen[k] = true
		if !approved[k] {
			n++
		}
	}
	return n
}

// examInputs turns papers and candidate marks into computation input, in a stable order.
func examInputs(papers []sqlc.ExPapersRow, cands []sqlc.ResCandidatesRow) ([]calcStudent, map[uuid.UUID]uuid.UUID) {
	byPaper := map[uuid.UUID]sqlc.ExPapersRow{}
	for _, p := range papers {
		byPaper[p.ID] = p
	}
	idx := map[uuid.UUID]int{}
	students := []calcStudent{}
	studentOf := map[uuid.UUID]uuid.UUID{}
	for _, c := range cands {
		p, ok := byPaper[c.PaperID]
		if !ok {
			continue
		}
		i, ok := idx[c.EnrollmentID]
		if !ok {
			i = len(students)
			idx[c.EnrollmentID] = i
			students = append(students, calcStudent{EnrollmentID: c.EnrollmentID, ClassID: c.ClassID, SectionID: c.SectionID})
			studentOf[c.EnrollmentID] = c.StudentID
		}
		sj := calcSubject{SubjectID: p.SubjectID, Mode: p.AssessmentMode, Max: Score(p.MaxX100), Pass: Score(p.PassX100),
			Grade: c.Grade, Status: SubjectSat, Name: c.SubjectName, Medical: c.AbsenceReason == "medical"}
		switch {
		case !c.HasMark:
			sj.Status = SubjectMissing
		case c.IsExempt:
			sj.Status = SubjectExempt
		case c.IsAbsent:
			sj.Status = SubjectAbsent
		case p.AssessmentMode == "grade":
			if c.Grade == "" {
				sj.Status = SubjectMissing
			}
		case c.MarksX100 < 0:
			sj.Status = SubjectMissing
		default:
			sj.Obtained = Score(c.MarksX100)
		}
		students[i].Subjects = append(students[i].Subjects, sj)
	}
	for i := range students {
		slices.SortFunc(students[i].Subjects, func(a, b calcSubject) int { return strings.Compare(a.SubjectID.String(), b.SubjectID.String()) })
	}
	return students, studentOf
}

func mapValues(m map[uuid.UUID]uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// examPeriod is the attendance window of an exam: its term, else the year up to the exam's end (or today).
func (s *Service) examPeriod(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, x sqlc.ExGetRow) (time.Time, time.Time, error) {
	y, err := q.ExYear(ctx, sqlc.ExYearParams{TenantID: tenantID, ID: x.AcademicYearID})
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	from, to := y.StartDate.Time, y.EndDate.Time
	if x.TermID != nil {
		t, err := q.ResTerm(ctx, sqlc.ResTermParams{TenantID: tenantID, ID: *x.TermID})
		if err == nil {
			from, to = t.StartDate.Time, t.EndDate.Time
		} else if !database.IsNoRows(err) {
			return from, to, err
		}
	}
	if x.EndDate.Valid && x.EndDate.Time.Before(to) && x.TermID == nil {
		to = x.EndDate.Time
	}
	if today := s.clock.Now(); today.Before(to) {
		to = today
	}
	return from, to, nil
}

// ExamResultAction publishes, unpublishes, locks or reopens an exam's results.
func (s *Service) ExamResultAction(ctx context.Context, p *auth.Principal, examID uuid.UUID, action string, m audit.Meta) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		st, err := q.ResExamState(ctx, sqlc.ResExamStateParams{TenantID: p.TenantID, ID: examID})
		if err != nil {
			return err
		}
		to, published, err := s.nextState(x.Status, action, st.PublishedAt, false)
		if err != nil {
			return err
		}
		if err := q.ResSetExamState(ctx, sqlc.ResSetExamStateParams{Status: to, ComputedAt: st.ComputedAt,
			PublishedAt: published, UserID: &p.UserID, TenantID: p.TenantID, ID: examID}); err != nil {
			return err
		}
		if action == "publish" || action == "unpublish" {
			if err := q.ResPublish(ctx, sqlc.ResPublishParams{PublishedAt: published, TenantID: p.TenantID,
				ExamID: examID, AggregationID: uuid.Nil}); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, p, "exams.results."+action, "exam", examID, &x.BranchID,
			map[string]any{"status": x.Status}, map[string]any{"status": to}, m); err != nil {
			return err
		}
		x.Status = to
		if err := s.examSheet(ctx, q, p, x, uuid.Nil, uuid.Nil, &out); err != nil {
			return err
		}
		if action == "publish" {
			return s.notifyPublished(ctx, tx, p, "exam:"+examID.String(), out)
		}
		return nil
	})
	return out, err
}

// notifyPublished tells guardians about each student's published result.
func (s *Service) notifyPublished(ctx context.Context, tx pgx.Tx, p *auth.Principal, ref string, sheet ResultSheet) error {
	if s.notify == nil {
		return nil
	}
	notices := make([]ResultNotice, 0, len(sheet.Results))
	for _, r := range sheet.Results {
		notices = append(notices, ResultNotice{StudentID: r.StudentID, ExamName: sheet.Name, Percentage: r.Percentage.String(),
			Grade: r.Grade, Outcome: outcomeLabel[r.Result]})
	}
	return s.notify.ResultsPublished(ctx, tx, p.TenantID, ref, notices)
}

var outcomeLabel = map[string]string{"pass": "Pass", "fail": "Fail", "compartment": "Compartment", "withheld": "Withheld"}

// nextState applies a results action: compute → computed, publish, unpublish, lock, reopen (exams only).
func (s *Service) nextState(status, action string, published *time.Time, aggregation bool) (string, *time.Time, error) {
	if !slices.Contains(resultActions(status, aggregation), action) || action == "compute" {
		if status == StatusLocked {
			return "", nil, errResultsLocked
		}
		return "", nil, apperr.Conflict("invalid_transition", fmt.Sprintf("Results that are %s can't be %s.",
			strings.ReplaceAll(status, "_", " "), map[string]string{"publish": "published", "unpublish": "unpublished",
				"lock": "locked", "reopen": "reopened", "compute": "computed here"}[action]))
	}
	switch action {
	case "publish":
		now := s.clock.Now()
		return StatusPublished, &now, nil
	case "unpublish":
		return StatusComputed, nil, nil
	case "lock":
		return StatusLocked, published, nil
	default: // reopen
		return StatusMarksEntry, nil, nil
	}
}

// ── One result ──────────────────────────────────────────────────────────

func (s *Service) resultSource(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.ResSourceRow, error) {
	src, err := q.ResSource(ctx, sqlc.ResSourceParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return src, errResult
	}
	if err != nil {
		return src, err
	}
	if !p.CanAccessBranch(src.BranchID) {
		return src, errResult
	}
	return src, nil
}

func (s *Service) oneResult(ctx context.Context, q *sqlc.Queries, p *auth.Principal, src sqlc.ResSourceRow) (StudentResult, error) {
	rows, err := q.ResList(ctx, sqlc.ResListParams{TenantID: p.TenantID, ExamID: src.ExamID,
		AggregationID: src.AggregationID, ResultID: src.ID})
	if err != nil {
		return StudentResult{}, err
	}
	if len(rows) == 0 {
		return StudentResult{}, errResult
	}
	out := studentResult(rows[0])
	subs, err := q.ResSubjects(ctx, sqlc.ResSubjectsParams{TenantID: p.TenantID, ResultIds: []uuid.UUID{src.ID}})
	if err != nil {
		return out, err
	}
	for _, sj := range subs {
		out.Subjects = append(out.Subjects, resultSubject(sj))
	}
	return out, nil
}

// Result returns one student's result with its subjects.
func (s *Service) Result(ctx context.Context, p *auth.Principal, id uuid.UUID) (StudentResult, error) {
	var out StudentResult
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		src, err := s.resultSource(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.oneResult(ctx, q, p, src)
		return err
	})
	return out, err
}

// SetRemarks writes the class teacher's and/or principal's remarks on a result (not once locked).
func (s *Service) SetRemarks(ctx context.Context, p *auth.Principal, id uuid.UUID, in RemarksInput, m audit.Meta) (StudentResult, error) {
	var out StudentResult
	if errs := checkRemarks("", in.TeacherRemarks, in.PrincipalRemarks); errs != nil {
		return out, apperr.Validation(errs)
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		src, err := s.resultSource(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := s.writeRemarks(ctx, tx, q, p, src, in.TeacherRemarks, in.PrincipalRemarks, m); err != nil {
			return err
		}
		out, err = s.oneResult(ctx, q, p, src)
		return err
	})
	return out, err
}

// ── Aggregations ────────────────────────────────────────────────────────

// AggComponent is one exam of a weighted aggregation.
type AggComponent struct {
	ExamID uuid.UUID `json:"exam_id"`
	Weight Score     `json:"weight"`
}

// Aggregation combines exams into a weighted final result (e.g. 30 % mid-term + 70 % final).
type Aggregation struct {
	ID               uuid.UUID      `json:"id"`
	Name             string         `json:"name"`
	ClassIDs         []uuid.UUID    `json:"class_ids"`
	Components       []AggComponent `json:"components"`
	GradingScaleID   uuid.UUID      `json:"grading_scale_id"`
	GradingScaleName string         `json:"grading_scale_name"`
	Status           string         `json:"status"`
	ComputedAt       *time.Time     `json:"computed_at"`
	PublishedAt      *time.Time     `json:"published_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	// ReportIssueDate is printed on report cards (E7); nil = the publish date.
	ReportIssueDate *string `json:"report_issue_date"`
	// Kind is term | year | other: how it counts towards year figures and CGPA (E10).
	Kind string `json:"kind"`
}

// AggExam is an exam that can be part of an aggregation.
type AggExam struct {
	ID            uuid.UUID   `json:"id"`
	Name          string      `json:"name"`
	Status        string      `json:"status"`
	DefaultWeight *Score      `json:"default_weight"`
	ClassIDs      []uuid.UUID `json:"class_ids"`
}

// AggregationList is a year's aggregations and the exams they can combine.
type AggregationList struct {
	Items []Aggregation `json:"items"`
	Exams []AggExam     `json:"exams"`
}

// AggregationInput creates or edits an aggregation.
type AggregationInput struct {
	BranchID       uuid.UUID      `json:"branch_id"`
	AcademicYearID uuid.UUID      `json:"academic_year_id"`
	Name           string         `json:"name"`
	ClassIDs       []uuid.UUID    `json:"class_ids"`
	Components     []AggComponent `json:"components"`
	GradingScaleID *uuid.UUID     `json:"grading_scale_id"`
	// Kind is term | year | other (default other, E10).
	Kind string `json:"kind"`
}

func parseAggComponents(b []byte) []AggComponent {
	var cs []AggComponent
	_ = json.Unmarshal(b, &cs)
	if cs == nil {
		cs = []AggComponent{}
	}
	return cs
}

func aggExams(rows []sqlc.AggExamsRow) []AggExam {
	out := make([]AggExam, len(rows))
	for i, r := range rows {
		out[i] = AggExam{ID: r.ID, Name: r.Name, Status: r.Status, DefaultWeight: optScore(r.WeightX100), ClassIDs: r.ClassIds}
	}
	return out
}

// Aggregations lists a branch's aggregations for a year.
func (s *Service) Aggregations(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID) (AggregationList, error) {
	out := AggregationList{Items: []Aggregation{}, Exams: []AggExam{}}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.year(ctx, q, p, branchID, yearID); err != nil {
			return err
		}
		rows, err := q.AggList(ctx, sqlc.AggListParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out.Items = append(out.Items, Aggregation{ID: r.ID, Name: r.Name, ClassIDs: r.ClassIds,
				Components: parseAggComponents(r.Components), GradingScaleID: r.GradingScaleID,
				GradingScaleName: r.GradingScaleName, Status: r.Status, ComputedAt: r.ComputedAt,
				PublishedAt: r.PublishedAt, UpdatedAt: r.UpdatedAt, ReportIssueDate: optText(r.ReportIssueDate), Kind: r.Kind})
		}
		ex, err := q.AggExams(ctx, sqlc.AggExamsParams{TenantID: p.TenantID, BranchID: branchID, AcademicYearID: yearID})
		out.Exams = aggExams(ex)
		return err
	})
	return out, err
}

func (s *Service) aggregation(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.AggGetRow, error) {
	a, err := q.AggGet(ctx, sqlc.AggGetParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return a, errAggregation
	}
	if err != nil {
		return a, err
	}
	if !p.CanAccessBranch(a.BranchID) {
		return a, errAggregation
	}
	return a, nil
}

func aggregationOf(a sqlc.AggGetRow) Aggregation {
	return Aggregation{ID: a.ID, Name: a.Name, ClassIDs: a.ClassIds, Components: parseAggComponents(a.Components),
		GradingScaleID: a.GradingScaleID, GradingScaleName: a.GradingScaleName, Status: a.Status,
		ComputedAt: a.ComputedAt, PublishedAt: a.PublishedAt, UpdatedAt: a.UpdatedAt,
		ReportIssueDate: optText(a.ReportIssueDate), Kind: a.Kind}
}

// validateAggregation checks names, classes, components (weights add up to 100 %) and that every class sits at
// least one of the exams.
func validateAggregation(in *AggregationInput, exams []sqlc.AggExamsRow, classes []uuid.UUID) []apperr.FieldError {
	var errs []apperr.FieldError
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		errs = append(errs, fe("name", "required", "Name the result (up to 80 characters)."))
	}
	if len(in.ClassIDs) == 0 {
		errs = append(errs, fe("class_ids", "required", "Pick at least one class."))
	}
	if in.Kind == "" {
		in.Kind = KindOther
	}
	if !slices.Contains(aggKinds, in.Kind) {
		errs = append(errs, fe("kind", "oneof", "Choose term, year or other."))
	}
	seen := map[uuid.UUID]bool{}
	for i, c := range in.ClassIDs {
		if seen[c] || !slices.Contains(classes, c) {
			errs = append(errs, fe(fmt.Sprintf("class_ids[%d]", i), "invalid", "Pick classes of this branch, once each."))
		}
		seen[c] = true
	}
	if len(in.Components) == 0 {
		errs = append(errs, fe("components", "required", "Add the exams to combine."))
	}
	var total Score
	covered := map[uuid.UUID]bool{}
	seenExam := map[uuid.UUID]bool{}
	for i, c := range in.Components {
		f := fmt.Sprintf("components[%d]", i)
		j := slices.IndexFunc(exams, func(x sqlc.AggExamsRow) bool { return x.ID == c.ExamID })
		if j < 0 || seenExam[c.ExamID] {
			errs = append(errs, fe(f+".exam_id", "invalid", "Pick exams of this branch and year, once each."))
			continue
		}
		seenExam[c.ExamID] = true
		if c.Weight <= 0 || c.Weight > 10000 {
			errs = append(errs, fe(f+".weight", "range", "Weights run from 0.01 to 100."))
		}
		total += c.Weight
		for _, cl := range exams[j].ClassIds {
			covered[cl] = true
		}
	}
	if len(in.Components) > 0 && total != 10000 {
		errs = append(errs, fe("components", "weights", fmt.Sprintf("Weights must add up to 100 (now %s).", total)))
	}
	for i, c := range in.ClassIDs {
		if len(in.Components) > 0 && !covered[c] && slices.Contains(classes, c) {
			errs = append(errs, fe(fmt.Sprintf("class_ids[%d]", i), "no_exam", "None of the exams include this class."))
		}
	}
	return errs
}

// SaveAggregation creates (id == Nil) or edits an aggregation; editing a computed one makes its results stale.
func (s *Service) SaveAggregation(ctx context.Context, p *auth.Principal, id uuid.UUID, in AggregationInput, m audit.Meta) (Aggregation, error) {
	var out Aggregation
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		var before *Aggregation
		if id != uuid.Nil {
			a, err := s.aggregation(ctx, q, p, id)
			if err != nil {
				return err
			}
			if a.Status == StatusPublished || a.Status == StatusLocked {
				return errAggPublished
			}
			b := aggregationOf(a)
			before = &b
			in.BranchID, in.AcademicYearID = a.BranchID, a.AcademicYearID
		}
		y, err := s.year(ctx, q, p, in.BranchID, in.AcademicYearID)
		if err != nil {
			return err
		}
		if y.Status == "closed" {
			return errYearClosed
		}
		exams, err := q.AggExams(ctx, sqlc.AggExamsParams{TenantID: p.TenantID, BranchID: in.BranchID, AcademicYearID: in.AcademicYearID})
		if err != nil {
			return err
		}
		classes, err := q.ExClassesByIDs(ctx, sqlc.ExClassesByIDsParams{TenantID: p.TenantID, BranchID: in.BranchID, Ids: in.ClassIDs})
		if err != nil {
			return err
		}
		if errs := validateAggregation(&in, exams, classes); errs != nil {
			return apperr.Validation(errs)
		}
		scaleID := uuid.Nil
		if in.GradingScaleID != nil {
			if _, err := s.scaleByID(ctx, q, p.TenantID, *in.GradingScaleID); err != nil {
				return apperr.Validation([]apperr.FieldError{fe("grading_scale_id", "invalid", "Pick a grading scale.")})
			}
			scaleID = *in.GradingScaleID
		} else {
			if err := s.ensureDefaults(ctx, q, p); err != nil {
				return err
			}
			if scaleID, err = q.ExDefaultScale(ctx, p.TenantID); err != nil {
				return err
			}
		}
		comps, _ := json.Marshal(in.Components)
		if id == uuid.Nil {
			id = newID()
			err = q.AggInsert(ctx, sqlc.AggInsertParams{ID: id, TenantID: p.TenantID, BranchID: in.BranchID,
				AcademicYearID: in.AcademicYearID, Name: in.Name, ClassIds: in.ClassIDs, Components: comps,
				GradingScaleID: scaleID, Kind: in.Kind, UserID: &p.UserID})
		} else {
			err = q.AggUpdate(ctx, sqlc.AggUpdateParams{Name: in.Name, ClassIds: in.ClassIDs, Components: comps,
				GradingScaleID: scaleID, Kind: in.Kind, UserID: &p.UserID, TenantID: p.TenantID, ID: id})
		}
		if dup(err) {
			return errNameTaken
		}
		if err != nil {
			return err
		}
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		out = aggregationOf(a)
		action := "exams.aggregation.create"
		if before != nil {
			action = "exams.aggregation.update"
		}
		var b any
		if before != nil {
			b = before
		}
		return s.audit(ctx, tx, p, action, "result_aggregation", id, &in.BranchID, b, out, m)
	})
	return out, err
}

// DeleteAggregation removes an unpublished aggregation and its results.
func (s *Service) DeleteAggregation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.Status == StatusPublished || a.Status == StatusLocked {
			return errAggPublished
		}
		if err := q.AggDelete(ctx, sqlc.AggDeleteParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.aggregation.delete", "result_aggregation", id, &a.BranchID, aggregationOf(a), nil, m)
	})
}

// AggregationResults returns an aggregation's results, optionally for one class or section.
func (s *Service) AggregationResults(ctx context.Context, p *auth.Principal, id, classID, sectionID uuid.UUID) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		return s.aggSheet(ctx, q, p, a, classID, sectionID, &out)
	})
	return out, err
}

func (s *Service) aggSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, a sqlc.AggGetRow, classID, sectionID uuid.UUID, out *ResultSheet) error {
	*out = ResultSheet{Source: "aggregation", ID: a.ID, Name: a.Name, Status: a.Status, ComputedAt: a.ComputedAt,
		PublishedAt: a.PublishedAt, ReportIssueDate: optText(a.ReportIssueDate)}
	if err := s.resultSheet(ctx, q, p.TenantID, uuid.Nil, a.ID, classID, sectionID, out); err != nil {
		return err
	}
	out.Stale = a.Status == "draft" && a.ComputedAt != nil
	out.Actions = []string{}
	if p.Can(permResultsManage) && a.YearStatus != "closed" {
		out.Actions = resultActions(a.Status, true)
	}
	return nil
}

// ComputeAggregation combines its exams' computed results by weight (D036).
func (s *Service) ComputeAggregation(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.YearStatus == "closed" {
			return errYearClosed
		}
		if a.Status != "draft" && a.Status != StatusComputed {
			return apperr.Conflict("not_computable", "Unpublish the result before computing it again.")
		}
		comps := parseAggComponents(a.Components)
		exams, err := q.AggExams(ctx, sqlc.AggExamsParams{TenantID: p.TenantID, BranchID: a.BranchID, AcademicYearID: a.AcademicYearID})
		if err != nil {
			return err
		}
		classesOf := map[uuid.UUID][]uuid.UUID{}
		examIDs := make([]uuid.UUID, len(comps))
		for i, c := range comps {
			examIDs[i] = c.ExamID
			j := slices.IndexFunc(exams, func(x sqlc.AggExamsRow) bool { return x.ID == c.ExamID })
			if j < 0 {
				return apperr.Conflict("component_missing", "An exam in this result was deleted; edit the result.")
			}
			if !slices.Contains([]string{StatusComputed, StatusPublished, StatusLocked}, exams[j].Status) {
				return apperr.Conflict("component_not_computed", fmt.Sprintf("Compute the results of %s first.", exams[j].Name))
			}
			classesOf[c.ExamID] = exams[j].ClassIds
		}
		ens, err := q.AggEnrollments(ctx, sqlc.AggEnrollmentsParams{TenantID: p.TenantID, AcademicYearID: a.AcademicYearID, ClassIds: a.ClassIds})
		if err != nil {
			return err
		}
		res, err := q.AggComponentResults(ctx, sqlc.AggComponentResultsParams{TenantID: p.TenantID, ExamIds: examIDs})
		if err != nil {
			return err
		}
		subs, err := q.AggComponentSubjects(ctx, sqlc.AggComponentSubjectsParams{TenantID: p.TenantID, ExamIds: examIDs})
		if err != nil {
			return err
		}
		scale, err := s.scaleByID(ctx, q, p.TenantID, a.GradingScaleID)
		if err != nil {
			return err
		}
		students, studentOf := aggInputs(comps, classesOf, ens, res, subs)
		if err := s.applyRules(ctx, q, p.TenantID, a.BranchID, students); err != nil {
			return err
		}
		rs := computeResults(students, scale.Bands, scale.Type == "gpa")
		to := a.YearEnd.Time
		if now := s.clock.Now(); now.Before(to) {
			to = now
		}
		att, err := s.attendance(ctx, q, p.TenantID, mapValues(studentOf), a.YearStart.Time, to)
		if err != nil {
			return err
		}
		if err := s.saveResults(ctx, q, p.TenantID, uuid.Nil, id, rs, studentOf, att); err != nil {
			return err
		}
		now := s.clock.Now()
		if err := q.AggSetState(ctx, sqlc.AggSetStateParams{Status: StatusComputed, ComputedAt: &now, UserID: &p.UserID,
			TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.aggregation.compute", "result_aggregation", id, &a.BranchID, nil,
			map[string]any{"students": len(rs)}, m); err != nil {
			return err
		}
		if a, err = s.aggregation(ctx, q, p, id); err != nil {
			return err
		}
		return s.aggSheet(ctx, q, p, a, uuid.Nil, uuid.Nil, &out)
	})
	return out, err
}

type enrollmentExam struct{ exam, enrollment uuid.UUID }

// aggInputs weights each student's component results (only the exams their class sits). The overall percentage
// is the weighted mean of the exams' percentages; a subject's percentage and pass mark are weighted over the
// exams it was sat in (exempt papers drop out). A missing or withheld component withholds the result.
func aggInputs(comps []AggComponent, classesOf map[uuid.UUID][]uuid.UUID, ens []sqlc.AggEnrollmentsRow,
	res []sqlc.AggComponentResultsRow, subs []sqlc.AggComponentSubjectsRow) ([]calcStudent, map[uuid.UUID]uuid.UUID) {
	results := map[enrollmentExam]sqlc.AggComponentResultsRow{}
	for _, r := range res {
		results[enrollmentExam{r.ExamID, r.EnrollmentID}] = r
	}
	subjects := map[enrollmentExam][]sqlc.AggComponentSubjectsRow{}
	for _, sj := range subs {
		k := enrollmentExam{sj.ExamID, sj.EnrollmentID}
		subjects[k] = append(subjects[k], sj)
	}
	students := make([]calcStudent, 0, len(ens))
	studentOf := map[uuid.UUID]uuid.UUID{}
	for _, en := range ens {
		st := calcStudent{EnrollmentID: en.EnrollmentID, ClassID: en.ClassID, SectionID: en.SectionID}
		studentOf[en.EnrollmentID] = en.StudentID
		var pcts, weights []Score
		type subAcc struct {
			mode         string
			name         string
			pcts, passes []Score
			weights      []Score
			grade        string
			sat          bool
		}
		acc := map[uuid.UUID]*subAcc{}
		order := []uuid.UUID{}
		applicable := 0
		for _, c := range comps {
			if !slices.Contains(classesOf[c.ExamID], en.ClassID) {
				continue
			}
			applicable++
			k := enrollmentExam{c.ExamID, en.EnrollmentID}
			r, ok := results[k]
			if !ok || r.Result == ResultWithheld {
				st.Withheld = true
				continue
			}
			if r.MaxX100 > 0 {
				pcts, weights = append(pcts, Score(r.PctX100)), append(weights, c.Weight)
			}
			for _, sj := range subjects[k] {
				a, ok := acc[sj.SubjectID]
				if !ok {
					a = &subAcc{mode: sj.Mode, name: sj.SubjectName}
					acc[sj.SubjectID] = a
					order = append(order, sj.SubjectID)
				}
				switch {
				case sj.Mode == "grade":
					if sj.Grade != "" {
						a.grade = sj.Grade
					}
					a.sat = a.sat || sj.Status == SubjectSat
				case sj.Status == SubjectSat || sj.Status == SubjectAbsent:
					a.pcts = append(a.pcts, Score(max(sj.PctX100, 0)))
					a.passes = append(a.passes, Score(max(sj.PassPctX100, 0)))
					a.weights = append(a.weights, c.Weight)
					a.sat = a.sat || sj.Status == SubjectSat
				}
			}
		}
		if applicable == 0 {
			continue
		}
		overall := weighted(pcts, weights)
		st.Overall = &overall
		slices.SortFunc(order, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
		for _, sid := range order {
			a := acc[sid]
			sj := calcSubject{SubjectID: sid, Mode: a.mode, Status: SubjectSat, Name: a.name}
			switch {
			case a.mode == "grade":
				sj.Grade = a.grade
				if a.grade == "" {
					sj.Status = SubjectExempt
				}
			case len(a.weights) == 0:
				sj.Status = SubjectExempt
			default:
				sj.Obtained, sj.Max, sj.Pass = weighted(a.pcts, a.weights), 10000, weighted(a.passes, a.weights)
				if !a.sat {
					sj.Status = SubjectAbsent
				}
			}
			st.Subjects = append(st.Subjects, sj)
		}
		students = append(students, st)
	}
	return students, studentOf
}

// AggregationAction publishes, unpublishes or locks an aggregation's results.
func (s *Service) AggregationAction(ctx context.Context, p *auth.Principal, id uuid.UUID, action string, m audit.Meta) (ResultSheet, error) {
	var out ResultSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		a, err := s.aggregation(ctx, q, p, id)
		if err != nil {
			return err
		}
		if a.YearStatus == "closed" {
			return errYearClosed
		}
		to, published, err := s.nextState(a.Status, action, a.PublishedAt, true)
		if err != nil {
			return err
		}
		if err := q.AggSetState(ctx, sqlc.AggSetStateParams{Status: to, ComputedAt: a.ComputedAt, PublishedAt: published,
			UserID: &p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if action == "publish" || action == "unpublish" {
			if err := q.ResPublish(ctx, sqlc.ResPublishParams{PublishedAt: published, TenantID: p.TenantID,
				ExamID: uuid.Nil, AggregationID: id}); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, p, "exams.aggregation."+action, "result_aggregation", id, &a.BranchID,
			map[string]any{"status": a.Status}, map[string]any{"status": to}, m); err != nil {
			return err
		}
		if a, err = s.aggregation(ctx, q, p, id); err != nil {
			return err
		}
		if err := s.aggSheet(ctx, q, p, a, uuid.Nil, uuid.Nil, &out); err != nil {
			return err
		}
		if action == "publish" {
			return s.notifyPublished(ctx, tx, p, "aggregation:"+id.String(), out)
		}
		return nil
	})
	return out, err
}
