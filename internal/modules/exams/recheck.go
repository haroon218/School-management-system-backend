package exams

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Recheck requests (E9, D102): after results are published the school may open a recheck window (a last day and an
// optional fee per paper). A guardian asks for a recheck of papers their child sat; the subject teacher or an
// approver reviews each one and decides changed / unchanged / rejected. A changed mark is written to the mark sheet
// (audited with before and after) and the exam's results are worked out again in place: publication, remarks and
// ranks stay consistent. The guardian is told the outcome.

const (
	RecheckPending   = "pending"
	RecheckInReview  = "in_review"
	RecheckChanged   = "changed"
	RecheckUnchanged = "unchanged"
	RecheckRejected  = "rejected"
	RecheckCancelled = "cancelled"

	recheckMaxFee = 100_000_000
)

var (
	errRecheck        = apperr.NotFound("Recheck request")
	errRecheckClosed  = apperr.Conflict("recheck_closed", "Rechecks for this exam are closed.")
	errRecheckState   = apperr.Conflict("recheck_decided", "This recheck has already been decided.")
	errRecheckSetup   = apperr.Conflict("recheck_not_published", "Open rechecks once the exam's results are computed or published.")
	errRecheckLocked  = apperr.Conflict("results_locked", "These results are locked; marks can't change after a recheck.")
	errRecheckNoMark  = apperr.Conflict("recheck_no_mark", "The student has no mark on this paper any more.")
	errRecheckNoAggre = apperr.NotFound("Result")
)

// RecheckCharge bills a recheck fee to a student (Fees, wired in internal/app).
type RecheckCharge struct {
	StudentID   uuid.UUID
	Description string
	AmountMinor int64
	Label       string
	IssueDate   time.Time
}

// RecheckNotice tells one student's guardians how a recheck ended.
type RecheckNotice struct {
	StudentID uuid.UUID
	ExamName  string
	Subject   string
	Outcome   string
	Marks     string
}

// RecheckWindow is an exam's recheck settings and whether families can ask now.
type RecheckWindow struct {
	Until    *string `json:"until"` // last day to ask (school date); nil = rechecks not offered
	FeeMinor int64   `json:"fee_minor"`
	Open     bool    `json:"open"`
	Pending  int32   `json:"pending"` // pending + in review (staff only)
}

// RecheckSettingsInput opens, moves or closes an exam's recheck window.
type RecheckSettingsInput struct {
	Until    *string `json:"recheck_until"`
	FeeMinor int64   `json:"fee_minor"`
}

// Recheck is one paper's recheck request.
type Recheck struct {
	ID              uuid.UUID  `json:"id"`
	ExamID          uuid.UUID  `json:"exam_id"`
	ExamName        string     `json:"exam_name"`
	ResultID        uuid.UUID  `json:"result_id"`
	PaperID         uuid.UUID  `json:"paper_id"`
	SubjectName     string     `json:"subject_name"`
	AssessmentMode  string     `json:"assessment_mode"`
	MaxMarks        Score      `json:"max_marks"`
	EnrollmentID    uuid.UUID  `json:"enrollment_id"`
	StudentID       uuid.UUID  `json:"student_id"`
	FullName        string     `json:"full_name"`
	AdmissionNo     string     `json:"admission_no"`
	RollNo          string     `json:"roll_no"`
	ClassName       string     `json:"class_name"`
	SectionName     string     `json:"section_name"`
	SectionID       uuid.UUID  `json:"section_id"`
	Reason          string     `json:"reason"`
	Status          string     `json:"status"`
	MarksBefore     *Score     `json:"marks_before"`
	GradeBefore     string     `json:"grade_before"`
	MarksAfter      *Score     `json:"marks_after"`
	GradeAfter      string     `json:"grade_after"`
	OutcomeNote     string     `json:"outcome_note"`
	ReviewedByName  string     `json:"reviewed_by_name"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	FeeMinor        int64      `json:"fee_minor"`
	InvoiceNo       string     `json:"invoice_no"`
	RequestedByName string     `json:"requested_by_name"`
	CreatedAt       time.Time  `json:"created_at"`
	Mine            bool       `json:"mine"` // the caller teaches this subject to this section
	CanDecide       bool       `json:"can_decide"`
}

// RecheckList is the staff list of recheck requests with counts by state.
type RecheckList struct {
	Items  []Recheck        `json:"items"`
	Counts map[string]int32 `json:"counts"`
}

// RecheckPaper is one paper of a child's result as the recheck screen shows it.
type RecheckPaper struct {
	PaperID        uuid.UUID `json:"paper_id"`
	SubjectName    string    `json:"subject_name"`
	AssessmentMode string    `json:"assessment_mode"`
	MaxMarks       Score     `json:"max_marks"`
	Marks          *Score    `json:"marks"`
	Grade          string    `json:"grade"`
	Eligible       bool      `json:"eligible"` // sat the paper and has no live request
	Request        *Recheck  `json:"request"`
}

// MyRechecks is a child's result's recheck window, papers and requests.
type MyRechecks struct {
	ResultID uuid.UUID      `json:"result_id"`
	ExamName string         `json:"exam_name"`
	Window   RecheckWindow  `json:"window"`
	Papers   []RecheckPaper `json:"papers"`
}

// RecheckRequestInput asks for papers to be rechecked.
type RecheckRequestInput struct {
	PaperIDs []uuid.UUID `json:"paper_ids"`
	Reason   string      `json:"reason"`
}

// RecheckResolveInput decides a recheck. For "changed" give the new mark (marks, or component marks, or a grade on
// a graded paper).
type RecheckResolveInput struct {
	Outcome    string           `json:"outcome"` // changed | unchanged | rejected
	Marks      *Score           `json:"marks_obtained"`
	Components map[string]Score `json:"component_marks"`
	Grade      string           `json:"grade"`
	Note       string           `json:"note"`
}

func recheckOf(r sqlc.RqListRow) Recheck {
	return Recheck{ID: r.ID, ExamID: r.ExamID, ExamName: r.ExamName, ResultID: r.ResultID, PaperID: r.ExamPaperID,
		SubjectName: r.SubjectName, AssessmentMode: r.AssessmentMode, MaxMarks: Score(r.MaxX100),
		EnrollmentID: r.EnrollmentID, StudentID: r.StudentID, FullName: r.FullName, AdmissionNo: r.AdmissionNo,
		RollNo: r.RollNo, ClassName: r.ClassName, SectionName: r.SectionName, SectionID: r.SectionID, Reason: r.Reason,
		Status: r.Status, MarksBefore: optScore(r.BeforeX100), GradeBefore: r.GradeBefore,
		MarksAfter: optScore(r.AfterX100), GradeAfter: r.GradeAfter, OutcomeNote: r.OutcomeNote,
		ReviewedByName: r.ReviewedByName, ReviewedAt: r.ReviewedAt, FeeMinor: r.FeeMinor, InvoiceNo: r.InvoiceNo,
		RequestedByName: r.RequestedByName, CreatedAt: r.CreatedAt, Mine: r.Mine}
}

func recheckLive(status string) bool { return status == RecheckPending || status == RecheckInReview }

// recheckOpen: families can ask while the exam is published and the window's last day hasn't passed.
func recheckOpen(examStatus, yearStatus, until string, published bool, today time.Time) bool {
	if examStatus != StatusPublished || yearStatus == "closed" || !published || until == "" {
		return false
	}
	d, err := time.Parse(time.DateOnly, until)
	return err == nil && !today.After(d)
}

// recheckWindow is an exam's window for staff (with the open count) or families (pending left 0).
func (s *Service) recheckWindow(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, x sqlc.ExGetRow, staff bool) (*RecheckWindow, error) {
	today, _ := s.today(ctx, q, tenantID)
	w := &RecheckWindow{Until: optText(x.RecheckUntil), FeeMinor: x.RecheckFeeMinor,
		Open: recheckOpen(x.Status, x.YearStatus, x.RecheckUntil, x.Status == StatusPublished, today)}
	if staff {
		n, err := q.RqOpenCount(ctx, sqlc.RqOpenCountParams{TenantID: tenantID, ExamID: x.ID})
		if err != nil {
			return nil, err
		}
		w.Pending = n
	}
	return w, nil
}

// ── Settings ────────────────────────────────────────────────────────────

// SetRecheckWindow opens, moves or closes (until = nil) an exam's recheck window.
func (s *Service) SetRecheckWindow(ctx context.Context, p *auth.Principal, examID uuid.UUID, in RecheckSettingsInput, m audit.Meta) (RecheckWindow, error) {
	var out RecheckWindow
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		if x.Status == StatusLocked {
			return errResultsLocked
		}
		if x.Status != StatusComputed && x.Status != StatusPublished {
			return errRecheckSetup
		}
		var errs []apperr.FieldError
		var until pgtype.Date
		if in.Until != nil && strings.TrimSpace(*in.Until) != "" {
			d, err := time.Parse(time.DateOnly, strings.TrimSpace(*in.Until))
			if err != nil {
				errs = append(errs, fe("recheck_until", "date", "Use a date like 2026-12-31."))
			} else {
				until = pgtype.Date{Time: d, Valid: true}
			}
		}
		if in.FeeMinor < 0 || in.FeeMinor > recheckMaxFee {
			errs = append(errs, fe("fee_minor", "range", "Enter a fee between 0 and 1,000,000."))
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		if err := q.RqSetWindow(ctx, sqlc.RqSetWindowParams{RecheckUntil: until, FeeMinor: in.FeeMinor, UserID: &p.UserID,
			TenantID: p.TenantID, ID: examID}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.recheck.window", "exam", examID, &x.BranchID,
			map[string]any{"until": x.RecheckUntil, "fee_minor": x.RecheckFeeMinor},
			map[string]any{"until": in.Until, "fee_minor": in.FeeMinor}, m); err != nil {
			return err
		}
		x.RecheckUntil, x.RecheckFeeMinor = "", in.FeeMinor
		if until.Valid {
			x.RecheckUntil = until.Time.Format(time.DateOnly)
		}
		w, err := s.recheckWindow(ctx, q, p.TenantID, x, true)
		if err == nil {
			out = *w
		}
		return err
	})
	return out, err
}

// ── Families ────────────────────────────────────────────────────────────

// myRecheckResult checks the caller is a guardian of a published exam result and loads it.
func (s *Service) myRecheckResult(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.RqResultRow, error) {
	if _, _, err := s.myResult(ctx, q, p, id); err != nil {
		return sqlc.RqResultRow{}, err
	}
	r, err := q.RqResult(ctx, sqlc.RqResultParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) {
		return r, errRecheckNoAggre // a term/year result: rechecks are per exam
	}
	return r, err
}

func (s *Service) myRechecks(ctx context.Context, q *sqlc.Queries, p *auth.Principal, r sqlc.RqResultRow) (MyRechecks, error) {
	today, _ := s.today(ctx, q, p.TenantID)
	out := MyRechecks{ResultID: r.ID, ExamName: r.ExamName, Papers: []RecheckPaper{},
		Window: RecheckWindow{Until: optText(r.RecheckUntil), FeeMinor: r.RecheckFeeMinor,
			Open: recheckOpen(r.ExamStatus, r.YearStatus, r.RecheckUntil, r.Published, today)}}
	papers, err := q.RqResultPapers(ctx, sqlc.RqResultPapersParams{TenantID: p.TenantID, ResultID: r.ID})
	if err != nil {
		return out, err
	}
	reqs, err := q.RqList(ctx, sqlc.RqListParams{TenantID: p.TenantID, ResultID: &r.ID})
	if err != nil {
		return out, err
	}
	latest := map[uuid.UUID]*Recheck{}
	for _, rq := range reqs { // live first, then oldest first: keep the live one, else the latest decided
		rc := recheckOf(rq)
		rc.Mine, rc.RequestedByName = false, ""
		if cur, ok := latest[rq.ExamPaperID]; !ok || (!recheckLive(cur.Status) && rc.CreatedAt.After(cur.CreatedAt)) {
			latest[rq.ExamPaperID] = &rc
		}
	}
	for _, pp := range papers {
		rp := RecheckPaper{PaperID: pp.PaperID, SubjectName: pp.SubjectName, AssessmentMode: pp.AssessmentMode,
			MaxMarks: Score(pp.MaxX100), Marks: optScore(pp.MarksX100), Grade: pp.Grade, Request: latest[pp.PaperID]}
		rp.Eligible = pp.Sat && (rp.Request == nil || !recheckLive(rp.Request.Status) && rp.Request.Status != RecheckChanged &&
			rp.Request.Status != RecheckUnchanged)
		out.Papers = append(out.Papers, rp)
	}
	return out, nil
}

// MyRechecks returns a child's exam result's recheck window, papers and requests.
func (s *Service) MyRechecks(ctx context.Context, p *auth.Principal, resultID uuid.UUID) (MyRechecks, error) {
	var out MyRechecks
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, err := s.myRecheckResult(ctx, q, p, resultID)
		if err != nil {
			return err
		}
		out, err = s.myRechecks(ctx, q, p, r)
		return err
	})
	return out, err
}

// RequestRechecks asks for papers of a child's published exam result to be rechecked; with a fee, one invoice
// covers the papers asked for.
func (s *Service) RequestRechecks(ctx context.Context, p *auth.Principal, resultID uuid.UUID, in RecheckRequestInput, m audit.Meta) (MyRechecks, error) {
	var out MyRechecks
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, err := s.myRecheckResult(ctx, q, p, resultID)
		if err != nil {
			return err
		}
		cur, err := s.myRechecks(ctx, q, p, r)
		if err != nil {
			return err
		}
		if !cur.Window.Open {
			return errRecheckClosed
		}
		in.Reason = strings.TrimSpace(in.Reason)
		var errs []apperr.FieldError
		switch {
		case in.Reason == "":
			errs = append(errs, fe("reason", "required", "Say briefly why the paper should be rechecked."))
		case len(in.Reason) > 500:
			errs = append(errs, fe("reason", "max", "Keep the reason under 500 characters."))
		}
		if len(in.PaperIDs) == 0 {
			errs = append(errs, fe("paper_ids", "required", "Choose at least one paper."))
		}
		byID := map[uuid.UUID]RecheckPaper{}
		for _, pp := range cur.Papers {
			byID[pp.PaperID] = pp
		}
		seen := map[uuid.UUID]bool{}
		for i, id := range in.PaperIDs {
			f := fmt.Sprintf("paper_ids[%d]", i)
			pp, ok := byID[id]
			switch {
			case !ok:
				errs = append(errs, fe(f, "unknown", "This paper isn't part of the result."))
			case seen[id]:
				errs = append(errs, fe(f, "duplicate", "This paper appears twice."))
			case pp.Request != nil && recheckLive(pp.Request.Status):
				errs = append(errs, fe(f, "requested", pp.SubjectName+" is already being rechecked."))
			case !pp.Eligible:
				errs = append(errs, fe(f, "ineligible", pp.SubjectName+" can't be rechecked (not sat, or already rechecked)."))
			}
			seen[id] = true
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		ids := make([]uuid.UUID, 0, len(in.PaperIDs))
		subjects := make([]string, 0, len(in.PaperIDs))
		for _, pid := range in.PaperIDs {
			pp := byID[pid]
			id := newID()
			before := int64(-1)
			if pp.Marks != nil {
				before = int64(*pp.Marks)
			}
			if err := q.RqInsert(ctx, sqlc.RqInsertParams{ID: id, TenantID: p.TenantID, BranchID: r.BranchID, ExamID: r.ExamID,
				ResultID: r.ID, ExamPaperID: pid, EnrollmentID: r.EnrollmentID, SectionID: r.SectionID, RequestedBy: p.UserID,
				Reason: in.Reason, BeforeX100: before, GradeBefore: pp.Grade, FeeMinor: r.RecheckFeeMinor}); err != nil {
				if _, dup := database.IsUniqueViolation(err); dup {
					return apperr.Conflict("recheck_requested", "One of these papers is already being rechecked.")
				}
				return err
			}
			ids = append(ids, id)
			subjects = append(subjects, pp.SubjectName)
		}
		invoice := ""
		if r.RecheckFeeMinor > 0 && s.dues != nil {
			today, _ := s.today(ctx, q, p.TenantID)
			invID, no, charged, err := s.dues.ChargeRecheck(ctx, tx, p.TenantID, &p.UserID, RecheckCharge{StudentID: r.StudentID,
				Description: fmt.Sprintf("Recheck: %s (%s)", r.ExamName, strings.Join(subjects, ", ")),
				AmountMinor: r.RecheckFeeMinor * int64(len(ids)),
				Label:       "Recheck " + ids[0].String()[len(ids[0].String())-8:], IssueDate: today})
			if err != nil {
				return err
			}
			if charged {
				invoice = no
				if err := q.RqSetInvoice(ctx, sqlc.RqSetInvoiceParams{InvoiceID: &invID, InvoiceNo: no, TenantID: p.TenantID,
					Ids: ids}); err != nil {
					return err
				}
			}
		}
		if err := s.audit(ctx, tx, p, "exams.recheck.request", "result", r.ID, &r.BranchID, nil,
			map[string]any{"papers": subjects, "fee_minor": r.RecheckFeeMinor * int64(len(ids)), "invoice_no": invoice}, m); err != nil {
			return err
		}
		out, err = s.myRechecks(ctx, q, p, r)
		return err
	})
	return out, err
}

// CancelMyRecheck withdraws a request that no one has started on. A billed fee stays on the invoice; the office can
// cancel the invoice if the school refunds it.
func (s *Service) CancelMyRecheck(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (MyRechecks, error) {
	var out MyRechecks
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RqList(ctx, sqlc.RqListParams{TenantID: p.TenantID, ID: &id})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return errRecheck
		}
		rc := rows[0]
		r, err := s.myRecheckResult(ctx, q, p, rc.ResultID)
		if errors.Is(err, errResult) {
			return errRecheck
		}
		if err != nil {
			return err
		}
		n, err := q.RqSetStatus(ctx, sqlc.RqSetStatusParams{Status: RecheckCancelled, TenantID: p.TenantID, ID: id,
			FromStatuses: []string{RecheckPending}})
		if err != nil {
			return err
		}
		if n == 0 {
			return apperr.Conflict("recheck_started", "The school has started on this recheck, so it can't be cancelled.")
		}
		if err := s.audit(ctx, tx, p, "exams.recheck.cancel", "recheck_request", id, &r.BranchID,
			map[string]any{"status": rc.Status}, map[string]any{"status": RecheckCancelled}, m); err != nil {
			return err
		}
		out, err = s.myRechecks(ctx, q, p, r)
		return err
	})
	return out, err
}

// ── Staff ───────────────────────────────────────────────────────────────

// canDecide: the paper's subject teacher for the section, or anyone who approves marks or manages exams.
func canDecide(p *auth.Principal, mine bool) bool {
	return mine || p.Can(permApprove) || p.Can(permManage)
}

// Rechecks lists recheck requests in the caller's branches; subject teachers without approval rights see their own.
func (s *Service) Rechecks(ctx context.Context, p *auth.Principal, branchID, examID uuid.UUID, status string) (RecheckList, error) {
	out := RecheckList{Items: []Recheck{}, Counts: map[string]int32{}}
	if !slices.Contains([]string{"", "open", "closed", RecheckPending, RecheckInReview, RecheckChanged, RecheckUnchanged,
		RecheckRejected, RecheckCancelled}, status) {
		return out, apperr.Validation([]apperr.FieldError{fe("status", "oneof", "Unknown status.")})
	}
	if branchID != uuid.Nil && !p.CanAccessBranch(branchID) {
		return out, errBranchScope
	}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if examID != uuid.Nil {
			if _, err := s.exam(ctx, q, p, examID); err != nil {
				return err
			}
		}
		rows, err := q.RqList(ctx, sqlc.RqListParams{UserID: &p.UserID, TenantID: p.TenantID, BranchID: nilUUID(branchID),
			ExamID: nilUUID(examID)})
		if err != nil {
			return err
		}
		all := p.Can(permApprove) || p.Can(permManage)
		for _, r := range rows {
			if !p.CanAccessBranch(r.BranchID) || (!all && !r.Mine) {
				continue
			}
			out.Counts[r.Status]++
			if status == "" || r.Status == status || (status == "open" && recheckLive(r.Status)) ||
				(status == "closed" && !recheckLive(r.Status)) {
				rc := recheckOf(r)
				rc.CanDecide = recheckLive(r.Status) && canDecide(p, r.Mine)
				out.Items = append(out.Items, rc)
			}
		}
		return nil
	})
	return out, err
}

// staffRecheck loads one request the caller may decide.
func (s *Service) staffRecheck(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.RqListRow, error) {
	rows, err := q.RqList(ctx, sqlc.RqListParams{UserID: &p.UserID, TenantID: p.TenantID, ID: &id})
	if err != nil {
		return sqlc.RqListRow{}, err
	}
	if len(rows) == 0 || !p.CanAccessBranch(rows[0].BranchID) {
		return sqlc.RqListRow{}, errRecheck
	}
	if !canDecide(p, rows[0].Mine) {
		return rows[0], apperr.ForbiddenCode("not_your_section", "Only the subject teacher or an approver can decide this recheck.")
	}
	return rows[0], nil
}

func (s *Service) oneRecheck(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Recheck, error) {
	rows, err := q.RqList(ctx, sqlc.RqListParams{UserID: &p.UserID, TenantID: p.TenantID, ID: &id})
	if err != nil || len(rows) == 0 {
		return Recheck{}, err
	}
	rc := recheckOf(rows[0])
	rc.CanDecide = recheckLive(rc.Status) && canDecide(p, rows[0].Mine)
	return rc, nil
}

// StartRecheck marks a request as being reviewed (families can no longer cancel it).
func (s *Service) StartRecheck(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Recheck, error) {
	var out Recheck
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rc, err := s.staffRecheck(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.RqSetStatus(ctx, sqlc.RqSetStatusParams{Status: RecheckInReview, TenantID: p.TenantID, ID: id,
			FromStatuses: []string{RecheckPending}})
		if err != nil {
			return err
		}
		if n == 0 {
			if rc.Status == RecheckInReview {
				out, err = s.oneRecheck(ctx, q, p, id)
				return err
			}
			return errRecheckState
		}
		if err := s.audit(ctx, tx, p, "exams.recheck.review", "recheck_request", id, &rc.BranchID,
			map[string]any{"status": rc.Status}, map[string]any{"status": RecheckInReview}, m); err != nil {
			return err
		}
		out, err = s.oneRecheck(ctx, q, p, id)
		return err
	})
	return out, err
}

// ResolveRecheck decides a request. A changed mark is written to the mark sheet and the exam's results are worked
// out again in place; the guardians are told the outcome.
func (s *Service) ResolveRecheck(ctx context.Context, p *auth.Principal, id uuid.UUID, in RecheckResolveInput, m audit.Meta) (Recheck, error) {
	var out Recheck
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rc, err := s.staffRecheck(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !recheckLive(rc.Status) {
			return errRecheckState
		}
		in.Note = strings.TrimSpace(in.Note)
		var errs []apperr.FieldError
		if !slices.Contains([]string{RecheckChanged, RecheckUnchanged, RecheckRejected}, in.Outcome) {
			errs = append(errs, fe("outcome", "oneof", "Choose changed, unchanged or rejected."))
		}
		if len(in.Note) > 500 {
			errs = append(errs, fe("note", "max", "Keep the note under 500 characters."))
		}
		if in.Outcome == RecheckRejected && in.Note == "" {
			errs = append(errs, fe("note", "required", "Say why the recheck is rejected."))
		}
		if errs != nil {
			return apperr.Validation(errs)
		}
		x, err := s.exam(ctx, q, p, rc.ExamID)
		if err != nil {
			return err
		}
		if x.YearStatus == "closed" {
			return errYearClosed
		}
		mark, err := q.RqMark(ctx, sqlc.RqMarkParams{TenantID: p.TenantID, ExamPaperID: rc.ExamPaperID, EnrollmentID: rc.EnrollmentID})
		if database.IsNoRows(err) {
			return errRecheckNoMark
		}
		if err != nil {
			return err
		}
		after, gradeAfter := mark.MarksX100, mark.Grade
		if in.Outcome == RecheckChanged {
			if x.Status == StatusLocked {
				return errRecheckLocked
			}
			c, err := s.loadSheet(ctx, q, p, rc.ExamPaperID, rc.SectionID)
			if err != nil {
				return err
			}
			n, fes := normalize("mark", c.rules, MarkInput{Marks: in.Marks, Components: in.Components, Grade: in.Grade})
			if fes == nil && !n.complete(c.rules.GradeMode) {
				fes = []apperr.FieldError{fe("mark", "required", "Enter the new mark.")}
			}
			if fes != nil {
				return apperr.Validation(fes)
			}
			comps := ""
			if len(n.Components) > 0 {
				b, _ := json.Marshal(n.Components)
				comps = string(b)
			}
			after, gradeAfter = scoreOr(n.Marks, -1), n.Grade
			if after == mark.MarksX100 && gradeAfter == mark.Grade && (comps == "" || jsonEqual(comps, mark.ComponentMarks)) {
				return apperr.Validation([]apperr.FieldError{fe("mark", "unchanged",
					"The new mark is the same as the old one; choose \"unchanged\" instead.")})
			}
			if err := q.RqUpdateMark(ctx, sqlc.RqUpdateMarkParams{MarksX100: after, ComponentMarks: comps, Grade: gradeAfter,
				UserID: &p.UserID, TenantID: p.TenantID, ID: mark.ID}); err != nil {
				return err
			}
			if err := s.audit(ctx, tx, p, "exams.recheck.mark_change", "exam_paper", rc.ExamPaperID, &rc.BranchID,
				map[string]any{"enrollment_id": rc.EnrollmentID, "marks": optScore(mark.MarksX100), "grade": mark.Grade},
				map[string]any{"enrollment_id": rc.EnrollmentID, "marks": optScore(after), "grade": gradeAfter, "recheck_id": id}, m); err != nil {
				return err
			}
			if x.Status == StatusComputed || x.Status == StatusPublished {
				if _, err := s.workOutResults(ctx, q, p, x); err != nil {
					return err
				}
			}
		}
		now := s.clock.Now()
		if err := q.RqResolve(ctx, sqlc.RqResolveParams{Status: in.Outcome, AfterX100: after, GradeAfter: gradeAfter,
			OutcomeNote: in.Note, UserID: &p.UserID, ReviewedAt: &now, TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, p, "exams.recheck.resolve", "recheck_request", id, &rc.BranchID,
			map[string]any{"status": rc.Status}, map[string]any{"status": in.Outcome, "note": in.Note}, m); err != nil {
			return err
		}
		if s.notify != nil {
			marks := gradeAfter
			if marks == "" && after >= 0 {
				marks = fmt.Sprintf("%s / %s", Score(after), Score(rc.MaxX100))
			}
			if err := s.notify.RecheckDecided(ctx, tx, p.TenantID, "recheck:"+id.String(), []RecheckNotice{{
				StudentID: rc.StudentID, ExamName: rc.ExamName, Subject: rc.SubjectName,
				Outcome: recheckOutcomeLabel[in.Outcome], Marks: marks}}); err != nil {
				return err
			}
		}
		out, err = s.oneRecheck(ctx, q, p, id)
		return err
	})
	return out, err
}

var recheckOutcomeLabel = map[string]string{RecheckChanged: "marks changed", RecheckUnchanged: "marks unchanged",
	RecheckRejected: "not rechecked"}

// jsonEqual compares two JSON objects by value.
func jsonEqual(a string, b []byte) bool {
	var x, y map[string]any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}

// ── Handlers ────────────────────────────────────────────────────────────

func (h *handler) setRecheckWindow(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Exam")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in RecheckSettingsInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetRecheckWindow(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) rechecks(w http.ResponseWriter, r *http.Request) {
	b, err := optUUID(r, "branch_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	x, err := optUUID(r, "exam_id")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.Rechecks(r.Context(), auth.MustPrincipal(r.Context()), b, x, r.URL.Query().Get("status"))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) startRecheck(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Recheck request")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.StartRecheck(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) resolveRecheck(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Recheck request")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in RecheckResolveInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.ResolveRecheck(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) myRechecks(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.MyRechecks(r.Context(), auth.MustPrincipal(r.Context()), id)
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) requestRechecks(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in RecheckRequestInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.RequestRechecks(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusCreated, out, err)
}

func (h *handler) cancelMyRecheck(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Recheck request")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	out, err := h.svc.CancelMyRecheck(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
