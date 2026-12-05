package comms

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Messaging (D042): a thread is a conversation about one student between staff and the student's guardians.
// Staff holding comms.message.send start threads with the student's portal guardians; a guardian starts one
// with the student's class teacher. Only participants can read or reply.

const permMessage = "comms.message.send"

var (
	errThread         = apperr.NotFound("Conversation")
	errStudent        = apperr.NotFound("Student")
	errNoGuardians    = apperr.Rule("no_portal_guardians", "None of this student's guardians has a portal account yet.")
	errNoClassTeacher = apperr.Rule("no_class_teacher", "This student's section has no class teacher with an account yet.")
)

// Participant is someone in a thread.
type Participant struct {
	UserID   uuid.UUID `json:"user_id"`
	FullName string    `json:"full_name"`
	Role     string    `json:"role"` // staff | guardian
}

// ThreadSummary is a row in the caller's conversation list.
type ThreadSummary struct {
	ID            uuid.UUID  `json:"id"`
	StudentID     *uuid.UUID `json:"student_id"`
	StudentName   string     `json:"student_name"`
	Subject       string     `json:"subject"`
	With          string     `json:"with"` // the other participants' names
	LastMessage   string     `json:"last_message"`
	LastSender    string     `json:"last_sender"`
	LastMessageAt time.Time  `json:"last_message_at"`
	Unread        int        `json:"unread"`
}

// Message is one message in a thread.
type Message struct {
	ID         uuid.UUID `json:"id"`
	SenderID   uuid.UUID `json:"sender_id"`
	SenderName string    `json:"sender_name"`
	Body       string    `json:"body"`
	Mine       bool      `json:"mine"`
	CreatedAt  time.Time `json:"created_at"`
}

// Thread is a conversation with its participants and newest messages (oldest first, for display).
type Thread struct {
	ID           uuid.UUID     `json:"id"`
	StudentID    *uuid.UUID    `json:"student_id"`
	StudentName  string        `json:"student_name"`
	Subject      string        `json:"subject"`
	MyRole       string        `json:"my_role"`
	Participants []Participant `json:"participants"`
	Messages     []Message     `json:"messages"`
	// OlderCursor pages back through earlier messages (GET /my/threads/{id}/messages?cursor=…); "" when none.
	OlderCursor string    `json:"older_cursor"`
	CreatedAt   time.Time `json:"created_at"`
}

// Recipients is who a new conversation about a student would reach.
type Recipients struct {
	StudentName string        `json:"student_name"`
	As          string        `json:"as"` // staff (to guardians) | guardian (to class teachers)
	To          []Participant `json:"to"`
}

type startThreadRequest struct {
	StudentID string `json:"student_id" validate:"required,uuid"`
	Subject   string `json:"subject" validate:"max=200"`
	Body      string `json:"body" validate:"required,max=4000"`
}

type messageRequest struct {
	Body string `json:"body" validate:"required,max=4000"`
}

const threadPage = 50

// recipients works out the caller's side and the other side for a conversation about studentID.
func (s *Service) recipients(ctx context.Context, q *sqlc.Queries, p *auth.Principal, studentID uuid.UUID) (sqlc.MsgStudentRow, string, []Participant, error) {
	st, err := q.MsgStudent(ctx, sqlc.MsgStudentParams{TenantID: p.TenantID, ID: studentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return st, "", nil, errStudent
	}
	if err != nil {
		return st, "", nil, err
	}
	if p.Can(permMessage) && p.CanAccessBranch(st.BranchID) {
		rows, err := q.MsgGuardianUsers(ctx, sqlc.MsgGuardianUsersParams{TenantID: p.TenantID, StudentID: studentID})
		if err != nil {
			return st, "", nil, err
		}
		to := make([]Participant, 0, len(rows))
		for _, r := range rows {
			if r.UserID != p.UserID {
				to = append(to, Participant{UserID: r.UserID, FullName: r.FullName, Role: "guardian"})
			}
		}
		if len(to) == 0 {
			return st, "", nil, errNoGuardians
		}
		return st, "staff", to, nil
	}
	uid := p.UserID
	ok, err := q.MsgIsGuardianOf(ctx, sqlc.MsgIsGuardianOfParams{TenantID: p.TenantID, StudentID: studentID, UserID: &uid})
	if err != nil {
		return st, "", nil, err
	}
	if !ok {
		return st, "", nil, errStudent
	}
	rows, err := q.MsgClassTeacherUsers(ctx, sqlc.MsgClassTeacherUsersParams{TenantID: p.TenantID, StudentID: studentID})
	if err != nil {
		return st, "", nil, err
	}
	to := make([]Participant, 0, len(rows))
	for _, r := range rows {
		if r.UserID != p.UserID {
			to = append(to, Participant{UserID: r.UserID, FullName: r.FullName, Role: "staff"})
		}
	}
	if len(to) == 0 {
		return st, "", nil, errNoClassTeacher
	}
	return st, "guardian", to, nil
}

// ThreadRecipients previews who a new conversation about a student reaches.
func (s *Service) ThreadRecipients(ctx context.Context, p *auth.Principal, studentID uuid.UUID) (Recipients, error) {
	var out Recipients
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		st, as, to, err := s.recipients(ctx, q, p, studentID)
		out = Recipients{StudentName: st.FullName, As: as, To: to}
		return err
	})
	return out, err
}

// StartThread opens a conversation about a student with its first message.
func (s *Service) StartThread(ctx context.Context, p *auth.Principal, in startThreadRequest) (Thread, error) {
	body, subject := strings.TrimSpace(in.Body), strings.TrimSpace(in.Subject)
	if body == "" {
		return Thread{}, validation([]fieldError{{"body", "required", "Write a message."}})
	}
	studentID := uuid.MustParse(in.StudentID)
	var out Thread
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		st, as, to, err := s.recipients(ctx, q, p, studentID)
		if err != nil {
			return err
		}
		now := s.clock.Now()
		id := newID()
		if err := q.MsgInsertThread(ctx, sqlc.MsgInsertThreadParams{ID: id, TenantID: p.TenantID, BranchID: st.BranchID,
			StudentID: &studentID, Subject: subject, CreatedBy: p.UserID, LastMessageAt: now}); err != nil {
			return err
		}
		arg := sqlc.MsgInsertParticipantsParams{TenantID: p.TenantID, ThreadID: id,
			Ids: []uuid.UUID{newID()}, UserIds: []uuid.UUID{p.UserID}, Roles: []string{as}}
		for _, r := range to {
			arg.Ids, arg.UserIds, arg.Roles = append(arg.Ids, newID()), append(arg.UserIds, r.UserID), append(arg.Roles, r.Role)
		}
		if err := q.MsgInsertParticipants(ctx, arg); err != nil {
			return err
		}
		if err := s.post(ctx, tx, q, p, id, st.FullName, body, now); err != nil {
			return err
		}
		out, err = s.thread(ctx, q, p, id)
		return err
	})
	return out, err
}

// Reply adds a message to a thread the caller takes part in.
func (s *Service) Reply(ctx context.Context, p *auth.Principal, threadID uuid.UUID, in messageRequest) (Message, error) {
	body := strings.TrimSpace(in.Body)
	if body == "" {
		return Message{}, validation([]fieldError{{"body", "required", "Write a message."}})
	}
	var out Message
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		t, err := q.MsgThreadForUser(ctx, sqlc.MsgThreadForUserParams{UserID: p.UserID, TenantID: p.TenantID, ID: threadID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errThread
		}
		if err != nil {
			return err
		}
		now := s.clock.Now()
		if err := s.post(ctx, tx, q, p, threadID, t.StudentName, body, now); err != nil {
			return err
		}
		rows, err := q.MsgMessages(ctx, sqlc.MsgMessagesParams{TenantID: p.TenantID, ThreadID: threadID, Lim: 1})
		if err != nil || len(rows) == 0 {
			return err
		}
		out = toMessage(rows[0], p.UserID)
		return nil
	})
	return out, err
}

// post stores a message, marks the thread read for the sender and notifies the other participants in-app.
func (s *Service) post(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, threadID uuid.UUID, studentName, body string, now time.Time) error {
	msgID := newID()
	if err := q.MsgInsertMessage(ctx, sqlc.MsgInsertMessageParams{ID: msgID, TenantID: p.TenantID, ThreadID: threadID,
		SenderUserID: p.UserID, Body: body, CreatedAt: now}); err != nil {
		return err
	}
	if err := q.MsgTouchThread(ctx, sqlc.MsgTouchThreadParams{At: now, TenantID: p.TenantID, ID: threadID}); err != nil {
		return err
	}
	if err := q.MsgMarkRead(ctx, sqlc.MsgMarkReadParams{At: &now, TenantID: p.TenantID, ThreadID: threadID, UserID: p.UserID}); err != nil {
		return err
	}
	people, err := q.MsgParticipants(ctx, sqlc.MsgParticipantsParams{TenantID: p.TenantID, ThreadID: threadID})
	if err != nil {
		return err
	}
	m := message{Event: EventMessage, Ref: msgID.String(), Link: "/messages/" + threadID.String(),
		Data: map[string]any{"thread_id": threadID}, Vars: map[string]string{"student.name": studentName,
			"message.excerpt": excerpt(body, 140)}}
	for _, r := range people {
		if r.UserID == p.UserID {
			m.Vars["sender.name"] = r.FullName
			continue
		}
		m.Contacts = append(m.Contacts, contact{UserID: r.UserID, Name: r.FullName, NameVar: "recipient.name"})
	}
	tpls, err := s.templates(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	_, err = s.send(ctx, tx, q, p.TenantID, tpls, []message{m})
	return err
}

// GetThread returns a thread with its latest messages and marks it read for the caller.
func (s *Service) GetThread(ctx context.Context, p *auth.Principal, id uuid.UUID) (Thread, error) {
	var out Thread
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		if out, err = s.thread(ctx, q, p, id); err != nil {
			return err
		}
		now := s.clock.Now()
		return q.MsgMarkRead(ctx, sqlc.MsgMarkReadParams{At: &now, TenantID: p.TenantID, ThreadID: id, UserID: p.UserID})
	})
	return out, err
}

func (s *Service) thread(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Thread, error) {
	t, err := q.MsgThreadForUser(ctx, sqlc.MsgThreadForUserParams{UserID: p.UserID, TenantID: p.TenantID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return Thread{}, errThread
	}
	if err != nil {
		return Thread{}, err
	}
	out := Thread{ID: t.ID, StudentID: t.StudentID, StudentName: t.StudentName, Subject: t.Subject, MyRole: t.MyRole,
		CreatedAt: t.CreatedAt, Participants: []Participant{}}
	people, err := q.MsgParticipants(ctx, sqlc.MsgParticipantsParams{TenantID: p.TenantID, ThreadID: id})
	if err != nil {
		return Thread{}, err
	}
	for _, r := range people {
		out.Participants = append(out.Participants, Participant{UserID: r.UserID, FullName: r.FullName, Role: r.Role})
	}
	out.Messages, out.OlderCursor, err = s.messages(ctx, q, p, id, nil, threadPage)
	return out, err
}

// messages returns up to limit messages before cursor, oldest first, and the cursor for the ones before them.
func (s *Service) messages(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID, cursor *httpx.Cursor, limit int) ([]Message, string, error) {
	arg := sqlc.MsgMessagesParams{TenantID: p.TenantID, ThreadID: id, Lim: int32(limit + 1)} //nolint:gosec // ≤ 101
	if cursor != nil {
		arg.CursorAt, arg.CursorID = &cursor.T, &cursor.ID
	}
	rows, err := q.MsgMessages(ctx, arg)
	if err != nil {
		return nil, "", err
	}
	older := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		older = httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
	}
	out := make([]Message, len(rows))
	for i, r := range rows {
		out[len(rows)-1-i] = toMessage(r, p.UserID)
	}
	return out, older, nil
}

// OlderMessages pages back through a thread (oldest first within the page).
func (s *Service) OlderMessages(ctx context.Context, p *auth.Principal, id uuid.UUID, page httpx.PageParams) ([]Message, httpx.ListMeta, error) {
	var out []Message
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		if _, err := q.MsgThreadForUser(ctx, sqlc.MsgThreadForUserParams{UserID: p.UserID, TenantID: p.TenantID, ID: id}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errThread
			}
			return err
		}
		var err error
		out, meta.NextCursor, err = s.messages(ctx, q, p, id, page.Cursor, page.Limit)
		meta.HasMore = meta.NextCursor != ""
		return err
	})
	return out, meta, err
}

// MyThreads lists the caller's conversations, latest activity first.
func (s *Service) MyThreads(ctx context.Context, p *auth.Principal, studentID *uuid.UUID, page httpx.PageParams) ([]ThreadSummary, httpx.ListMeta, error) {
	out := []ThreadSummary{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.MsgMyThreadsParams{UserID: p.UserID, TenantID: p.TenantID, StudentID: studentID, Lim: int32(page.Limit + 1)} //nolint:gosec // ≤ 101
		if page.Cursor != nil {
			arg.CursorAt, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.MsgMyThreads(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.LastMessageAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			out = append(out, ThreadSummary{ID: r.ID, StudentID: r.StudentID, StudentName: r.StudentName, Subject: r.Subject,
				With: r.Others, LastMessage: excerpt(r.LastBody, 140), LastSender: r.LastSender,
				LastMessageAt: r.LastMessageAt, Unread: int(r.Unread)})
		}
		return nil
	})
	return out, meta, err
}

func toMessage(r sqlc.MsgMessagesRow, me uuid.UUID) Message {
	return Message{ID: r.ID, SenderID: r.SenderUserID, SenderName: r.SenderName, Body: r.Body, Mine: r.SenderUserID == me,
		CreatedAt: r.CreatedAt}
}
