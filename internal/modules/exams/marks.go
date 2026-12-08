package exams

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Sheet statuses (mark_sheets.status).
const (
	SheetDraft     = "draft"
	SheetSubmitted = "submitted"
	SheetApproved  = "approved"
)

// StudentMark is one row of a mark sheet.
type StudentMark struct {
	EnrollmentID     uuid.UUID        `json:"enrollment_id"`
	StudentID        uuid.UUID        `json:"student_id"`
	FullName         string           `json:"full_name"`
	AdmissionNo      string           `json:"admission_no"`
	RollNo           string           `json:"roll_no"`
	EnrollmentStatus string           `json:"enrollment_status"`
	Entered          bool             `json:"entered"`
	Marks            *Score           `json:"marks_obtained"`
	Components       map[string]Score `json:"component_marks"`
	Grade            string           `json:"grade"`
	Percentage       *Score           `json:"percentage"`
	Passed           *bool            `json:"passed"`
	IsAbsent         bool             `json:"is_absent"`
	IsExempt         bool             `json:"is_exempt"`
	AbsenceReason    string           `json:"absence_reason"`
	Remarks          string           `json:"remarks"`
	Version          int32            `json:"version"`
}

// SheetSummary are the live figures of a sheet.
type SheetSummary struct {
	Students int    `json:"students"`
	Entered  int    `json:"entered"`
	Absent   int    `json:"absent"`
	Exempt   int    `json:"exempt"`
	Passed   int    `json:"passed"`
	Failed   int    `json:"failed"`
	Average  *Score `json:"average"`
	Highest  *Score `json:"highest"`
	Lowest   *Score `json:"lowest"`
}

// MarkSheet is a paper's marks for one section.
type MarkSheet struct {
	Exam struct {
		ID     uuid.UUID `json:"id"`
		Name   string    `json:"name"`
		Status string    `json:"status"`
	} `json:"exam"`
	Paper struct {
		ID             uuid.UUID   `json:"id"`
		ClassID        uuid.UUID   `json:"class_id"`
		ClassName      string      `json:"class_name"`
		SubjectID      uuid.UUID   `json:"subject_id"`
		SubjectName    string      `json:"subject_name"`
		AssessmentMode string      `json:"assessment_mode"`
		Date           *Date       `json:"date"`
		MaxMarks       Score       `json:"max_marks"`
		PassMarks      Score       `json:"pass_marks"`
		Components     []Component `json:"components"`
	} `json:"paper"`
	Section         IDName     `json:"section"`
	Status          string     `json:"status"`
	SubmittedAt     *time.Time `json:"submitted_at"`
	SubmittedByName string     `json:"submitted_by_name"`
	ApprovedAt      *time.Time `json:"approved_at"`
	ApprovedByName  string     `json:"approved_by_name"`
	ReturnedReason  string     `json:"returned_reason"`
	Editable        bool       `json:"editable"`
	EditBlock       string     `json:"edit_block"` // why not editable: marks_closed, sheet_submitted, sheet_approved, academic_year_closed
	CanSubmit       bool       `json:"can_submit"`
	CanApprove      bool       `json:"can_approve"`
	// E2: the exam's marks deadline; an open unlock request (or the note on a declined one); moderation rights.
	MarksDueOn       *Date         `json:"marks_due_on"`
	Overdue          bool          `json:"overdue"`
	SubmittedLate    bool          `json:"submitted_late"`
	Unlock           *UnlockState  `json:"unlock"`
	UnlockDeclined   string        `json:"unlock_declined"`
	CanRequestUnlock bool          `json:"can_request_unlock"`
	CanModerate      bool          `json:"can_moderate"`
	Grades           []Band        `json:"grades"`
	Students         []StudentMark `json:"students"`
	Summary          SheetSummary  `json:"summary"`
}

// UnlockState is an open request to reopen a submitted or approved sheet.
type UnlockState struct {
	RequestedAt     time.Time `json:"requested_at"`
	RequestedByName string    `json:"requested_by_name"`
	Reason          string    `json:"reason"`
}

// sheetCtx is everything loaded to read or change a sheet.
type sheetCtx struct {
	paper    sqlc.ExPaperRow
	section  sqlc.ExSectionRow
	sheet    sqlc.ExSheetRow
	hasSheet bool
	teaches  bool
	bands    []Band
	rules    PaperRules
}

func (s *Service) loadSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, paperID, sectionID uuid.UUID) (sheetCtx, error) {
	var c sheetCtx
	var err error
	c.paper, err = q.ExPaper(ctx, sqlc.ExPaperParams{TenantID: p.TenantID, ID: paperID})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(c.paper.BranchID)) {
		return c, errPaper
	}
	if err != nil {
		return c, err
	}
	c.section, err = q.ExSection(ctx, sqlc.ExSectionParams{TenantID: p.TenantID, ID: sectionID})
	if database.IsNoRows(err) || (err == nil && (c.section.ClassID != c.paper.ClassID || c.section.AcademicYearID != c.paper.AcademicYearID)) {
		return c, errSection
	}
	if err != nil {
		return c, err
	}
	c.teaches, err = q.ExTeaches(ctx, sqlc.ExTeachesParams{TenantID: p.TenantID, SectionID: sectionID,
		SubjectID: c.paper.SubjectID, UserID: &p.UserID})
	if err != nil {
		return c, err
	}
	if !c.teaches && !p.Can(permApprove) && !p.Can(permManage) {
		return c, errNotYours
	}
	c.sheet, err = q.ExSheet(ctx, sqlc.ExSheetParams{TenantID: p.TenantID, ExamPaperID: paperID, SectionID: sectionID})
	switch {
	case database.IsNoRows(err):
		c.sheet = sqlc.ExSheetRow{Status: SheetDraft}
	case err != nil:
		return c, err
	default:
		c.hasSheet = true
	}
	scales, err := s.scales(ctx, q, p.TenantID)
	if err != nil {
		return c, err
	}
	for _, sc := range scales {
		if sc.ID == c.paper.GradingScaleID {
			c.bands = sc.Bands
		}
	}
	c.rules = PaperRules{Max: Score(c.paper.MaxX100), Components: parseComponents(c.paper.Components),
		GradeMode: c.paper.AssessmentMode == "grade"}
	for _, b := range c.bands {
		c.rules.Grades = append(c.rules.Grades, b.Grade)
	}
	return c, nil
}

// editBlock says why the user can't change the sheet ("" = they can).
func (c sheetCtx) editBlock(p *auth.Principal) string {
	switch {
	case c.paper.YearStatus == "closed":
		return "academic_year_closed"
	case !marksOpen(c.paper.ExamStatus):
		return "marks_closed"
	case c.sheet.Status == SheetApproved:
		return "sheet_approved"
	case c.sheet.Status == SheetSubmitted && !p.Can(permApprove):
		return "sheet_submitted"
	case !c.teaches && !p.Can(permApprove):
		return "not_your_section"
	}
	return ""
}

var blockErr = map[string]error{
	"academic_year_closed": errYearClosed, "marks_closed": errMarksClosed, "sheet_approved": errSheetApproved,
	"sheet_submitted": errSheetSubmit, "not_your_section": errNotYours,
}

// pct is marks as a percentage of max, in hundredths, rounded half up.
func pct(marks, max Score) Score {
	if max <= 0 {
		return 0
	}
	return Score((int64(marks)*10000 + int64(max)/2) / int64(max))
}

func (s *Service) buildSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, c sheetCtx) (MarkSheet, error) {
	var out MarkSheet
	out.Exam.ID, out.Exam.Name, out.Exam.Status = c.paper.ExamID, c.paper.ExamName, c.paper.ExamStatus
	out.Paper.ID, out.Paper.ClassID, out.Paper.ClassName = c.paper.ID, c.paper.ClassID, c.paper.ClassName
	out.Paper.SubjectID, out.Paper.SubjectName, out.Paper.AssessmentMode = c.paper.SubjectID, c.paper.SubjectName, c.paper.AssessmentMode
	out.Paper.Date, out.Paper.MaxMarks, out.Paper.PassMarks = dateOf(c.paper.Date), Score(c.paper.MaxX100), Score(c.paper.PassX100)
	out.Paper.Components = c.rules.Components
	out.Section = IDName{ID: c.section.ID, Name: c.section.Name}
	out.Status, out.SubmittedAt, out.ApprovedAt = c.sheet.Status, c.sheet.SubmittedAt, c.sheet.ApprovedAt
	out.SubmittedByName, out.ApprovedByName, out.ReturnedReason = c.sheet.SubmittedByName, c.sheet.ApprovedByName, c.sheet.ReturnedReason
	out.EditBlock = c.editBlock(p)
	out.Editable = out.EditBlock == ""
	out.CanApprove = p.Can(permApprove) && c.paper.YearStatus != "closed"
	open := c.paper.YearStatus != "closed" && marksOpen(c.paper.ExamStatus)
	out.CanModerate = p.Can(permApprove) && open && c.paper.AssessmentMode != "grade"
	out.MarksDueOn = dateOf(c.paper.MarksDueOn)
	today, loc := s.today(ctx, q, p.TenantID)
	out.Overdue, out.SubmittedLate = deadlineFlags(c.paper.MarksDueOn, c.sheet.Status, c.sheet.SubmittedAt, today, loc)
	if c.sheet.UnlockRequestedAt != nil {
		out.Unlock = &UnlockState{RequestedAt: *c.sheet.UnlockRequestedAt, RequestedByName: c.sheet.UnlockRequestedByName,
			Reason: c.sheet.UnlockReason}
	}
	out.UnlockDeclined = c.sheet.UnlockDeclined
	out.CanRequestUnlock = c.teaches && open && c.hasSheet && c.sheet.Status != SheetDraft && out.Unlock == nil
	out.CanSubmit = out.Editable && c.sheet.Status == SheetDraft
	out.Grades = c.bands
	if out.Grades == nil {
		out.Grades = []Band{}
	}
	rows, err := q.ExRoster(ctx, sqlc.ExRosterParams{TenantID: p.TenantID, ExamPaperID: c.paper.ID, SectionID: c.section.ID,
		AcademicYearID: c.paper.AcademicYearID})
	if err != nil {
		return out, err
	}
	out.Students = make([]StudentMark, len(rows))
	var sum int64
	var scored int
	for i, r := range rows {
		sm := StudentMark{EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName, AdmissionNo: r.AdmissionNo,
			RollNo: r.RollNo, EnrollmentStatus: r.EnrollmentStatus, Entered: r.MarkID != uuid.Nil, Marks: optScore(r.MarksX100),
			Grade: r.Grade, IsAbsent: r.IsAbsent, IsExempt: r.IsExempt, AbsenceReason: r.AbsenceReason, Remarks: r.Remarks, Version: r.Version}
		if len(r.ComponentMarks) > 0 && string(r.ComponentMarks) != "null" {
			_ = json.Unmarshal(r.ComponentMarks, &sm.Components)
		}
		in := MarkInput{Marks: sm.Marks, Grade: sm.Grade, IsAbsent: sm.IsAbsent, IsExempt: sm.IsExempt}
		if sm.Entered && in.complete(c.rules.GradeMode) {
			out.Summary.Entered++
		}
		switch {
		case sm.IsAbsent:
			out.Summary.Absent++
		case sm.IsExempt:
			out.Summary.Exempt++
		case sm.Marks != nil && !c.rules.GradeMode:
			pc := pct(*sm.Marks, c.rules.Max)
			sm.Percentage = &pc
			if b, ok := gradeFor(c.bands, pc); ok {
				sm.Grade = b.Grade
			}
			passed := *sm.Marks >= Score(c.paper.PassX100)
			sm.Passed = &passed
			if passed {
				out.Summary.Passed++
			} else {
				out.Summary.Failed++
			}
			sum += int64(*sm.Marks)
			scored++
			if out.Summary.Highest == nil || *sm.Marks > *out.Summary.Highest {
				v := *sm.Marks
				out.Summary.Highest = &v
			}
			if out.Summary.Lowest == nil || *sm.Marks < *out.Summary.Lowest {
				v := *sm.Marks
				out.Summary.Lowest = &v
			}
		case c.rules.GradeMode && sm.Grade != "":
			for _, b := range c.bands {
				if b.Grade == sm.Grade {
					passed := !b.IsFail
					sm.Passed = &passed
					if passed {
						out.Summary.Passed++
					} else {
						out.Summary.Failed++
					}
				}
			}
		}
		out.Students[i] = sm
	}
	out.Summary.Students = len(rows)
	if scored > 0 {
		avg := Score((sum + int64(scored)/2) / int64(scored))
		out.Summary.Average = &avg
	}
	return out, nil
}

// Sheet returns a paper's marks for a section.
func (s *Service) Sheet(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID) (MarkSheet, error) {
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		out, err = s.buildSheet(ctx, q, p, c)
		return err
	})
	return out, err
}

func (s *Service) setSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, c sheetCtx, status string, reason *string) error {
	now := s.clock.Now()
	arg := sqlc.ExUpsertSheetParams{ID: newID(), TenantID: p.TenantID, ExamPaperID: c.paper.ID, SectionID: c.section.ID,
		Status: status, ReturnedReason: reason}
	switch status {
	case SheetSubmitted:
		arg.SubmittedBy, arg.SubmittedAt = &p.UserID, &now
	case SheetApproved:
		arg.SubmittedAt, arg.ApprovedBy, arg.ApprovedAt = c.sheet.SubmittedAt, &p.UserID, &now
	}
	return q.ExUpsertSheet(ctx, arg)
}

// SaveMarks writes entries on a sheet (blank entries clear a student's mark) and optionally submits it.
func (s *Service) SaveMarks(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, records []MarkInput,
	submit bool, m audit.Meta) (MarkSheet, error) {
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		if b := c.editBlock(p); b != "" {
			return blockErr[b]
		}
		before, err := s.buildSheet(ctx, q, p, c)
		if err != nil {
			return err
		}
		onSheet := map[uuid.UUID]StudentMark{}
		for _, st := range before.Students {
			onSheet[st.EnrollmentID] = st
		}
		var errs []apperr.FieldError
		up := sqlc.ExUpsertMarksParams{TenantID: p.TenantID, ExamPaperID: paperID, UserID: &p.UserID}
		var clear []uuid.UUID
		seen := map[uuid.UUID]bool{}
		for i, r := range records {
			f := fmt.Sprintf("records[%d]", i)
			eid, perr := uuid.Parse(r.EnrollmentID)
			if _, ok := onSheet[eid]; perr != nil || !ok {
				errs = append(errs, fe(f+".enrollment_id", "not_on_sheet", "This student doesn't sit the paper in this section."))
				continue
			}
			if seen[eid] {
				errs = append(errs, fe(f+".enrollment_id", "duplicate", "This student appears twice."))
				continue
			}
			seen[eid] = true
			if r.blank() {
				clear = append(clear, eid)
				continue
			}
			n, fes := normalize(f, c.rules, r)
			if fes != nil {
				errs = append(errs, fes...)
				continue
			}
			comps := ""
			if len(n.Components) > 0 {
				b, _ := json.Marshal(n.Components)
				comps = string(b)
			}
			up.Ids = append(up.Ids, newID())
			up.EnrollmentIds = append(up.EnrollmentIds, eid)
			up.MarksX100 = append(up.MarksX100, scoreOr(n.Marks, -1))
			up.ComponentMarks = append(up.ComponentMarks, comps)
			up.Grades = append(up.Grades, n.Grade)
			up.IsAbsent = append(up.IsAbsent, n.IsAbsent)
			up.IsExempt = append(up.IsExempt, n.IsExempt)
			up.Remarks = append(up.Remarks, n.Remarks)
			up.AbsenceReasons = append(up.AbsenceReasons, n.AbsenceReason)
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if len(clear) > 0 {
			if err := q.ExDeleteMarks(ctx, sqlc.ExDeleteMarksParams{TenantID: p.TenantID, ExamPaperID: paperID, EnrollmentIds: clear}); err != nil {
				return err
			}
		}
		if len(up.Ids) > 0 {
			if err := q.ExUpsertMarks(ctx, up); err != nil {
				return err
			}
		}
		if !c.hasSheet {
			if err := s.setSheet(ctx, q, p, c, SheetDraft, nil); err != nil {
				return err
			}
		}
		if out, err = s.buildSheet(ctx, q, p, c); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.marks.save", "exam_paper", paperID, &c.paper.BranchID, nil,
			map[string]any{"section_id": sectionID, "saved": len(up.Ids), "cleared": len(clear)}, m); err != nil {
			return err
		}
		if submit && c.sheet.Status == SheetDraft {
			return s.submit(ctx, tx, q, p, c, out, m, &out)
		}
		return nil
	})
	return out, err
}

func (s *Service) submit(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, c sheetCtx, cur MarkSheet,
	m audit.Meta, out *MarkSheet) error {
	if missing := cur.Summary.Students - cur.Summary.Entered; missing > 0 {
		return apperr.Conflict("marks_incomplete",
			fmt.Sprintf("%d %s no marks yet. Mark them absent or exempt if they didn't sit the paper.", missing,
				map[bool]string{true: "student has", false: "students have"}[missing == 1]))
	}
	if cur.Summary.Students == 0 {
		return apperr.Conflict("no_students", "No students sit this paper in the section.")
	}
	if err := s.setSheet(ctx, q, p, c, SheetSubmitted, nil); err != nil {
		return err
	}
	c.sheet.Status = SheetSubmitted
	fresh, err := q.ExSheet(ctx, sqlc.ExSheetParams{TenantID: p.TenantID, ExamPaperID: c.paper.ID, SectionID: c.section.ID})
	if err != nil {
		return err
	}
	c.sheet, c.hasSheet = fresh, true
	if *out, err = s.buildSheet(ctx, q, p, c); err != nil {
		return err
	}
	return s.audit(ctx, tx, p, "exams.marks.submit", "exam_paper", c.paper.ID, &c.paper.BranchID, nil,
		map[string]any{"section_id": c.section.ID}, m)
}

// Submit sends a complete draft sheet for approval.
func (s *Service) Submit(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, m audit.Meta) (MarkSheet, error) {
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		if b := c.editBlock(p); b != "" {
			return blockErr[b]
		}
		if c.sheet.Status != SheetDraft {
			return errSheetSubmit
		}
		cur, err := s.buildSheet(ctx, q, p, c)
		if err != nil {
			return err
		}
		return s.submit(ctx, tx, q, p, c, cur, m, &out)
	})
	return out, err
}

// Approve locks a submitted sheet; Return sends a submitted or approved sheet back to draft with a reason.
func (s *Service) Approve(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, m audit.Meta) (MarkSheet, error) {
	return s.moderate(ctx, p, paperID, sectionID, SheetApproved, "", m)
}

// Return sends a sheet back to the teacher.
func (s *Service) Return(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, reason string, m audit.Meta) (MarkSheet, error) {
	return s.moderate(ctx, p, paperID, sectionID, SheetDraft, reason, m)
}

func (s *Service) moderate(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, to, reason string, m audit.Meta) (MarkSheet, error) {
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		if c.paper.YearStatus == "closed" {
			return errYearClosed
		}
		var rsn *string
		switch to {
		case SheetApproved:
			if c.sheet.Status != SheetSubmitted {
				return apperr.Conflict("not_submitted", "Only submitted mark sheets can be approved.")
			}
		case SheetDraft:
			if c.sheet.Status == SheetDraft {
				return apperr.Conflict("not_submitted", "This mark sheet is already a draft.")
			}
			reason = strings.TrimSpace(reason)
			rsn = &reason
		}
		if err := s.setSheet(ctx, q, p, c, to, rsn); err != nil {
			return err
		}
		if c.sheet, err = q.ExSheet(ctx, sqlc.ExSheetParams{TenantID: p.TenantID, ExamPaperID: paperID, SectionID: sectionID}); err != nil {
			return err
		}
		if out, err = s.buildSheet(ctx, q, p, c); err != nil {
			return err
		}
		action := map[string]string{SheetApproved: "exams.marks.approve", SheetDraft: "exams.marks.return"}[to]
		return s.audit(ctx, tx, p, action, "exam_paper", paperID, &c.paper.BranchID, nil,
			map[string]any{"section_id": sectionID, "reason": reason}, m)
	})
	return out, err
}

// ApproveAll approves every submitted sheet of an exam; returns the exam with fresh progress.
func (s *Service) ApproveAll(ctx context.Context, p *auth.Principal, examID uuid.UUID, m audit.Meta) (ExamDetail, error) {
	var out ExamDetail
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		ids, err := q.ExSubmittedSheets(ctx, sqlc.ExSubmittedSheetsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := q.ExApproveSheets(ctx, sqlc.ExApproveSheetsParams{TenantID: p.TenantID, Ids: ids, UserID: &p.UserID}); err != nil {
				return err
			}
		}
		if out, err = s.detail(ctx, q, p, x); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.approve_all", "exam", examID, &x.BranchID, nil,
			map[string]any{"approved": len(ids)}, m)
	})
	return out, err
}

// Sheets lists mark sheets for a branch's year: every sheet for approvers and managers unless mine, else the
// sections and subjects the user teaches.
func (s *Service) Sheets(ctx context.Context, p *auth.Principal, branchID, yearID uuid.UUID, mine bool) ([]SheetProgress, error) {
	var out []SheetProgress
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := s.year(ctx, q, p, branchID, yearID); err != nil {
			return err
		}
		user := uuid.Nil
		if mine || (!p.Can(permApprove) && !p.Can(permManage)) {
			user = p.UserID
		}
		var err error
		out, err = s.sheets(ctx, q, p.TenantID, branchID, yearID, uuid.Nil, user)
		return err
	})
	return out, err
}
