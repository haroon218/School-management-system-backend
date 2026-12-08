package exams

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/xlsx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Mark entry controls (E2, D095): the marks deadline, reminders, unlock requests, moderation and mark import.

// today is the school's current date (its time zone) at midnight, and that location.
func (s *Service) today(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (time.Time, *time.Location) {
	loc := time.UTC
	if tz, err := q.ExTenantTimezone(ctx, tenantID); err == nil && tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			loc = l
		}
	}
	n := s.clock.Now().In(loc)
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC), loc
}

// deadlineFlags: overdue = still a draft after the deadline day; late = submitted after the deadline day.
func deadlineFlags(due pgtype.Date, status string, submittedAt *time.Time, today time.Time, loc *time.Location) (overdue, late bool) {
	if !due.Valid {
		return false, false
	}
	d := time.Date(due.Time.Year(), due.Time.Month(), due.Time.Day(), 0, 0, 0, 0, time.UTC)
	if status == SheetDraft {
		return today.After(d), false
	}
	if submittedAt != nil {
		t := submittedAt.In(loc)
		return false, time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).After(d)
	}
	return false, false
}

// ── Unlock requests ─────────────────────────────────────────────────────

var (
	errNoUnlock     = apperr.Conflict("no_unlock_request", "There's no open unlock request on this sheet.")
	errUnlockDraft  = apperr.Conflict("sheet_is_draft", "This sheet is a draft already; it can be edited.")
	errUnlockClosed = apperr.Conflict("marks_closed", "Marks entry isn't open for this exam, so the sheet can't be reopened.")
)

// RequestUnlock asks for a submitted or approved sheet to go back to draft. Subject teachers of the section only.
func (s *Service) RequestUnlock(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, reason string, m audit.Meta) (MarkSheet, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > 300 {
		return MarkSheet{}, apperr.Validation([]apperr.FieldError{fe("reason", "required", "Say why the sheet needs to change (up to 300 characters).")})
	}
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		if !c.teaches {
			return errNotYours
		}
		switch {
		case c.paper.YearStatus == "closed":
			return errYearClosed
		case !marksOpen(c.paper.ExamStatus):
			return errUnlockClosed
		case !c.hasSheet || c.sheet.Status == SheetDraft:
			return errUnlockDraft
		}
		if _, err := q.ExRequestUnlock(ctx, sqlc.ExRequestUnlockParams{TenantID: p.TenantID, ExamPaperID: paperID,
			SectionID: sectionID, UserID: &p.UserID, Reason: &reason}); err != nil {
			return err
		}
		if out, err = s.reloadSheet(ctx, q, p, c); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.unlock_request", "exam_paper", paperID, &c.paper.BranchID, nil,
			map[string]any{"section_id": sectionID, "reason": reason}, m)
	})
	return out, err
}

// DeclineUnlock closes an unlock request without reopening the sheet. Granting one is Return (the sheet goes
// back to draft, which clears the request).
func (s *Service) DeclineUnlock(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, note string, m audit.Meta) (MarkSheet, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > 300 {
		return MarkSheet{}, apperr.Validation([]apperr.FieldError{fe("note", "max", "Keep the note under 300 characters.")})
	}
	if note == "" {
		note = "Declined"
	}
	var out MarkSheet
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		n, err := q.ExDeclineUnlock(ctx, sqlc.ExDeclineUnlockParams{TenantID: p.TenantID, ExamPaperID: paperID,
			SectionID: sectionID, Note: &note})
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoUnlock
		}
		if out, err = s.reloadSheet(ctx, q, p, c); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.unlock_decline", "exam_paper", paperID, &c.paper.BranchID, nil,
			map[string]any{"section_id": sectionID, "note": note}, m)
	})
	return out, err
}

func (s *Service) reloadSheet(ctx context.Context, q *sqlc.Queries, p *auth.Principal, c sheetCtx) (MarkSheet, error) {
	fresh, err := q.ExSheet(ctx, sqlc.ExSheetParams{TenantID: p.TenantID, ExamPaperID: c.paper.ID, SectionID: c.section.ID})
	if err != nil && !database.IsNoRows(err) {
		return MarkSheet{}, err
	}
	if err == nil {
		c.sheet, c.hasSheet = fresh, true
	}
	return s.buildSheet(ctx, q, p, c)
}

// ── Reminders ───────────────────────────────────────────────────────────

// MarksDueNotice is one teacher's reminder: the sheets still to finish for one exam.
type MarksDueNotice struct {
	UserID      uuid.UUID
	Name, Email string
	Ref         string
	ExamName    string
	DueOn       string
	Sheets      []string // "Class 3 A · Mathematics"
}

// remindLead: the daily job starts reminding this many days before the deadline, and keeps going daily after it.
const remindLead = 2

// RemindTeachers sends a reminder now to every teacher with a draft sheet in the exam. At most one manual
// reminder per teacher per exam per day. Returns how many teachers were reminded.
func (s *Service) RemindTeachers(ctx context.Context, p *auth.Principal, examID uuid.UUID, m audit.Meta) (int, error) {
	n := 0
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		x, err := s.exam(ctx, q, p, examID)
		if err != nil {
			return err
		}
		if !marksOpen(x.Status) {
			return errMarksClosed
		}
		today, _ := s.today(ctx, q, p.TenantID)
		rows, err := q.ExReminderTargets(ctx, sqlc.ExReminderTargetsParams{TenantID: p.TenantID, ExamID: examID})
		if err != nil {
			return err
		}
		notices := groupReminders(rows, "manual:"+today.Format(time.DateOnly))
		if n, err = len(notices), s.sendReminders(ctx, tx, p.TenantID, notices); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.remind", "exam", examID, &x.BranchID, nil, map[string]any{"teachers": n}, m)
	})
	return n, err
}

func (s *Service) sendReminders(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, notices []MarksDueNotice) error {
	if s.notify == nil || len(notices) == 0 {
		return nil
	}
	return s.notify.MarksDue(ctx, tx, tenantID, notices)
}

// groupReminders folds target rows (ordered by user, exam) into one notice per teacher per exam.
func groupReminders(rows []sqlc.ExReminderTargetsRow, refSuffix string) []MarksDueNotice {
	var out []MarksDueNotice
	for _, r := range rows {
		label := fmt.Sprintf("%s %s · %s", r.ClassName, r.SectionName, r.SubjectName)
		if k := len(out) - 1; k >= 0 && out[k].UserID == r.UserID && out[k].Ref == reminderRef(r.ExamID, refSuffix) {
			out[k].Sheets = append(out[k].Sheets, label)
			continue
		}
		due := "the deadline"
		if r.MarksDueOn.Valid {
			due = r.MarksDueOn.Time.Format("2 Jan 2006")
		}
		out = append(out, MarksDueNotice{UserID: r.UserID, Name: r.FullName, Email: r.Email, Ref: reminderRef(r.ExamID, refSuffix),
			ExamName: r.ExamName, DueOn: due, Sheets: []string{label}})
	}
	return out
}

func reminderRef(examID uuid.UUID, suffix string) string {
	return "marks-due:" + examID.String() + ":" + suffix
}

// remindArgs is the daily marks-deadline reminder job.
type remindArgs struct{}

func (remindArgs) Kind() string { return "exams.marks_reminders" }

type remindWorker struct {
	river.WorkerDefaults[remindArgs]
	svc *Service
}

func (w *remindWorker) Work(ctx context.Context, _ *river.Job[remindArgs]) error {
	_, err := w.svc.DailyReminders(ctx)
	return err
}

// remindEvery: the job runs this often; the per-day ref keeps it to one reminder per teacher per exam per day.
const remindEvery = 3 * time.Hour

// DailyReminders reminds teachers of draft sheets in exams whose deadline is within remindLead days or past.
// Each school is read under its own tenant (RLS). Returns how many reminders went out.
func (s *Service) DailyReminders(ctx context.Context) (int, error) {
	tenants, err := sqlc.New(s.db).ExLiveTenants(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, t := range tenants {
		err := database.WithTenantTx(ctx, s.db, t.ID, func(ctx context.Context, tx pgx.Tx) error {
			q := sqlc.New(tx)
			today, _ := s.today(ctx, q, t.ID)
			// Only from 08:00 school time, so nobody gets a reminder in the night.
			if loc, err := time.LoadLocation(t.Timezone); err == nil && s.clock.Now().In(loc).Hour() < 8 {
				return nil
			}
			rows, err := q.ExReminderTargets(ctx, sqlc.ExReminderTargetsParams{TenantID: t.ID,
				RemindUntil: pgtype.Date{Time: today.AddDate(0, 0, remindLead), Valid: true}})
			if err != nil {
				return err
			}
			notices := groupReminders(rows, "auto:"+today.Format(time.DateOnly))
			sent += len(notices)
			return s.sendReminders(ctx, tx, t.ID, notices)
		})
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}

// ── Moderation ──────────────────────────────────────────────────────────

// ModerationInput changes every sat mark on a paper (or one section of it).
type ModerationInput struct {
	SectionID *uuid.UUID `json:"section_id"`
	Component string     `json:"component"` // a component code; required on papers with components
	Method    string     `json:"method"`    // add | scale
	Value     float64    `json:"value"`     // marks to add (may be negative), or a factor (1.1 = +10 %)
	Cap       *Score     `json:"cap"`       // no mark is raised above this (default: the maximum)
	OnlyBelow *Score     `json:"only_below"`
	Reason    string     `json:"reason"`
}

// Moderation is one applied moderation.
type Moderation struct {
	ID            uuid.UUID  `json:"id"`
	SectionID     *uuid.UUID `json:"section_id"`
	SectionName   string     `json:"section_name"`
	Component     string     `json:"component"`
	Method        string     `json:"method"`
	Value         float64    `json:"value"`
	Cap           *Score     `json:"cap"`
	OnlyBelow     *Score     `json:"only_below"`
	Reason        string     `json:"reason"`
	Affected      int32      `json:"affected"`
	AppliedByName string     `json:"applied_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	UndoneAt      *time.Time `json:"undone_at"`
}

// ModerationResult is what applying (or previewing) a moderation does.
type ModerationResult struct {
	Affected    int          `json:"affected"`
	Unchanged   int          `json:"unchanged"`
	Changes     []MarkChange `json:"changes"` // first 500
	Moderations []Moderation `json:"moderations"`
}

// MarkChange is one mark before and after.
type MarkChange struct {
	MarkID uuid.UUID `json:"mark_id"`
	From   Score     `json:"from"`
	To     Score     `json:"to"`
}

// moderated applies a moderation to one mark (hundredths). Results stay within 0..max; a raise stops at cap
// (a mark already above cap is never lowered by an add/scale up). Marks at or above onlyBelow are left alone.
func moderated(cur, max, cap Score, method string, value float64, onlyBelow *Score) Score {
	if onlyBelow != nil && cur >= *onlyBelow {
		return cur
	}
	var next Score
	switch method {
	case "add":
		next = cur + Score(math.Round(value*100))
	case "scale":
		next = Score(math.Round(float64(cur) * value))
	default:
		return cur
	}
	if next > cur && next > cap {
		next = max2(cap, cur)
	}
	if next > max {
		next = max
	}
	if next < 0 {
		next = 0
	}
	return next
}

func max2(a, b Score) Score {
	if a > b {
		return a
	}
	return b
}

// A preview needs no reason yet (needReason=false); applying does.
func checkModeration(in *ModerationInput, r PaperRules, needReason bool) []apperr.FieldError {
	var errs []apperr.FieldError
	in.Reason = strings.TrimSpace(in.Reason)
	in.Component = strings.TrimSpace(in.Component)
	if (needReason && in.Reason == "") || utf8.RuneCountInString(in.Reason) > 300 {
		errs = append(errs, fe("reason", "required", "Say why the marks are being moderated (up to 300 characters)."))
	}
	if r.GradeMode {
		return append(errs, fe("method", "grade_mode", "Graded subjects have no marks to moderate."))
	}
	max := r.Max
	switch {
	case len(r.Components) > 0 && in.Component == "":
		errs = append(errs, fe("component", "required", "Pick the part of the paper to moderate."))
	case len(r.Components) == 0 && in.Component != "":
		errs = append(errs, fe("component", "invalid", "This paper has no parts."))
	case in.Component != "":
		found := false
		for _, c := range r.Components {
			if c.Code == in.Component {
				max, found = c.Max, true
			}
		}
		if !found {
			errs = append(errs, fe("component", "invalid", "That part isn't on this paper."))
		}
	}
	switch in.Method {
	case "add":
		if in.Value == 0 || math.Abs(in.Value) > float64(max)/100 || math.Round(in.Value*100) != in.Value*100 {
			errs = append(errs, fe("value", "range", fmt.Sprintf("Add between -%s and %s marks (not 0, at most two decimals).", fmtScore(max), fmtScore(max))))
		}
	case "scale":
		if in.Value < 0.5 || in.Value > 2 || in.Value == 1 {
			errs = append(errs, fe("value", "range", "Scale by a factor from 0.5 to 2 (1.1 adds 10 %)."))
		}
	default:
		errs = append(errs, fe("method", "invalid", "Choose add or scale."))
	}
	if in.Cap != nil && (*in.Cap < 0 || *in.Cap > max) {
		errs = append(errs, fe("cap", "range", "The cap must be between 0 and "+fmtScore(max)+"."))
	}
	if in.OnlyBelow != nil && (*in.OnlyBelow <= 0 || *in.OnlyBelow > max) {
		errs = append(errs, fe("only_below", "range", "Enter a mark from just above 0 to "+fmtScore(max)+"."))
	}
	return errs
}

var errModerateClosed = apperr.Conflict("marks_closed", "Marks can only be moderated while the exam accepts marks.")

// Moderate previews (apply=false) or applies a moderation. Approvers only; marks entry must be open.
func (s *Service) Moderate(ctx context.Context, p *auth.Principal, paperID uuid.UUID, in ModerationInput, apply bool, m audit.Meta) (ModerationResult, error) {
	var out ModerationResult
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		paper, rules, err := s.moderationPaper(ctx, q, p, paperID)
		if err != nil {
			return err
		}
		if errs := checkModeration(&in, rules, apply); len(errs) > 0 {
			return apperr.Validation(errs)
		}
		sec := uuid.Nil
		if in.SectionID != nil {
			sc, err := q.ExSection(ctx, sqlc.ExSectionParams{TenantID: p.TenantID, ID: *in.SectionID})
			if database.IsNoRows(err) || (err == nil && sc.ClassID != paper.ClassID) {
				return apperr.Validation([]apperr.FieldError{fe("section_id", "invalid", "Pick a section of this class.")})
			}
			if err != nil {
				return err
			}
			sec = *in.SectionID
		}
		max, cap := rules.Max, rules.Max
		if in.Component != "" {
			for _, c := range rules.Components {
				if c.Code == in.Component {
					max, cap = c.Max, c.Max
				}
			}
		}
		if in.Cap != nil {
			cap = *in.Cap
		}
		rows, err := q.ExModerationMarks(ctx, sqlc.ExModerationMarksParams{TenantID: p.TenantID, ExamPaperID: paperID, SectionID: sec})
		if err != nil {
			return err
		}
		up := sqlc.ExSetModeratedMarksParams{TenantID: p.TenantID}
		prev := map[string]map[string]any{}
		out.Changes = []MarkChange{}
		for _, r := range rows {
			cur := Score(r.MarksX100)
			comps := map[string]Score{}
			if len(r.ComponentMarks) > 0 && string(r.ComponentMarks) != "null" {
				_ = json.Unmarshal(r.ComponentMarks, &comps)
			}
			next, compsOut := cur, ""
			if in.Component != "" {
				c := comps[in.Component]
				nc := moderated(c, max, cap, in.Method, in.Value, in.OnlyBelow)
				if nc != c {
					comps[in.Component] = nc
					next = 0
					for _, v := range comps {
						next += v
					}
				}
			} else {
				next = moderated(cur, max, cap, in.Method, in.Value, in.OnlyBelow)
			}
			if len(comps) > 0 {
				b, _ := json.Marshal(comps)
				compsOut = string(b)
			}
			if next == cur {
				out.Unchanged++
				continue
			}
			out.Affected++
			if len(out.Changes) < 500 {
				out.Changes = append(out.Changes, MarkChange{MarkID: r.ID, From: cur, To: next})
			}
			prev[r.ID.String()] = map[string]any{"m": r.MarksX100, "c": json.RawMessage(nullJSON(r.ComponentMarks)), "n": int64(next)}
			up.Ids = append(up.Ids, r.ID)
			up.MarksX100 = append(up.MarksX100, int64(next))
			up.ComponentMarks = append(up.ComponentMarks, compsOut)
		}
		if !apply {
			out.Moderations, err = s.moderations(ctx, q, p.TenantID, paperID)
			return err
		}
		if out.Affected == 0 {
			return apperr.Conflict("nothing_to_moderate", "No marks would change with these settings.")
		}
		if err := q.ExSetModeratedMarks(ctx, up); err != nil {
			return err
		}
		prevJSON, _ := json.Marshal(prev)
		var comp *string
		if in.Component != "" {
			comp = &in.Component
		}
		id := newID()
		params := sqlc.ExInsertModerationParams{ID: id, TenantID: p.TenantID, ExamPaperID: paperID, SectionID: in.SectionID,
			Component: comp, Method: in.Method, ValueX10000: int64(math.Round(in.Value * 10000)), Reason: in.Reason,
			Affected: int32(out.Affected), Previous: prevJSON, UserID: &p.UserID}
		if in.Cap != nil {
			v := int64(*in.Cap)
			params.CapX100 = &v
		}
		if in.OnlyBelow != nil {
			v := int64(*in.OnlyBelow)
			params.OnlyBelowX100 = &v
		}
		if err := q.ExInsertModeration(ctx, params); err != nil {
			return err
		}
		if out.Moderations, err = s.moderations(ctx, q, p.TenantID, paperID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.moderate", "exam_paper", paperID, &paper.BranchID, nil,
			map[string]any{"moderation_id": id, "method": in.Method, "value": in.Value, "component": in.Component,
				"section_id": in.SectionID, "affected": out.Affected, "reason": in.Reason}, m)
	})
	return out, err
}

func nullJSON(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}

func (s *Service) moderationPaper(ctx context.Context, q *sqlc.Queries, p *auth.Principal, paperID uuid.UUID) (sqlc.ExPaperRow, PaperRules, error) {
	paper, err := q.ExPaper(ctx, sqlc.ExPaperParams{TenantID: p.TenantID, ID: paperID})
	if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(paper.BranchID)) {
		return paper, PaperRules{}, errPaper
	}
	if err != nil {
		return paper, PaperRules{}, err
	}
	if paper.YearStatus == "closed" {
		return paper, PaperRules{}, errYearClosed
	}
	if !marksOpen(paper.ExamStatus) {
		return paper, PaperRules{}, errModerateClosed
	}
	return paper, PaperRules{Max: Score(paper.MaxX100), Components: parseComponents(paper.Components),
		GradeMode: paper.AssessmentMode == "grade"}, nil
}

// UndoModeration restores the marks the paper's latest moderation changed, except marks edited since.
func (s *Service) UndoModeration(ctx context.Context, p *auth.Principal, paperID uuid.UUID, m audit.Meta) (ModerationResult, error) {
	var out ModerationResult
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		paper, _, err := s.moderationPaper(ctx, q, p, paperID)
		if err != nil {
			return err
		}
		last, err := q.ExLastModeration(ctx, sqlc.ExLastModerationParams{TenantID: p.TenantID, ExamPaperID: paperID})
		if database.IsNoRows(err) {
			return apperr.Conflict("nothing_to_undo", "There's no moderation to undo on this paper.")
		}
		if err != nil {
			return err
		}
		var prev map[string]struct {
			M int64           `json:"m"`
			C json.RawMessage `json:"c"`
			N int64           `json:"n"`
		}
		if err := json.Unmarshal(last.Previous, &prev); err != nil {
			return err
		}
		rows, err := q.ExModerationMarks(ctx, sqlc.ExModerationMarksParams{TenantID: p.TenantID, ExamPaperID: paperID})
		if err != nil {
			return err
		}
		up := sqlc.ExSetModeratedMarksParams{TenantID: p.TenantID}
		out.Changes = []MarkChange{}
		for _, r := range rows {
			pv, ok := prev[r.ID.String()]
			if !ok {
				continue
			}
			if r.MarksX100 != pv.N { // edited after the moderation: keep the teacher's mark
				out.Unchanged++
				continue
			}
			comps := ""
			if len(pv.C) > 0 && string(pv.C) != "null" {
				comps = string(pv.C)
			}
			up.Ids = append(up.Ids, r.ID)
			up.MarksX100 = append(up.MarksX100, pv.M)
			up.ComponentMarks = append(up.ComponentMarks, comps)
			out.Affected++
			if len(out.Changes) < 500 {
				out.Changes = append(out.Changes, MarkChange{MarkID: r.ID, From: Score(r.MarksX100), To: Score(pv.M)})
			}
		}
		if len(up.Ids) > 0 {
			if err := q.ExSetModeratedMarks(ctx, up); err != nil {
				return err
			}
		}
		if err := q.ExUndoModeration(ctx, sqlc.ExUndoModerationParams{TenantID: p.TenantID, ID: last.ID}); err != nil {
			return err
		}
		if out.Moderations, err = s.moderations(ctx, q, p.TenantID, paperID); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.marks.moderate_undo", "exam_paper", paperID, &paper.BranchID, nil,
			map[string]any{"moderation_id": last.ID, "restored": out.Affected, "kept": out.Unchanged}, m)
	})
	return out, err
}

// Moderations lists a paper's moderations, newest first.
func (s *Service) Moderations(ctx context.Context, p *auth.Principal, paperID uuid.UUID) ([]Moderation, error) {
	var out []Moderation
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		paper, err := q.ExPaper(ctx, sqlc.ExPaperParams{TenantID: p.TenantID, ID: paperID})
		if database.IsNoRows(err) || (err == nil && !p.CanAccessBranch(paper.BranchID)) {
			return errPaper
		}
		if err != nil {
			return err
		}
		out, err = s.moderations(ctx, q, p.TenantID, paperID)
		return err
	})
	return out, err
}

func (s *Service) moderations(ctx context.Context, q *sqlc.Queries, tenantID, paperID uuid.UUID) ([]Moderation, error) {
	rows, err := q.ExModerations(ctx, sqlc.ExModerationsParams{TenantID: tenantID, ExamPaperID: paperID})
	if err != nil {
		return nil, err
	}
	out := make([]Moderation, len(rows))
	for i, r := range rows {
		out[i] = Moderation{ID: r.ID, SectionID: r.SectionID, SectionName: r.SectionName, Component: r.Component,
			Method: r.Method, Value: float64(r.ValueX10000) / 10000, Cap: optScore(r.CapX100), OnlyBelow: optScore(r.OnlyBelowX100),
			Reason: r.Reason, Affected: r.Affected, AppliedByName: r.AppliedByName, CreatedAt: r.CreatedAt, UndoneAt: r.UndoneAt}
	}
	return out, nil
}

// ── Import ──────────────────────────────────────────────────────────────

// ImportPreview is a mark file matched against a sheet's roster. Nothing is saved: the screen fills the grid
// with Records and the teacher saves as usual.
type ImportPreview struct {
	Records   []MarkInput     `json:"records"`
	Problems  []ImportProblem `json:"problems"`
	Matched   int             `json:"matched"`
	Blank     int             `json:"blank"`
	Unmatched int             `json:"unmatched"`
	Columns   []string        `json:"columns"` // how each file column was read: admission_no, roll_no, marks, c:<code>, grade, remarks, ignored
}

// ImportProblem is one row that couldn't be used.
type ImportProblem struct {
	Row     int    `json:"row"` // 1-based, as in the file
	Message string `json:"message"`
}

const maxImportBytes = 2 << 20

var errImportFile = apperr.Validation([]apperr.FieldError{fe("file", "invalid", "Upload a CSV or Excel (.xlsx) file with a header row.")})

// ImportMarks reads a CSV or .xlsx file for a sheet and returns the entries it holds.
func (s *Service) ImportMarks(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, data []byte) (ImportPreview, error) {
	rows, err := readTable(data)
	if err != nil {
		return ImportPreview{}, err
	}
	var out ImportPreview
	err = s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		if b := c.editBlock(p); b != "" {
			return blockErr[b]
		}
		roster, err := q.ExRoster(ctx, sqlc.ExRosterParams{TenantID: p.TenantID, ExamPaperID: c.paper.ID, SectionID: c.section.ID,
			AcademicYearID: c.paper.AcademicYearID})
		if err != nil {
			return err
		}
		students := make([]rosterKey, len(roster))
		for i, r := range roster {
			students[i] = rosterKey{EnrollmentID: r.EnrollmentID, AdmissionNo: r.AdmissionNo, RollNo: r.RollNo}
		}
		out = parseMarkRows(rows, c.rules, students)
		return nil
	})
	return out, err
}

func readTable(data []byte) ([][]string, error) {
	if len(data) == 0 || len(data) > maxImportBytes {
		return nil, apperr.Validation([]apperr.FieldError{fe("file", "size", "Upload a file of up to 2 MB.")})
	}
	if bytes.HasPrefix(data, []byte("PK")) {
		rows, err := xlsx.Read(data)
		if err != nil {
			return nil, errImportFile
		}
		return rows, nil
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	r := csv.NewReader(bytes.NewReader(data))
	r.FieldsPerRecord = -1
	r.TrimLeadingSpace = true
	if first, _, _ := bytes.Cut(data, []byte("\n")); bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
		r.Comma = ';'
	}
	rows, err := r.ReadAll()
	if err != nil || len(rows) == 0 {
		return nil, errImportFile
	}
	return rows, nil
}

type rosterKey struct {
	EnrollmentID        uuid.UUID
	AdmissionNo, RollNo string
}

func normHeader(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	h = strings.NewReplacer(".", "", "_", " ", "-", " ", "#", "no", "/", " ").Replace(h)
	return strings.Join(strings.Fields(h), " ")
}

// parseMarkRows matches file rows to the roster (admission no first, then roll no) and reads each into an entry.
// Cell codes: A/AB/Absent = absent, M/Medical = absent (medical), L/Leave = absent (leave), E/EX/Exempt = exempt.
func parseMarkRows(rows [][]string, r PaperRules, roster []rosterKey) ImportPreview {
	out := ImportPreview{Records: []MarkInput{}, Problems: []ImportProblem{}}
	if len(rows) < 2 {
		out.Problems = append(out.Problems, ImportProblem{Row: 1, Message: "The file has a header row but no students."})
		return out
	}
	head := rows[0]
	out.Columns = make([]string, len(head))
	colOf := map[string]int{}
	for i, h := range head {
		n := normHeader(h)
		kind := "ignored"
		switch {
		case n == "admission no" || n == "admission number" || n == "adm no" || n == "admission" || n == "gr no":
			kind = "admission_no"
		case n == "roll no" || n == "roll" || n == "roll number":
			kind = "roll_no"
		case n == "grade" && r.GradeMode:
			kind = "grade"
		case n == "remarks" || n == "remark" || n == "comment" || n == "comments":
			kind = "remarks"
		case !r.GradeMode && len(r.Components) == 0 && (n == "marks" || n == "marks obtained" || n == "total" || n == "score" ||
			strings.HasPrefix(n, "marks ")):
			kind = "marks"
		case !r.GradeMode && len(r.Components) > 0:
			for _, c := range r.Components {
				if n == strings.ToLower(c.Code) || n == normHeader(c.Name) || strings.HasPrefix(n, normHeader(c.Name)+" ") {
					kind = "c:" + c.Code
				}
			}
		}
		if _, dup := colOf[kind]; dup && kind != "ignored" {
			kind = "ignored"
		}
		out.Columns[i] = kind
		if kind != "ignored" {
			colOf[kind] = i
		}
	}
	_, hasAdm := colOf["admission_no"]
	_, hasRoll := colOf["roll_no"]
	if !hasAdm && !hasRoll {
		out.Problems = append(out.Problems, ImportProblem{Row: 1, Message: "Add an \"Admission no\" or \"Roll no\" column so students can be matched."})
		return out
	}
	needed := []string{"marks"}
	switch {
	case r.GradeMode:
		needed = []string{"grade"}
	case len(r.Components) > 0:
		needed = nil
		for _, c := range r.Components {
			needed = append(needed, "c:"+c.Code)
		}
	}
	anyValue := false
	for _, k := range needed {
		if _, ok := colOf[k]; ok {
			anyValue = true
		}
	}
	if !anyValue {
		what := "a \"Marks\" column"
		if r.GradeMode {
			what = "a \"Grade\" column"
		} else if len(r.Components) > 0 {
			names := make([]string, len(r.Components))
			for i, c := range r.Components {
				names[i] = c.Name
			}
			what = "a column for each part (" + strings.Join(names, ", ") + ")"
		}
		out.Problems = append(out.Problems, ImportProblem{Row: 1, Message: "Add " + what + "."})
		return out
	}
	cell := func(row []string, kind string) string {
		if i, ok := colOf[kind]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	byAdm, byRoll := map[string]uuid.UUID{}, map[string]uuid.UUID{}
	for _, s := range roster {
		byAdm[strings.ToLower(s.AdmissionNo)] = s.EnrollmentID
		if s.RollNo != "" {
			byRoll[strings.TrimLeft(strings.ToLower(s.RollNo), "0")] = s.EnrollmentID
		}
	}
	seen := map[uuid.UUID]int{}
	for i, row := range rows[1:] {
		line := i + 2
		blank := true
		for _, v := range row {
			if strings.TrimSpace(v) != "" {
				blank = false
			}
		}
		if blank {
			continue
		}
		var id uuid.UUID
		if a := strings.ToLower(cell(row, "admission_no")); a != "" {
			id = byAdm[a]
		}
		if id == uuid.Nil {
			if rn := strings.TrimLeft(strings.ToLower(trimNum(cell(row, "roll_no"))), "0"); rn != "" {
				id = byRoll[rn]
			}
		}
		if id == uuid.Nil {
			out.Unmatched++
			out.Problems = append(out.Problems, ImportProblem{Row: line, Message: "No student on this sheet has that admission or roll number."})
			continue
		}
		if prev, ok := seen[id]; ok {
			out.Problems = append(out.Problems, ImportProblem{Row: line, Message: fmt.Sprintf("Same student as row %d; this row was skipped.", prev)})
			continue
		}
		seen[id] = line
		in := MarkInput{EnrollmentID: id.String(), Remarks: cell(row, "remarks")}
		problem := ""
		flagged := false
		for _, k := range needed {
			if code := strings.ToUpper(cell(row, k)); code != "" {
				switch code {
				case "A", "AB", "ABS", "ABSENT":
					in.IsAbsent, in.AbsenceReason, flagged = true, "absent", true
				case "M", "MED", "MEDICAL":
					in.IsAbsent, in.AbsenceReason, flagged = true, "medical", true
				case "L", "LEAVE":
					in.IsAbsent, in.AbsenceReason, flagged = true, "leave", true
				case "E", "EX", "EXEMPT":
					in.IsExempt, flagged = true, true
				}
			}
		}
		if !flagged {
			switch {
			case r.GradeMode:
				in.Grade = cell(row, "grade")
			case len(r.Components) > 0:
				in.Components = map[string]Score{}
				for _, c := range r.Components {
					v := cell(row, "c:"+c.Code)
					if v == "" {
						continue
					}
					sc, ok := parseScore(v)
					if !ok {
						problem = fmt.Sprintf("%s: \"%s\" isn't a number (use A for absent, E for exempt).", c.Name, v)
						break
					}
					in.Components[c.Code] = sc
				}
				if len(in.Components) == 0 {
					in.Components = nil
				}
			default:
				if v := cell(row, "marks"); v != "" {
					sc, ok := parseScore(v)
					if !ok {
						problem = fmt.Sprintf("\"%s\" isn't a number (use A for absent, E for exempt).", v)
					} else {
						in.Marks = &sc
					}
				}
			}
		}
		if problem == "" {
			if _, fes := normalize("row", r, in); len(fes) > 0 {
				problem = fes[0].Message
			}
		}
		if problem != "" {
			out.Problems = append(out.Problems, ImportProblem{Row: line, Message: problem})
			continue
		}
		if in.blank() {
			out.Blank++
			continue
		}
		out.Matched++
		out.Records = append(out.Records, in)
	}
	return out
}

// parseScore reads "61.5" or "61,5" into hundredths (at most two decimals).
func parseScore(v string) (Score, bool) {
	v = strings.ReplaceAll(strings.TrimSpace(v), ",", ".")
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f < 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	x := math.Round(f * 100)
	if math.Abs(x-f*100) > 1e-6 {
		return 0, false
	}
	return Score(x), true
}

// trimNum turns Excel's "12.0" roll numbers back into "12".
func trimNum(v string) string { return strings.TrimSuffix(v, ".0") }

// ImportTemplate is the sheet's roster as a CSV or .xlsx to fill in: roll no, admission no, student, then a
// column per part (or Marks / Grade) and Remarks, with marks already entered.
func (s *Service) ImportTemplate(ctx context.Context, p *auth.Principal, paperID, sectionID uuid.UUID, format string) ([]byte, string, error) {
	var buf bytes.Buffer
	var name string
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.loadSheet(ctx, q, p, paperID, sectionID)
		if err != nil {
			return err
		}
		sheet, err := s.buildSheet(ctx, q, p, c)
		if err != nil {
			return err
		}
		head := []string{"Roll no", "Admission no", "Student"}
		switch {
		case c.rules.GradeMode:
			head = append(head, "Grade")
		case len(c.rules.Components) > 0:
			for _, cp := range c.rules.Components {
				head = append(head, fmt.Sprintf("%s (out of %s)", cp.Name, fmtScore(cp.Max)))
			}
		default:
			head = append(head, fmt.Sprintf("Marks (out of %s)", fmtScore(c.rules.Max)))
		}
		head = append(head, "Remarks")
		rows := make([][]string, 0, len(sheet.Students))
		for _, st := range sheet.Students {
			row := []string{st.RollNo, st.AdmissionNo, st.FullName}
			flag := ""
			switch {
			case st.IsAbsent && st.AbsenceReason == "medical":
				flag = "M"
			case st.IsAbsent && st.AbsenceReason == "leave":
				flag = "L"
			case st.IsAbsent:
				flag = "A"
			case st.IsExempt:
				flag = "E"
			}
			switch {
			case c.rules.GradeMode:
				row = append(row, firstNonEmpty(flag, st.Grade))
			case len(c.rules.Components) > 0:
				for _, cp := range c.rules.Components {
					v := flag
					if v == "" {
						if x, ok := st.Components[cp.Code]; ok {
							v = fmtScore(x)
						}
					}
					row = append(row, v)
				}
			default:
				v := flag
				if v == "" && st.Marks != nil {
					v = fmtScore(*st.Marks)
				}
				row = append(row, v)
			}
			rows = append(rows, append(row, st.Remarks))
		}
		base := strings.NewReplacer("/", "-", " ", "-").Replace(fmt.Sprintf("%s-%s-%s-%s", sheet.Exam.Name, sheet.Paper.ClassName,
			sheet.Section.Name, sheet.Paper.SubjectName))
		if format == "xlsx" {
			name = base + ".xlsx"
			cells := make([][]xlsx.Cell, len(rows))
			for i, r := range rows {
				cells[i] = make([]xlsx.Cell, len(r))
				for j, v := range r {
					cells[i][j] = xlsx.T(v)
				}
			}
			widths := make([]int, len(head))
			widths[2] = 28
			return xlsx.Write(&buf, "Marks", head, cells, widths)
		}
		name = base + ".csv"
		buf.WriteString("\xef\xbb\xbf")
		w := csv.NewWriter(&buf)
		_ = w.Write(head)
		_ = w.WriteAll(rows)
		return w.Error()
	})
	return buf.Bytes(), name, err
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
