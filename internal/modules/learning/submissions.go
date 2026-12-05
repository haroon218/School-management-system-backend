package learning

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Submissions: the roster, teachers recording and grading work, and staff downloads.

func (s *Service) roster(ctx context.Context, q *sqlc.Queries, r sqlc.LnHomeworkRow) ([]RosterEntry, error) {
	rows, err := q.LnRoster(ctx, sqlc.LnRosterParams{TenantID: r.TenantID, SectionID: &r.SectionID, HomeworkID: r.ID})
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, x := range rows {
		ids = append(ids, x.Attachments...)
	}
	files, err := attachments(ctx, q, r.TenantID, ids)
	if err != nil {
		return nil, err
	}
	now := s.clock.Now()
	out := make([]RosterEntry, len(rows))
	for i, x := range rows {
		out[i] = RosterEntry{StudentID: x.StudentID, AdmissionNo: x.AdmissionNo, FullName: x.FullName, RollNo: x.RollNo,
			Status: rosterStatus(x.Status, r.DueAt, now), SubmittedAt: x.SubmittedAt, Late: x.Late != nil && *x.Late,
			Content: x.Content, Attachments: pick(files, x.Attachments), Marks: x.Marks, Feedback: x.Feedback,
			GradedAt: x.GradedAt, GradedByName: x.GradedByName}
	}
	return out, nil
}

// Roster lists the section's students with their work.
func (s *Service) Roster(ctx context.Context, p *auth.Principal, id uuid.UUID) ([]RosterEntry, error) {
	var out []RosterEntry
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, _, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		out, err = s.roster(ctx, q, r)
		return err
	})
	return out, err
}

// Review records work handed in on paper (receive), grades it (grade; recording it first if needed) or hands it
// back for another try (return, with feedback).
func (s *Service) Review(ctx context.Context, p *auth.Principal, id, studentID uuid.UUID, in reviewRequest, m audit.Meta) (RosterEntry, error) {
	var out RosterEntry
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, edit, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if !edit {
			return errNotYours
		}
		if r.Status != StatusPublished {
			return errNotPublic
		}
		sub, err := q.LnSubmission(ctx, sqlc.LnSubmissionParams{TenantID: p.TenantID, HomeworkID: id, StudentID: studentID})
		has := err == nil
		if err != nil && !database.IsNoRows(err) {
			return err
		}
		if !has {
			in, err := q.LnInSection(ctx, sqlc.LnInSectionParams{TenantID: p.TenantID, StudentID: studentID, SectionID: &r.SectionID})
			if err != nil {
				return err
			}
			if !in {
				return errStudent
			}
		}
		feedback := trimPtr(in.Feedback)
		receive := func() error {
			now := s.clock.Now()
			status, late := submissionState(r.DueAt, now)
			return q.LnSaveSubmission(ctx, sqlc.LnSaveSubmissionParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
				HomeworkID: id, StudentID: studentID, Status: status, SubmittedAt: now, SubmittedBy: &p.UserID,
				Attachments: []uuid.UUID{}, Late: late})
		}
		var before any
		if has {
			before = map[string]any{"status": sub.Status, "marks": sub.Marks, "feedback": sub.Feedback}
		}
		switch in.Action {
		case "receive":
			if has {
				return errSubmitted
			}
			err = receive()
		case "grade":
			if err := checkMarks(in.Marks, r.MaxMarks); err != nil {
				return err
			}
			if !has {
				if err := receive(); err != nil {
					return err
				}
			}
			var marks *int16
			if in.Marks != nil {
				v := int16(*in.Marks) //nolint:gosec // checked against max_marks ≤ 1000
				marks = &v
			}
			err = q.LnReview(ctx, sqlc.LnReviewParams{TenantID: p.TenantID, HomeworkID: id, StudentID: studentID,
				Status: SubGraded, Marks: marks, Feedback: feedback, GradedBy: &p.UserID})
		case "return":
			if !has {
				return errNoWork
			}
			if feedback == nil {
				return fieldErr("feedback", "required", "Say what needs to change.")
			}
			err = q.LnReview(ctx, sqlc.LnReviewParams{TenantID: p.TenantID, HomeworkID: id, StudentID: studentID,
				Status: SubReturned, Feedback: feedback, GradedBy: &p.UserID})
		}
		if err != nil {
			return err
		}
		entries, err := s.roster(ctx, q, r)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.StudentID == studentID {
				out = e
			}
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "learning.submission." + in.Action,
			EntityType: "homework_submission", EntityID: &id, BranchID: &r.BranchID, Before: before,
			After: map[string]any{"student_id": studentID, "status": out.Status, "marks": out.Marks, "feedback": out.Feedback}}, m)
	})
	return out, err
}

// File signs a download of a handout or of work handed in for homework the caller can see.
func (s *Service) File(ctx context.Context, p *auth.Principal, id, fileID uuid.UUID) (Link, error) {
	owner := ""
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, _, err := s.load(ctx, q, p, id)
		if err != nil {
			return err
		}
		if slices.Contains(r.Attachments, fileID) {
			owner = ownerHomework
			return nil
		}
		rows, err := q.LnRoster(ctx, sqlc.LnRosterParams{TenantID: p.TenantID, SectionID: &r.SectionID, HomeworkID: id})
		for _, x := range rows {
			if slices.Contains(x.Attachments, fileID) {
				owner = ownerSubmission
			}
		}
		return err
	})
	if err != nil {
		return Link{}, err
	}
	if owner == "" {
		return Link{}, errFile
	}
	return s.files.Link(ctx, p.TenantID, fileID, owner)
}

// ── Families (guardian portal) ──

// Children lists the caller's children (as an active portal guardian) with their current section.
func (s *Service) Children(ctx context.Context, p *auth.Principal) ([]Child, error) {
	out := []Child{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.LnMyChildren(ctx, sqlc.LnMyChildrenParams{TenantID: p.TenantID, UserID: &p.UserID})
		for _, r := range rows {
			out = append(out, Child(r))
		}
		return err
	})
	return out, err
}

func (s *Service) child(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) (sqlc.LnMyChildrenRow, error) {
	rows, err := q.LnMyChildren(ctx, sqlc.LnMyChildrenParams{TenantID: p.TenantID, UserID: &p.UserID})
	if err != nil {
		return sqlc.LnMyChildrenRow{}, err
	}
	for _, r := range rows {
		if r.StudentID == studentID {
			return r, nil
		}
	}
	return sqlc.LnMyChildrenRow{}, errStudent
}

// MyList is the published homework of a child's current section, latest due first.
func (s *Service) MyList(ctx context.Context, p *auth.Principal, studentID uuid.UUID, page httpx.PageParams) ([]MyHomeworkSummary, httpx.ListMeta, error) {
	out := []MyHomeworkSummary{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		c, err := s.child(ctx, q, p, studentID)
		if err != nil || c.SectionID == nil {
			return err
		}
		arg := sqlc.LnMyHomeworkParams{TenantID: p.TenantID, StudentID: studentID, SectionID: *c.SectionID,
			Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
		if page.Cursor != nil {
			arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.LnMyHomework(ctx, arg)
		now := s.clock.Now()
		for _, r := range rows {
			out = append(out, MyHomeworkSummary{ID: r.ID, SubjectID: r.SubjectID, SubjectName: r.SubjectName, Title: r.Title,
				AssignedOn: Date{r.AssignedOn.Time}, DueAt: r.DueAt, MaxMarks: r.MaxMarks, AllowLate: r.AllowLate,
				AttachmentCount: r.AttachmentCount, Status: rosterStatus(r.SubmissionStatus, r.DueAt, now),
				SubmittedAt: r.SubmittedAt, Marks: r.Marks})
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

// myHomework loads published homework of the child's section, or homework the child already handed work in for.
func (s *Service) myHomework(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id, studentID uuid.UUID) (sqlc.LnHomeworkRow, *sqlc.HomeworkSubmission, error) {
	c, err := s.child(ctx, q, p, studentID)
	if err != nil {
		return sqlc.LnHomeworkRow{}, nil, err
	}
	r, err := q.LnHomework(ctx, sqlc.LnHomeworkParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && r.Status != StatusPublished {
		return r, nil, errHomework
	}
	if err != nil {
		return r, nil, err
	}
	sub, err := q.LnSubmission(ctx, sqlc.LnSubmissionParams{TenantID: p.TenantID, HomeworkID: id, StudentID: studentID})
	switch {
	case database.IsNoRows(err):
		if c.SectionID == nil || *c.SectionID != r.SectionID {
			return r, nil, errHomework
		}
		return r, nil, nil
	case err != nil:
		return r, nil, err
	}
	return r, &sub, nil
}

func (s *Service) myView(ctx context.Context, q *sqlc.Queries, r sqlc.LnHomeworkRow, sub *sqlc.HomeworkSubmission, studentID uuid.UUID) (MyHomework, error) {
	ids := slices.Clone(r.Attachments)
	if sub != nil {
		ids = append(ids, sub.Attachments...)
	}
	files, err := attachments(ctx, q, r.TenantID, ids)
	if err != nil {
		return MyHomework{}, err
	}
	now := s.clock.Now()
	out := MyHomework{ID: r.ID, SubjectName: r.SubjectName, SectionName: r.SectionName, ClassName: r.ClassName, Title: r.Title,
		Description: r.Description, AssignedOn: Date{r.AssignedOn.Time}, DueAt: r.DueAt, MaxMarks: r.MaxMarks,
		AllowLate: r.AllowLate, Attachments: pick(files, r.Attachments),
		Submission: RosterEntry{StudentID: studentID, Status: rosterStatus(nil, r.DueAt, now), Attachments: []Attachment{}}}
	var st *string
	if sub != nil {
		st = &sub.Status
		out.Submission = RosterEntry{StudentID: studentID, Status: sub.Status, SubmittedAt: &sub.SubmittedAt, Late: sub.Late,
			Content: sub.Content, Attachments: pick(files, sub.Attachments), Marks: sub.Marks, Feedback: sub.Feedback,
			GradedAt: sub.GradedAt}
	}
	out.CanSubmit = canSubmit(st, r.DueAt, r.AllowLate, now) == nil
	return out, nil
}

// MyGet is one homework with the child's submission.
func (s *Service) MyGet(ctx context.Context, p *auth.Principal, id, studentID uuid.UUID) (MyHomework, error) {
	var out MyHomework
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, sub, err := s.myHomework(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		out, err = s.myView(ctx, q, r, sub, studentID)
		return err
	})
	return out, err
}

func (s *Service) openFor(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id, studentID uuid.UUID) (sqlc.LnHomeworkRow, *sqlc.HomeworkSubmission, error) {
	r, sub, err := s.myHomework(ctx, q, p, id, studentID)
	if err != nil {
		return r, sub, err
	}
	var st *string
	if sub != nil {
		st = &sub.Status
	}
	return r, sub, canSubmit(st, r.DueAt, r.AllowLate, s.clock.Now())
}

// MyUpload starts the upload of a file to hand in.
func (s *Service) MyUpload(ctx context.Context, p *auth.Principal, id uuid.UUID, in uploadRequest, m audit.Meta) (Upload, error) {
	studentID := uuid.MustParse(in.StudentID)
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		_, _, err := s.openFor(ctx, q, p, id, studentID)
		return err
	})
	if err != nil {
		return Upload{}, err
	}
	return s.files.UploadFor(ctx, p.TenantID, p.UserID, ownerSubmission, in.FileName, in.Mime, in.SizeBytes, m)
}

// MySubmit hands in (or replaces) a child's work: text, files or both. Replacing clears an earlier return.
func (s *Service) MySubmit(ctx context.Context, p *auth.Principal, id uuid.UUID, in submitRequest, m audit.Meta) (MyHomework, error) {
	studentID := uuid.MustParse(in.StudentID)
	ids, err := parseIDs("attachments", in.Attachments)
	if err != nil {
		return MyHomework{}, err
	}
	content := trimPtr(in.Content)
	if content == nil && len(ids) == 0 {
		return MyHomework{}, fieldErr("content", "required", "Write an answer or attach a file.")
	}
	var out MyHomework
	err = s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		r, sub, err := s.openFor(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		var existing []uuid.UUID
		if sub != nil {
			existing = sub.Attachments
		}
		if err := s.completeFiles(ctx, tx, p, ids, existing, ownerSubmission); err != nil {
			return err
		}
		now := s.clock.Now()
		status, late := submissionState(r.DueAt, now)
		if err := q.LnSaveSubmission(ctx, sqlc.LnSaveSubmissionParams{ID: uuid.Must(uuid.NewV7()), TenantID: p.TenantID,
			HomeworkID: id, StudentID: studentID, Status: status, SubmittedAt: now, SubmittedBy: &p.UserID,
			Content: content, Attachments: ids, Late: late}); err != nil {
			return err
		}
		saved, err := q.LnSubmission(ctx, sqlc.LnSubmissionParams{TenantID: p.TenantID, HomeworkID: id, StudentID: studentID})
		if err != nil {
			return err
		}
		if out, err = s.myView(ctx, q, r, &saved, studentID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{TenantID: p.TenantID, ActorID: &p.UserID, Action: "learning.submission.submit",
			EntityType: "homework_submission", EntityID: &saved.ID, BranchID: &r.BranchID,
			After: map[string]any{"homework_id": id, "student_id": studentID, "status": status, "files": len(ids),
				"chars": len([]rune(strings.TrimSpace(derefStr(content))))}}, m)
	})
	return out, err
}

// MyFile signs a download of a handout or of the child's own work.
func (s *Service) MyFile(ctx context.Context, p *auth.Principal, id, studentID, fileID uuid.UUID) (Link, error) {
	owner := ""
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		r, sub, err := s.myHomework(ctx, q, p, id, studentID)
		if err != nil {
			return err
		}
		switch {
		case slices.Contains(r.Attachments, fileID):
			owner = ownerHomework
		case sub != nil && slices.Contains(sub.Attachments, fileID):
			owner = ownerSubmission
		}
		return nil
	})
	if err != nil {
		return Link{}, err
	}
	if owner == "" {
		return Link{}, errFile
	}
	return s.files.Link(ctx, p.TenantID, fileID, owner)
}

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
