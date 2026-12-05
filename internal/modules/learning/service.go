package learning

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Permissions owned by learning.
const (
	permView   = "learning.homework.view"
	permAssign = "learning.homework.assign"
	permManage = "learning.homework.manage"
)

// File owner types (registered in Files).
const (
	ownerHomework   = "homework"
	ownerSubmission = "homework_submission"
)

// Upload is a pending file and where to PUT its bytes.
type Upload struct {
	FileID    uuid.UUID         `json:"file_id"`
	FileName  string            `json:"file_name"`
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt time.Time         `json:"expires_at"`
}

// Link is a short-lived download link.
type Link struct {
	FileName  string    `json:"file_name"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Files is what Learning needs from Files (adapted in internal/app, D016).
type Files interface {
	// CompleteInTx completes (or accepts an already ready) file of ownerType uploaded by uploader.
	CompleteInTx(ctx context.Context, tx pgx.Tx, tenantID, id uuid.UUID, ownerType string, uploader uuid.UUID) error
	// UploadFor registers a pending file for a user whose right to upload Learning has checked.
	UploadFor(ctx context.Context, tenantID, uploader uuid.UUID, ownerType, fileName, mime string, size int64, m audit.Meta) (Upload, error)
	// Link signs a download of a ready file of ownerType.
	Link(ctx context.Context, tenantID, id uuid.UUID, ownerType string) (Link, error)
}

// Service is homework.
type Service struct {
	db    *pgxpool.Pool
	clock clock.Clock
	files Files
}

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action string, id uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: action, EntityType: "homework",
		EntityID: &id, BranchID: branchID, Before: before, After: after}, m)
}

func (s *Service) zone(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) *time.Location {
	if tz, err := q.LnTenantZone(ctx, tenantID); err == nil {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return time.UTC
}

func seesAll(p *auth.Principal) bool { return p.Can(permView) || p.Can(permManage) }

// mayEdit: managers edit any homework; teachers edit homework of a section subject they teach, or that they set.
func mayEdit(ctx context.Context, q *sqlc.Queries, p *auth.Principal, sectionID, subjectID uuid.UUID, createdBy *uuid.UUID) (bool, error) {
	if p.Can(permManage) {
		return true, nil
	}
	if !p.Can(permAssign) {
		return false, nil
	}
	if createdBy != nil && *createdBy == p.UserID {
		return true, nil
	}
	return q.LnTeaches(ctx, sqlc.LnTeachesParams{TenantID: p.TenantID, SectionID: sectionID, SubjectID: subjectID, UserID: &p.UserID})
}

func attachments(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]Attachment, error) {
	out := map[uuid.UUID]Attachment{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.LnFiles(ctx, sqlc.LnFilesParams{TenantID: tenantID, Ids: ids})
	for _, r := range rows {
		out[r.ID] = Attachment(r)
	}
	return out, err
}

func pick(all map[uuid.UUID]Attachment, ids []uuid.UUID) []Attachment {
	out := []Attachment{}
	for _, id := range ids {
		if a, ok := all[id]; ok {
			out = append(out, a)
		}
	}
	return out
}

// ── Homework ──

// Filter narrows the homework list.
type Filter struct {
	BranchID, SectionID, SubjectID *uuid.UUID
	Status                         string
	From, To                       *time.Time
}

// List returns homework, latest due first. Teachers without view see their own sections' homework.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter, page httpx.PageParams) ([]HomeworkSummary, httpx.ListMeta, error) {
	arg := sqlc.LnHomeworkListParams{TenantID: p.TenantID, BranchIds: p.BranchIDs, BranchID: f.BranchID,
		SectionID: f.SectionID, SubjectID: f.SubjectID, FromAt: f.From, ToAt: f.To,
		Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
	if f.Status != "" {
		arg.Status = &f.Status
	}
	if !seesAll(p) {
		arg.TeacherID = &p.UserID
	}
	if page.Cursor != nil {
		arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
	}
	out := []HomeworkSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnHomeworkList(ctx, arg)
		for _, r := range rows {
			out = append(out, HomeworkSummary{ID: r.ID, BranchID: r.BranchID, SectionID: r.SectionID, SectionName: r.SectionName,
				ClassName: r.ClassName, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title,
				AssignedOn: Date{r.AssignedOn.Time}, DueAt: r.DueAt, MaxMarks: r.MaxMarks, AllowLate: r.AllowLate,
				Status: r.Status, PublishedAt: r.PublishedAt, AttachmentCount: r.AttachmentCount,
				StudentCount: r.StudentCount, SubmittedCount: r.SubmittedCount, GradedCount: r.GradedCount})
		}
		return err
	})
	if err != nil {
		return nil, httpx.ListMeta{}, err
	}
	meta := httpx.ListMeta{Limit: page.Limit}
	if len(out) > page.Limit {
		out = out[:page.Limit]
		last := out[len(out)-1]
		meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.DueAt, ID: last.ID}.Encode()
	}
	return out, meta, nil
}

// load reads homework the caller may see and whether they may edit it.
func (s *Service) load(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (sqlc.LnHomeworkRow, bool, error) {
	r, err := q.LnHomework(ctx, sqlc.LnHomeworkParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && !p.CanAccessBranch(r.BranchID) {
		return r, false, errHomework
	}
	if err != nil {
		return r, false, err
	}
	edit, err := mayEdit(ctx, q, p, r.SectionID, r.SubjectID, r.CreatedBy)
	if err != nil {
		return r, false, err
	}
	if !edit && !seesAll(p) {
		return r, false, errHomework
	}
	return r, edit, nil
}

func (s *Service) homework(ctx context.Context, q *sqlc.Queries, r sqlc.LnHomeworkRow, edit bool) (Homework, error) {
	files, err := attachments(ctx, q, r.TenantID, r.Attachments)
	return Homework{ID: r.ID, BranchID: r.BranchID, BranchName: r.BranchName, AcademicYearID: r.AcademicYearID,
		SectionID: r.SectionID, SectionName: r.SectionName, ClassName: r.ClassName, SubjectID: r.SubjectID,
		SubjectName: r.SubjectName, Title: r.Title, Description: r.Description, AssignedOn: Date{r.AssignedOn.Time},
		DueAt: r.DueAt, MaxMarks: r.MaxMarks, AllowLate: r.AllowLate, Status: r.Status, PublishedAt: r.PublishedAt,
		Attachments: pick(files, r.Attachments), CreatedByName: r.CreatedByName, SubmittedCount: r.SubmittedCount,
		GradedCount: r.GradedCount, CreatedAt: r.CreatedAt, CanEdit: edit}, err
}

func (s *Service) reload(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Homework, error) {
	r, edit, err := s.load(ctx, q, p, id)
	if err != nil {
		return Homework{}, err
	}
	return s.homework(ctx, q, r, edit)
}

// Get returns one homework.
func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID) (Homework, error) {
	var out Homework
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.reload(ctx, q, p, id)
		return err
	})
	return out, err
}

type parsedHomework struct {
	sectionID, subjectID uuid.UUID
	title                string
	description          *string
	assignedOn           *time.Time
	dueAt                time.Time
	maxMarks             *int16
	files                []uuid.UUID
}

func parseHomework(in homeworkRequest) (parsedHomework, error) {
	h := parsedHomework{sectionID: uuid.MustParse(in.SectionID), subjectID: uuid.MustParse(in.SubjectID),
		title: strings.TrimSpace(in.Title), description: trimPtr(in.Description)}
	if h.title == "" {
		return h, fieldErr("title", "required", "Enter a title.")
	}
	if in.AssignedOn != nil {
		d, _ := time.Parse(time.DateOnly, *in.AssignedOn) // validated by the request tag
		h.assignedOn = &d
	}
	due, err := time.Parse(time.RFC3339, in.DueAt)
	if err != nil {
		return h, fieldErr("due_at", "datetime", "Must be a date and time (RFC 3339).")
	}
	h.dueAt = due
	if in.MaxMarks != nil {
		m := int16(*in.MaxMarks) //nolint:gosec // validated 1..1000
		h.maxMarks = &m
	}
	h.files, err = parseIDs("attachments", in.Attachments)
	return h, err
}

// target checks the section and subject and returns the section.
func (s *Service) target(ctx context.Context, q *sqlc.Queries, p *auth.Principal, h parsedHomework, createdBy *uuid.UUID) (sqlc.LnSectionRow, error) {
	sec, err := q.LnSection(ctx, sqlc.LnSectionParams{TenantID: p.TenantID, ID: h.sectionID})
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
		AcademicYearID: sec.AcademicYearID, SubjectID: h.subjectID}); database.IsNoRows(err) {
		return sec, fieldErr("subject_id", "not_taught", "This subject isn't taught in the section's class.")
	} else if err != nil {
		return sec, err
	}
	ok, err := mayEdit(ctx, q, p, h.sectionID, h.subjectID, createdBy)
	if err != nil {
		return sec, err
	}
	if !ok {
		return sec, errNotYours
	}
	return sec, nil
}

// dates fills assigned_on (default: today at the school) and checks the due time is after its start.
func (s *Service) dates(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, h *parsedHomework) error {
	loc := s.zone(ctx, q, tenantID)
	if h.assignedOn == nil {
		now := s.clock.Now().In(loc)
		d := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		h.assignedOn = &d
	}
	a := *h.assignedOn
	if !h.dueAt.After(time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, loc)) {
		return fieldErr("due_at", "after_assigned", "The due time must be after the day it is set.")
	}
	return nil
}

// completeFiles completes handout uploads that aren't already on the homework.
func (s *Service) completeFiles(ctx context.Context, tx pgx.Tx, p *auth.Principal, ids, existing []uuid.UUID, owner string) error {
	for _, id := range ids {
		if slices.Contains(existing, id) {
			continue
		}
		if err := s.files.CompleteInTx(ctx, tx, p.TenantID, id, owner, p.UserID); err != nil {
			return err
		}
	}
	return nil
}

// Create sets homework as a draft, or publishes it at once.
func (s *Service) Create(ctx context.Context, p *auth.Principal, in homeworkRequest, m audit.Meta) (Homework, error) {
	h, err := parseHomework(in)
	if err != nil {
		return Homework{}, err
	}
	var out Homework
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		sec, err := s.target(ctx, q, p, h, nil)
		if err != nil {
			return err
		}
		if err := s.dates(ctx, q, p.TenantID, &h); err != nil {
			return err
		}
		if err := s.completeFiles(ctx, tx, p, h.files, nil, ownerHomework); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		arg := sqlc.LnInsertHomeworkParams{ID: id, TenantID: p.TenantID, BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID,
			SectionID: h.sectionID, SubjectID: h.subjectID, Title: h.title, Description: h.description,
			AssignedOn: pgtype.Date{Time: *h.assignedOn, Valid: true}, DueAt: h.dueAt, MaxMarks: h.maxMarks,
			AllowLate: in.AllowLate, Status: StatusDraft, Attachments: h.files, CreatedBy: &p.UserID}
		if in.Publish {
			now := s.clock.Now()
			arg.Status, arg.PublishedAt = StatusPublished, &now
		}
		if err := q.LnInsertHomework(ctx, arg); err != nil {
			return err
		}
		if out, err = s.reload(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "learning.homework.create", id, &sec.BranchID, nil, out, m)
	})
	return out, err
}

// Update edits homework; once published its section and subject stay. publish=true also publishes a draft.
func (s *Service) Update(ctx context.Context, p *auth.Principal, id uuid.UUID, in homeworkRequest, m audit.Meta) (Homework, error) {
	h, err := parseHomework(in)
	if err != nil {
		return Homework{}, err
	}
	var out Homework
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYours
		}
		if r.Status == StatusPublished && (r.SectionID != h.sectionID || r.SubjectID != h.subjectID) {
			return errMoveClass
		}
		before, err := s.homework(ctx, q, r, edit)
		if err != nil {
			return err
		}
		sec, err := s.target(ctx, q, p, h, r.CreatedBy)
		if err != nil {
			return err
		}
		if h.assignedOn == nil {
			a := r.AssignedOn.Time
			h.assignedOn = &a
		}
		if err := s.dates(ctx, q, p.TenantID, &h); err != nil {
			return err
		}
		if err := s.completeFiles(ctx, tx, p, h.files, r.Attachments, ownerHomework); err != nil {
			return err
		}
		if err := q.LnUpdateHomework(ctx, sqlc.LnUpdateHomeworkParams{TenantID: p.TenantID, ID: id, SectionID: h.sectionID,
			SubjectID: h.subjectID, BranchID: sec.BranchID, AcademicYearID: sec.AcademicYearID, Title: h.title,
			Description: h.description, AssignedOn: pgtype.Date{Time: *h.assignedOn, Valid: true}, DueAt: h.dueAt,
			MaxMarks: h.maxMarks, AllowLate: in.AllowLate, Attachments: h.files}); err != nil {
			return err
		}
		if in.Publish && r.Status == StatusDraft {
			if err := q.LnPublishHomework(ctx, sqlc.LnPublishHomeworkParams{TenantID: p.TenantID, ID: id}); err != nil {
				return err
			}
		}
		if out, err = s.reload(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "learning.homework.update", id, &sec.BranchID, before, out, m)
	})
	return out, err
}

// Publish shows a draft to families.
func (s *Service) Publish(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Homework, error) {
	var out Homework
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYours
		}
		if r.Status != StatusDraft {
			return errPublished
		}
		if err := q.LnPublishHomework(ctx, sqlc.LnPublishHomeworkParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if out, err = s.reload(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "learning.homework.publish", id, &r.BranchID,
			map[string]any{"status": r.Status}, map[string]any{"status": out.Status}, m)
	})
	return out, err
}

// Delete removes homework nobody has handed work in for.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYours
		}
		if r.SubmittedCount > 0 {
			return errHasWork
		}
		before, err := s.homework(ctx, q, r, edit)
		if err != nil {
			return err
		}
		if err := q.LnDeleteHomework(ctx, sqlc.LnDeleteHomeworkParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "learning.homework.delete", id, &r.BranchID, before, nil, m)
	})
}

// Target is a section subject homework can be set for.
type Target struct {
	SectionID   uuid.UUID `json:"section_id"`
	SectionName string    `json:"section_name"`
	ClassID     uuid.UUID `json:"class_id"`
	ClassName   string    `json:"class_name"`
	BranchID    uuid.UUID `json:"branch_id"`
	SubjectID   uuid.UUID `json:"subject_id"`
	SubjectName string    `json:"subject_name"`
}

// Targets lists the section subjects of active years the caller may set homework for.
func (s *Service) Targets(ctx context.Context, p *auth.Principal) ([]Target, error) {
	arg := sqlc.LnTargetsParams{TenantID: p.TenantID, BranchIds: p.BranchIDs}
	if !p.Can(permManage) {
		arg.UserID = &p.UserID
	}
	out := []Target{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnTargets(ctx, arg)
		for _, r := range rows {
			out = append(out, Target(r))
		}
		return err
	})
	return out, err
}
