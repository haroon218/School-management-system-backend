package exams

import (
	"context"
	"fmt"
	"html/template"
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
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Report card designer (E7, D100): which blocks each class level's report card prints and in what order, a bank of
// ready-made remarks, bulk remarks entry, the issue date printed on cards and guardians' acknowledgement.

const (
	maxLayouts       = 20
	maxRemarks       = 300
	maxBulkRemarks   = 300
	maxSignatures    = 4
	maxSignatureLen  = 40
	maxHeadingLen    = 80
	maxFooterLen     = 300
	maxRemarkBankLen = 300
	maxAckComment    = 500
)

// Report card blocks. The header and the student's details always print. Rank and attendance are cells of the
// summary; the rest print as sections in the layout's order.
const (
	BlockMarks        = "marks"
	BlockGraded       = "graded"
	BlockSummary      = "summary"
	BlockRank         = "rank"
	BlockAttendance   = "attendance"
	BlockGraph        = "graph"
	BlockCoScholastic = "co_scholastic"
	BlockAchievements = "achievements"
	BlockRemarks      = "remarks"
	BlockGradeKey     = "grade_key"
	BlockSignatures   = "signatures"
)

// AllBlocks is the built-in order: what a school gets before it designs its own layout.
var AllBlocks = []string{BlockMarks, BlockSummary, BlockRank, BlockAttendance, BlockGraded, BlockCoScholastic,
	BlockAchievements, BlockRemarks, BlockSignatures}

var knownBlocks = []string{BlockMarks, BlockGraded, BlockSummary, BlockRank, BlockAttendance, BlockGraph,
	BlockCoScholastic, BlockAchievements, BlockRemarks, BlockGradeKey, BlockSignatures}

var defaultSignatures = []string{"Class teacher", "Principal", "Parent / guardian"}

// CardLayout is what a report card prints.
type CardLayout struct {
	ID         *uuid.UUID `json:"id"` // nil: the built-in layout
	Name       string     `json:"name"`
	Blocks     []string   `json:"blocks"`
	Heading    string     `json:"heading"`
	FooterNote string     `json:"footer_note"`
	Signatures []string   `json:"signatures"`
}

// Has reports whether the layout prints a block.
func (l CardLayout) Has(block string) bool { return slices.Contains(l.Blocks, block) }

// BuiltinLayout is used when a school has no layout of its own.
func BuiltinLayout() CardLayout {
	return CardLayout{Name: "Standard", Blocks: slices.Clone(AllBlocks), Signatures: slices.Clone(defaultSignatures)}
}

// Layout is a saved report card layout and the class levels that use it.
type Layout struct {
	ID            uuid.UUID   `json:"id"`
	Name          string      `json:"name"`
	IsDefault     bool        `json:"is_default"`
	Blocks        []string    `json:"blocks"`
	Heading       string      `json:"heading"`
	FooterNote    string      `json:"footer_note"`
	Signatures    []string    `json:"signatures"`
	ClassLevelIDs []uuid.UUID `json:"class_level_ids"`
	UpdatedAt     time.Time   `json:"updated_at"`
}

// LayoutInput is the body of POST/PUT /exams/report-card-layouts.
type LayoutInput struct {
	Name          string      `json:"name"`
	IsDefault     bool        `json:"is_default"`
	Blocks        []string    `json:"blocks"`
	Heading       string      `json:"heading"`
	FooterNote    string      `json:"footer_note"`
	Signatures    []string    `json:"signatures"`
	ClassLevelIDs []uuid.UUID `json:"class_level_ids"`
}

var (
	errLayout          = apperr.NotFound("report card layout")
	errDefaultLayout   = apperr.Conflict("default_layout", "The default layout can't be deleted. Make another layout the default first.")
	errKeepLayout      = apperr.Conflict("default_layout", "Make another layout the default instead; a school always has one once it has layouts.")
	errTooManyLayouts  = apperr.Conflict("too_many_layouts", "A school can have up to 20 report card layouts.")
	errRemark          = apperr.NotFound("remark")
	errTooManyRemarks  = apperr.Conflict("too_many_remarks", "The remarks bank holds up to 300 remarks.")
	errAckNotAllowed   = apperr.Conflict("not_published", "Only a published report card can be acknowledged.")
	errBulkRemarksSize = apperr.Validation([]apperr.FieldError{fe("items", "invalid", "Send between 1 and 300 remarks.")})
)

func layoutOf(r sqlc.RlListRow) Layout {
	return Layout{ID: r.ID, Name: r.Name, IsDefault: r.IsDefault, Blocks: r.Blocks, Heading: r.Heading,
		FooterNote: r.FooterNote, Signatures: r.Signatures, ClassLevelIDs: r.ClassLevelIds, UpdatedAt: r.UpdatedAt}
}

// checkLayout trims and validates a layout; blocks keep their order with duplicates dropped.
func checkLayout(in *LayoutInput) []apperr.FieldError {
	var errs []apperr.FieldError
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		errs = append(errs, fe("name", "invalid", "Enter a name of up to 60 characters."))
	}
	blocks := make([]string, 0, len(in.Blocks))
	for _, b := range in.Blocks {
		if !slices.Contains(knownBlocks, b) {
			errs = append(errs, fe("blocks", "invalid", fmt.Sprintf("%q isn't a report card block.", b)))
			continue
		}
		if !slices.Contains(blocks, b) {
			blocks = append(blocks, b)
		}
	}
	in.Blocks = blocks
	if len(blocks) == 0 && len(errs) == 0 {
		errs = append(errs, fe("blocks", "required", "Choose at least one block to print."))
	}
	if !slices.Contains(blocks, BlockMarks) && !slices.Contains(blocks, BlockSummary) && len(blocks) > 0 {
		errs = append(errs, fe("blocks", "no_result", "Print the marks table or the summary, or the card has no result on it."))
	}
	in.Heading = strings.TrimSpace(in.Heading)
	if len([]rune(in.Heading)) > maxHeadingLen {
		errs = append(errs, fe("heading", "too_long", "Keep the heading under 80 characters."))
	}
	in.FooterNote = strings.TrimSpace(in.FooterNote)
	if len([]rune(in.FooterNote)) > maxFooterLen {
		errs = append(errs, fe("footer_note", "too_long", "Keep the footer note under 300 characters."))
	}
	sigs := make([]string, 0, len(in.Signatures))
	for _, sg := range in.Signatures {
		if sg = strings.TrimSpace(sg); sg != "" {
			sigs = append(sigs, sg)
		}
	}
	in.Signatures = sigs
	if len(sigs) > maxSignatures {
		errs = append(errs, fe("signatures", "too_many", "Print up to 4 signatures."))
	}
	for _, sg := range sigs {
		if len([]rune(sg)) > maxSignatureLen {
			errs = append(errs, fe("signatures", "too_long", "Keep each signature label under 40 characters."))
			break
		}
	}
	if slices.Contains(blocks, BlockSignatures) && len(sigs) == 0 {
		in.Signatures = slices.Clone(defaultSignatures)
	}
	in.ClassLevelIDs = uniqueIDs(in.ClassLevelIDs)
	return errs
}

// Layouts lists the school's report card layouts, default first.
func (s *Service) Layouts(ctx context.Context, p *auth.Principal) ([]Layout, error) {
	out := []Layout{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RlList(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, layoutOf(r))
		}
		return err
	})
	return out, err
}

// SaveLayout creates (id nil) or replaces a layout. The first layout becomes the default; making a layout the
// default takes it from the previous one. Class levels assigned here move from any other layout.
func (s *Service) SaveLayout(ctx context.Context, p *auth.Principal, id *uuid.UUID, in LayoutInput, m audit.Meta) (Layout, error) {
	if errs := checkLayout(&in); len(errs) > 0 {
		return Layout{}, apperr.Validation(errs)
	}
	var out Layout
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RlList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		var before *Layout
		layoutID := newID()
		if id != nil {
			i := slices.IndexFunc(rows, func(r sqlc.RlListRow) bool { return r.ID == *id })
			if i < 0 {
				return errLayout
			}
			b := layoutOf(rows[i])
			before, layoutID = &b, *id
			if b.IsDefault && !in.IsDefault {
				return errKeepLayout
			}
		} else {
			if len(rows) >= maxLayouts {
				return errTooManyLayouts
			}
			if len(rows) == 0 {
				in.IsDefault = true
			}
		}
		taken, err := q.RlNameTaken(ctx, sqlc.RlNameTakenParams{TenantID: p.TenantID, Name: in.Name, ID: layoutID})
		if err != nil {
			return err
		}
		if taken {
			return apperr.Validation([]apperr.FieldError{fe("name", "taken", "Another layout has this name.")})
		}
		if n, err := q.RrLevelsValid(ctx, sqlc.RrLevelsValidParams{TenantID: p.TenantID, Ids: in.ClassLevelIDs}); err != nil {
			return err
		} else if int(n) != len(in.ClassLevelIDs) {
			return apperr.Validation([]apperr.FieldError{fe("class_level_ids", "exists", "A class level wasn't found.")})
		}
		if in.IsDefault {
			if err := q.RlClearDefault(ctx, sqlc.RlClearDefaultParams{TenantID: p.TenantID, ID: layoutID}); err != nil {
				return err
			}
		}
		if err := q.RlUpsert(ctx, sqlc.RlUpsertParams{ID: layoutID, TenantID: p.TenantID, Name: in.Name,
			IsDefault: in.IsDefault, Blocks: in.Blocks, Heading: in.Heading, FooterNote: in.FooterNote,
			Signatures: in.Signatures, UserID: &p.UserID}); err != nil {
			return err
		}
		if err := q.RlClearLevels(ctx, sqlc.RlClearLevelsParams{TenantID: p.TenantID, LayoutID: layoutID, ClassLevelIds: in.ClassLevelIDs}); err != nil {
			return err
		}
		if len(in.ClassLevelIDs) > 0 {
			if err := q.RlAddLevels(ctx, sqlc.RlAddLevelsParams{TenantID: p.TenantID, LayoutID: layoutID, ClassLevelIds: in.ClassLevelIDs}); err != nil {
				return err
			}
		}
		after, err := q.RlList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		for _, r := range after {
			if r.ID == layoutID {
				out = layoutOf(r)
			}
		}
		action := "exams.report_layouts.create"
		if before != nil {
			action = "exams.report_layouts.update"
		}
		return s.audit(ctx, tx, p, action, "report_card_layout", layoutID, nil, before, out, m)
	})
	return out, err
}

// DeleteLayout removes a non-default layout; its class levels fall back to the default.
func (s *Service) DeleteLayout(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RlList(ctx, p.TenantID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rows, func(r sqlc.RlListRow) bool { return r.ID == id }) {
			return errLayout
		}
		n, err := q.RlDelete(ctx, sqlc.RlDeleteParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errDefaultLayout
		}
		return s.audit(ctx, tx, p, "exams.report_layouts.delete", "report_card_layout", id, nil, nil, nil, m)
	})
}

// layoutsFor returns the layout each class prints with.
func layoutsFor(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, classIDs []uuid.UUID) (map[uuid.UUID]CardLayout, error) {
	rows, err := q.RlForClasses(ctx, sqlc.RlForClassesParams{TenantID: tenantID, ClassIds: classIDs})
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]CardLayout{}
	for _, r := range rows {
		id := r.ID
		out[r.ClassID] = CardLayout{ID: &id, Name: r.Name, Blocks: r.Blocks, Heading: r.Heading,
			FooterNote: r.FooterNote, Signatures: r.Signatures}
	}
	return out, nil
}

// ── Remarks bank ─────────────────────────────────────────────────────────

// BankRemark is a ready-made remark suggested for results whose percentage is within [MinPercent, MaxPercent].
type BankRemark struct {
	ID         uuid.UUID `json:"id"`
	Body       string    `json:"body"`
	Kind       string    `json:"kind"` // teacher | principal | both
	MinPercent Score     `json:"min_percent"`
	MaxPercent Score     `json:"max_percent"`
}

// BankRemarkInput is the body of POST/PUT /exams/remark-bank.
type BankRemarkInput struct {
	Body       string `json:"body"`
	Kind       string `json:"kind"`
	MinPercent *Score `json:"min_percent"`
	MaxPercent *Score `json:"max_percent"`
}

func checkBankRemark(in *BankRemarkInput) []apperr.FieldError {
	var errs []apperr.FieldError
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len([]rune(in.Body)) > maxRemarkBankLen {
		errs = append(errs, fe("body", "invalid", "Write a remark of up to 300 characters."))
	}
	if in.Kind == "" {
		in.Kind = "both"
	}
	if !slices.Contains([]string{"teacher", "principal", "both"}, in.Kind) {
		errs = append(errs, fe("kind", "invalid", "Choose teacher, principal or both."))
	}
	lo, hi := Score(0), Score(10000)
	if in.MinPercent != nil {
		lo = *in.MinPercent
	}
	if in.MaxPercent != nil {
		hi = *in.MaxPercent
	}
	if lo < 0 || lo > 10000 {
		errs = append(errs, fe("min_percent", "range", "Enter a percentage from 0 to 100."))
	}
	if hi < 0 || hi > 10000 {
		errs = append(errs, fe("max_percent", "range", "Enter a percentage from 0 to 100."))
	} else if lo > hi {
		errs = append(errs, fe("max_percent", "range", "The upper bound must be at least the lower bound."))
	}
	in.MinPercent, in.MaxPercent = &lo, &hi
	return errs
}

// RemarkBank lists the school's ready-made remarks, highest band first.
func (s *Service) RemarkBank(ctx context.Context, p *auth.Principal) ([]BankRemark, error) {
	out := []BankRemark{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.RbList(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, BankRemark{ID: r.ID, Body: r.Body, Kind: r.Kind, MinPercent: Score(r.MinX100),
				MaxPercent: Score(r.MaxX100)})
		}
		return err
	})
	return out, err
}

// SaveBankRemark adds (id nil) or edits a ready-made remark.
func (s *Service) SaveBankRemark(ctx context.Context, p *auth.Principal, id *uuid.UUID, in BankRemarkInput, m audit.Meta) (BankRemark, error) {
	if errs := checkBankRemark(&in); len(errs) > 0 {
		return BankRemark{}, apperr.Validation(errs)
	}
	out := BankRemark{Body: in.Body, Kind: in.Kind, MinPercent: *in.MinPercent, MaxPercent: *in.MaxPercent}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		out.ID = newID()
		if id != nil {
			ok, err := q.RbExists(ctx, sqlc.RbExistsParams{TenantID: p.TenantID, ID: *id})
			if err != nil {
				return err
			}
			if !ok {
				return errRemark
			}
			out.ID = *id
		} else if n, err := q.RbCount(ctx, p.TenantID); err != nil {
			return err
		} else if n >= maxRemarks {
			return errTooManyRemarks
		}
		if _, err := q.RbUpsert(ctx, sqlc.RbUpsertParams{ID: out.ID, TenantID: p.TenantID, Body: out.Body, Kind: out.Kind,
			MinX100: int64(out.MinPercent), MaxX100: int64(out.MaxPercent), UserID: &p.UserID}); err != nil {
			return err
		}
		action := "exams.remark_bank.create"
		if id != nil {
			action = "exams.remark_bank.update"
		}
		return s.audit(ctx, tx, p, action, "remark_bank", out.ID, nil, nil, out, m)
	})
	return out, err
}

// DeleteBankRemark removes a ready-made remark (remarks already written on results stay).
func (s *Service) DeleteBankRemark(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		n, err := q.RbDelete(ctx, sqlc.RbDeleteParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return errRemark
		}
		return s.audit(ctx, tx, p, "exams.remark_bank.delete", "remark_bank", id, nil, nil, nil, m)
	})
}

// SuggestRemarks picks the bank remarks for a percentage and remark kind (teacher or principal).
func SuggestRemarks(bank []BankRemark, pct Score, kind string) []BankRemark {
	out := []BankRemark{}
	for _, b := range bank {
		if (b.Kind == "both" || b.Kind == kind) && pct >= b.MinPercent && pct <= b.MaxPercent {
			out = append(out, b)
		}
	}
	return out
}

// ── Bulk remarks ─────────────────────────────────────────────────────────

// BulkRemark is one row of PUT /exams/results/remarks; a nil field is left as it is.
type BulkRemark struct {
	ResultID         uuid.UUID `json:"result_id"`
	TeacherRemarks   *string   `json:"teacher_remarks"`
	PrincipalRemarks *string   `json:"principal_remarks"`
}

// BulkRemarksInput is the body of PUT /exams/results/remarks.
type BulkRemarksInput struct {
	Items []BulkRemark `json:"items"`
}

// BulkRemarksResult says how many results changed.
type BulkRemarksResult struct {
	Updated int `json:"updated"`
}

func checkRemarks(prefix string, teacher, principal *string) []apperr.FieldError {
	var errs []apperr.FieldError
	for f, v := range map[string]*string{"teacher_remarks": teacher, "principal_remarks": principal} {
		if v != nil && len([]rune(strings.TrimSpace(*v))) > 500 {
			errs = append(errs, fe(prefix+f, "too_long", "Keep remarks under 500 characters."))
		}
	}
	return errs
}

// SetRemarksBulk writes many results' remarks at once, under the same rules as SetRemarks; all or none are saved.
func (s *Service) SetRemarksBulk(ctx context.Context, p *auth.Principal, in BulkRemarksInput, m audit.Meta) (BulkRemarksResult, error) {
	var out BulkRemarksResult
	if len(in.Items) == 0 || len(in.Items) > maxBulkRemarks {
		return out, errBulkRemarksSize
	}
	var errs []apperr.FieldError
	seen := map[uuid.UUID]bool{}
	for i, it := range in.Items {
		prefix := fmt.Sprintf("items[%d].", i)
		if seen[it.ResultID] {
			errs = append(errs, fe(prefix+"result_id", "duplicate", "This result is listed twice."))
		}
		seen[it.ResultID] = true
		errs = append(errs, checkRemarks(prefix, it.TeacherRemarks, it.PrincipalRemarks)...)
	}
	if errs != nil {
		return out, apperr.Validation(errs)
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		for _, it := range in.Items {
			src, err := s.resultSource(ctx, q, p, it.ResultID)
			if err != nil {
				return err
			}
			changed, err := s.writeRemarks(ctx, tx, q, p, src, it.TeacherRemarks, it.PrincipalRemarks, m)
			if err != nil {
				return err
			}
			if changed {
				out.Updated++
			}
		}
		return nil
	})
	return out, err
}

// writeRemarks applies the remark rules (not once locked; the class teacher or a results manager writes the
// teacher's remarks; only a manager writes the principal's) and saves a change.
func (s *Service) writeRemarks(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, src sqlc.ResSourceRow,
	teacherIn, principalIn *string, m audit.Meta) (bool, error) {
	if src.Status == StatusLocked {
		return false, errResultsLocked
	}
	manager := p.Can(permResultsManage)
	teacher, principal := src.TeacherRemarks, src.PrincipalRemarks
	if teacherIn != nil && strings.TrimSpace(*teacherIn) != teacher {
		if !manager && !(p.Can(permResultsRemark) && src.ClassTeacherUserID == p.UserID) {
			return false, errNotYourSection
		}
		teacher = strings.TrimSpace(*teacherIn)
	}
	if principalIn != nil && strings.TrimSpace(*principalIn) != principal {
		if !manager {
			return false, errPrincipalOnly
		}
		principal = strings.TrimSpace(*principalIn)
	}
	if teacher == src.TeacherRemarks && principal == src.PrincipalRemarks {
		return false, nil
	}
	if err := q.ResSetRemarks(ctx, sqlc.ResSetRemarksParams{TeacherRemarks: teacher, PrincipalRemarks: principal,
		TenantID: p.TenantID, ID: src.ID}); err != nil {
		return false, err
	}
	return true, s.audit(ctx, tx, p, "exams.results.remarks", "result", src.ID, &src.BranchID,
		map[string]any{"teacher_remarks": src.TeacherRemarks, "principal_remarks": src.PrincipalRemarks},
		map[string]any{"teacher_remarks": teacher, "principal_remarks": principal}, m)
}

// ── Issue date ───────────────────────────────────────────────────────────

// IssueDateInput is the body of PUT /exams/{id}/report-cards/issue-date (and the aggregation's); null clears it.
type IssueDateInput struct {
	IssueDate *string `json:"issue_date"`
}

// IssueDate is the date printed on an exam's or aggregation's report cards.
type IssueDate struct {
	IssueDate *string `json:"issue_date"`
}

// SetIssueDate sets (or clears) the date printed on report cards; without one, cards show the publish date.
func (s *Service) SetIssueDate(ctx context.Context, p *auth.Principal, examID, aggID uuid.UUID, in IssueDateInput, m audit.Meta) (IssueDate, error) {
	var d pgtype.Date
	if in.IssueDate != nil && *in.IssueDate != "" {
		t, err := time.Parse(time.DateOnly, *in.IssueDate)
		if err != nil {
			return IssueDate{}, apperr.Validation([]apperr.FieldError{fe("issue_date", "invalid", "Enter a date as YYYY-MM-DD.")})
		}
		d = pgtype.Date{Time: t, Valid: true}
	}
	out := IssueDate{}
	if d.Valid {
		v := d.Time.Format(time.DateOnly)
		out.IssueDate = &v
	}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		entity, id := "exam", examID
		var branch uuid.UUID
		if examID != uuid.Nil {
			x, err := s.exam(ctx, q, p, examID)
			if err != nil {
				return err
			}
			branch = x.BranchID
			if _, err := q.RlSetExamIssueDate(ctx, sqlc.RlSetExamIssueDateParams{IssueDate: d, TenantID: p.TenantID, ID: examID}); err != nil {
				return err
			}
		} else {
			a, err := s.aggregation(ctx, q, p, aggID)
			if err != nil {
				return err
			}
			entity, id, branch = "result_aggregation", aggID, a.BranchID
			if _, err := q.RlSetAggIssueDate(ctx, sqlc.RlSetAggIssueDateParams{IssueDate: d, TenantID: p.TenantID, ID: aggID}); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, p, "exams.report_cards.issue_date", entity, id, &branch, nil, out, m)
	})
	return out, err
}

// ── Acknowledgement ──────────────────────────────────────────────────────

// AckInput is the body of POST /my/results/{id}/acknowledge.
type AckInput struct {
	Comment string `json:"comment"`
}

// Ack is a guardian's confirmation that they have seen a report card.
type Ack struct {
	AcknowledgedAt time.Time `json:"acknowledged_at"`
	Comment        string    `json:"comment"`
}

// Acknowledge records that a guardian has seen their child's published report card; acknowledging again updates
// the comment and time.
func (s *Service) Acknowledge(ctx context.Context, p *auth.Principal, id uuid.UUID, in AckInput, m audit.Meta) (Ack, error) {
	in.Comment = strings.TrimSpace(in.Comment)
	if len([]rune(in.Comment)) > maxAckComment {
		return Ack{}, apperr.Validation([]apperr.FieldError{fe("comment", "too_long", "Keep the note under 500 characters.")})
	}
	out := Ack{AcknowledgedAt: s.clock.Now().UTC(), Comment: in.Comment}
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		_, src, err := s.myResult(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := q.AckUpsert(ctx, sqlc.AckUpsertParams{TenantID: p.TenantID, ResultID: id, UserID: p.UserID,
			Comment: in.Comment, At: out.AcknowledgedAt}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "exams.results.acknowledge", "result", id, &src.BranchID, nil, out, m)
	})
	return out, err
}

// ── Report card rendering helpers ────────────────────────────────────────

// GradeKeyRow is a grade band printed in a report card's grade key.
type GradeKeyRow struct {
	Grade  string `json:"grade"`
	Min    Score  `json:"min_percent"`
	Max    Score  `json:"max_percent"`
	Remark string `json:"remark"`
}

// subjectGraph draws marks subjects' percentages as horizontal bars (inline SVG, prints without scripts).
func subjectGraph(subs []ResultSubject) template.HTML {
	type bar struct {
		name string
		pct  Score
		pass bool
	}
	var bars []bar
	for _, sj := range subs {
		if sj.Mode == "marks" && sj.Percentage != nil {
			bars = append(bars, bar{sj.SubjectName, *sj.Percentage, sj.IsPass})
		}
	}
	if len(bars) == 0 {
		return ""
	}
	const rowH, labelW, barW, width = 18, 150, 420, 620
	h := len(bars)*rowH + 22
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="graph" viewBox="0 0 %d %d" width="100%%" role="img" aria-label="Subject percentages">`, width, h)
	for _, x := range []int{0, 25, 50, 75, 100} {
		gx := labelW + barW*x/100
		fmt.Fprintf(&b, `<line x1="%d" y1="0" x2="%d" y2="%d" stroke="#e4e7eb"/>`, gx, gx, h-16)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="9" fill="#52606d" text-anchor="middle">%d%%</text>`, gx, h-4, x)
	}
	for i, br := range bars {
		y := i * rowH
		w := int(min(max(int64(br.pct), 0), 10000)) * barW / 10000
		fill := "#3e5c76"
		if !br.pass {
			fill = "#ab091e"
		}
		name := template.HTMLEscapeString(br.name)
		if r := []rune(br.name); len(r) > 24 {
			name = template.HTMLEscapeString(string(r[:23])) + "…"
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#1f2933" text-anchor="end">%s</text>`, labelW-6, y+12, name)
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="12" rx="2" fill="%s"/>`, labelW, y+3, max(w, 1), fill)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="9" fill="#1f2933">%s%%</text>`, labelW+max(w, 1)+4, y+12, br.pct.String())
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// signatureName is the name printed under a signature label, where the card knows it.
func signatureName(c ReportCard, label string) string {
	switch strings.ToLower(label) {
	case "class teacher":
		return c.ClassTeacherName
	case "principal", "head teacher", "headmaster", "headmistress":
		return c.School.PrincipalName
	}
	return ""
}

// ── Handlers ─────────────────────────────────────────────────────────────

func (h *handler) layouts(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.Layouts(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveLayout(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id *uuid.UUID
		if !create {
			v, err := urlID(r, "id", "Report card layout")
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			id = &v
		}
		var in LayoutInput
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.SaveLayout(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		reply(w, r, code, out, err)
	}
}

func (h *handler) deleteLayout(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Report card layout")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteLayout(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) remarkBank(w http.ResponseWriter, r *http.Request) {
	out, err := h.svc.RemarkBank(r.Context(), auth.MustPrincipal(r.Context()))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) saveBankRemark(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id *uuid.UUID
		if !create {
			v, err := urlID(r, "id", "Remark")
			if err != nil {
				httpx.Error(w, r, err)
				return
			}
			id = &v
		}
		var in BankRemarkInput
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		out, err := h.svc.SaveBankRemark(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
		code := http.StatusOK
		if create {
			code = http.StatusCreated
		}
		reply(w, r, code, out, err)
	}
}

func (h *handler) deleteBankRemark(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Remark")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	noContent(w, r, h.svc.DeleteBankRemark(r.Context(), auth.MustPrincipal(r.Context()), id, audit.MetaFrom(r)))
}

func (h *handler) bulkRemarks(w http.ResponseWriter, r *http.Request) {
	var in BulkRemarksInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.SetRemarksBulk(r.Context(), auth.MustPrincipal(r.Context()), in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}

func (h *handler) issueDate(exam bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := urlID(r, "id", map[bool]string{true: "Exam", false: "Aggregation"}[exam])
		if err != nil {
			httpx.Error(w, r, err)
			return
		}
		var in IssueDateInput
		if !httpx.DecodeAndValidate(w, r, &in) {
			return
		}
		examID, aggID := id, uuid.Nil
		if !exam {
			examID, aggID = uuid.Nil, id
		}
		out, err := h.svc.SetIssueDate(r.Context(), auth.MustPrincipal(r.Context()), examID, aggID, in, audit.MetaFrom(r))
		reply(w, r, http.StatusOK, out, err)
	}
}

func (h *handler) acknowledge(w http.ResponseWriter, r *http.Request) {
	id, err := urlID(r, "id", "Result")
	if err != nil {
		httpx.Error(w, r, err)
		return
	}
	var in AckInput
	if !httpx.DecodeAndValidate(w, r, &in) {
		return
	}
	out, err := h.svc.Acknowledge(r.Context(), auth.MustPrincipal(r.Context()), id, in, audit.MetaFrom(r))
	reply(w, r, http.StatusOK, out, err)
}
