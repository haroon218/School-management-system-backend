package platform

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Ticket statuses (5.11, D087). open = waiting on Campus OS, answered = waiting on the school.
const (
	TicketOpen     = "open"
	TicketAnswered = "answered"
	TicketResolved = "resolved"
)

// TicketSchool names the school behind a ticket (console only).
type TicketSchool struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Slug string    `json:"slug"`
}

// TicketAssignee is the Campus OS agent handling a ticket.
type TicketAssignee struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Ticket is one support ticket in a list. Unread is from the reader's side.
type Ticket struct {
	ID            uuid.UUID       `json:"id"`
	Number        int64           `json:"number"`
	Subject       string          `json:"subject"`
	Category      string          `json:"category"`
	Priority      string          `json:"priority"`
	Status        string          `json:"status"`
	Unread        bool            `json:"unread"`
	OpenedBy      string          `json:"opened_by"`
	Messages      int64           `json:"messages"`
	LastMessageAt time.Time       `json:"last_message_at"`
	CreatedAt     time.Time       `json:"created_at"`
	ResolvedAt    *time.Time      `json:"resolved_at"`
	School        *TicketSchool   `json:"school,omitempty"`
	Assignee      *TicketAssignee `json:"assignee"`
}

// TicketMessage is one message in a ticket's thread.
type TicketMessage struct {
	ID           uuid.UUID `json:"id"`
	FromPlatform bool      `json:"from_platform"`
	Author       string    `json:"author"`
	Body         string    `json:"body"`
	CreatedAt    time.Time `json:"created_at"`
}

// TicketThread is a ticket with its messages, oldest first.
type TicketThread struct {
	Ticket
	Thread []TicketMessage `json:"thread"`
}

// SupportAgent is someone in the console a ticket can be assigned to.
type SupportAgent struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

// SupportInbox is GET /platform/support/tickets.
type SupportInbox struct {
	Items  []Ticket         `json:"items"`
	Counts map[string]int64 `json:"counts"` // open, answered, resolved, unread, urgent
	Agents []SupportAgent   `json:"agents"`
}

// NewTicketRequest is POST /support/tickets.
type NewTicketRequest struct {
	Subject  string `json:"subject" validate:"required,max=150"`
	Category string `json:"category" validate:"required,oneof=question problem billing data idea"`
	Priority string `json:"priority" validate:"omitempty,oneof=normal urgent"`
	Body     string `json:"body" validate:"required,max=5000"`
}

// TicketReplyRequest is POST …/tickets/{id}/messages.
type TicketReplyRequest struct {
	Body string `json:"body" validate:"required,max=5000"`
}

// TriageRequest is PUT /platform/support/tickets/{id}. Omitted fields keep their value.
type TriageRequest struct {
	Status     *string    `json:"status" validate:"omitempty,oneof=open answered resolved"`
	Priority   *string    `json:"priority" validate:"omitempty,oneof=normal urgent"`
	AssignedTo *uuid.UUID `json:"assigned_to"`
	Unassign   bool       `json:"unassign"`
}

func blank(field, msg string) error {
	return apperr.Validation([]apperr.FieldError{{Field: field, Code: "required", Message: msg}})
}

func assignee(id *uuid.UUID, name *string) *TicketAssignee {
	if id == nil || name == nil {
		return nil
	}
	return &TicketAssignee{ID: *id, Name: *name}
}

func resolvedAt(status string, now time.Time) *time.Time {
	if status == TicketResolved {
		return &now
	}
	return nil
}

// ── School side ─────────────────────────────────────────────────────────────────────────────

// SchoolTickets lists the school's tickets: unresolved first, latest activity first.
func (s *Service) SchoolTickets(ctx context.Context, p *auth.Principal) ([]Ticket, error) {
	out := []Ticket{}
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := sqlc.New(tx).SchoolSupportTickets(ctx, p.TenantID)
		for _, r := range rows {
			out = append(out, Ticket{ID: r.ID, Number: r.Number, Subject: r.Subject, Category: r.Category,
				Priority: r.Priority, Status: r.Status, Unread: r.SchoolUnread, OpenedBy: r.OpenedByName,
				Messages: r.Messages, LastMessageAt: r.LastMessageAt, CreatedAt: r.CreatedAt, ResolvedAt: r.ResolvedAt})
		}
		return err
	})
	return out, err
}

// OpenTicket raises a ticket with its first message.
func (s *Service) OpenTicket(ctx context.Context, p *auth.Principal, req NewTicketRequest) (TicketThread, error) {
	req.Subject, req.Body = strings.TrimSpace(req.Subject), strings.TrimSpace(req.Body)
	if req.Subject == "" {
		return TicketThread{}, blank("subject", "Say what the ticket is about.")
	}
	if req.Body == "" {
		return TicketThread{}, blank("body", "Describe what you need help with.")
	}
	if req.Priority == "" {
		req.Priority = "normal"
	}
	id := uuid.Must(uuid.NewV7())
	now := s.clock.Now()
	var t TicketThread
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		if _, err := q.InsertSupportTicket(ctx, sqlc.InsertSupportTicketParams{ID: id, TenantID: p.TenantID,
			Subject: req.Subject, Category: req.Category, Priority: req.Priority, OpenedBy: p.UserID, LastMessageAt: now}); err != nil {
			return err
		}
		if err := q.InsertSupportMessage(ctx, sqlc.InsertSupportMessageParams{ID: uuid.Must(uuid.NewV7()),
			TenantID: p.TenantID, TicketID: id, AuthorID: p.UserID, Body: req.Body}); err != nil {
			return err
		}
		var err error
		t, err = thread(ctx, q, p.TenantID, id, false)
		return err
	})
	return t, err
}

// SchoolTicket is one of the school's tickets with its thread; reading it clears the school's unread flag.
func (s *Service) SchoolTicket(ctx context.Context, p *auth.Principal, id uuid.UUID) (TicketThread, error) {
	var t TicketThread
	err := database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if t, err = thread(ctx, q, p.TenantID, id, false); err != nil {
			return err
		}
		if t.Unread && !p.ReadOnly {
			t.Unread = false
			return q.MarkSupportTicketReadBySchool(ctx, sqlc.MarkSupportTicketReadBySchoolParams{ID: id, TenantID: p.TenantID})
		}
		return nil
	})
	return t, err
}

// SchoolReply adds the school's message. It puts the ticket back with Campus OS (open), reopening a resolved one.
func (s *Service) SchoolReply(ctx context.Context, p *auth.Principal, id uuid.UUID, req TicketReplyRequest) (TicketThread, error) {
	return s.reply(ctx, p.TenantID, p.UserID, id, req, false)
}

// ResolveTicket closes the school's ticket. A later reply reopens it.
func (s *Service) ResolveTicket(ctx context.Context, p *auth.Principal, id uuid.UUID) (TicketThread, error) {
	return s.setStatus(ctx, p.TenantID, id, TicketResolved, false)
}

// ── Console side ────────────────────────────────────────────────────────────────────────────

// SupportInbox lists every school's tickets. status = open|answered|resolved|unread|all (default: open + answered);
// q matches the subject, school or ticket number.
func (s *Service) SupportInbox(ctx context.Context, status, query string) (SupportInbox, error) {
	q := sqlc.New(s.db)
	rows, err := q.PlatformSupportTickets(ctx)
	if err != nil {
		return SupportInbox{}, err
	}
	agents, err := q.SupportAgents(ctx)
	if err != nil {
		return SupportInbox{}, err
	}
	in := SupportInbox{Items: []Ticket{}, Counts: map[string]int64{"open": 0, "answered": 0, "resolved": 0, "unread": 0, "urgent": 0},
		Agents: make([]SupportAgent, len(agents))}
	for i, a := range agents {
		in.Agents[i] = SupportAgent{ID: a.ID, Name: a.FullName, Role: a.Role}
	}
	query = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(query), "#")))
	for _, r := range rows {
		in.Counts[r.Status]++
		if r.PlatformUnread {
			in.Counts["unread"]++
		}
		if r.Priority == "urgent" && r.Status != TicketResolved {
			in.Counts["urgent"]++
		}
		switch status {
		case "all":
		case "", "active":
			if r.Status == TicketResolved {
				continue
			}
		case "unread":
			if !r.PlatformUnread {
				continue
			}
		default:
			if r.Status != status {
				continue
			}
		}
		if query != "" && !strings.Contains(strings.ToLower(r.Subject), query) &&
			!strings.Contains(strings.ToLower(r.SchoolName), query) && strconv.FormatInt(r.Number, 10) != query {
			continue
		}
		in.Items = append(in.Items, Ticket{ID: r.ID, Number: r.Number, Subject: r.Subject, Category: r.Category,
			Priority: r.Priority, Status: r.Status, Unread: r.PlatformUnread, OpenedBy: r.OpenedByName,
			Messages: r.Messages, LastMessageAt: r.LastMessageAt, CreatedAt: r.CreatedAt, ResolvedAt: r.ResolvedAt,
			School: &TicketSchool{ID: r.TenantID, Name: r.SchoolName, Slug: r.SchoolSlug}, Assignee: assignee(r.AssignedTo, r.AssigneeName)})
	}
	return in, nil
}

// ticketSchool finds which school a ticket belongs to.
func (s *Service) ticketSchool(ctx context.Context, id uuid.UUID) (TicketSchool, error) {
	r, err := sqlc.New(s.db).PlatformSupportTicketSchool(ctx, id)
	if err != nil {
		if database.IsNoRows(err) {
			return TicketSchool{}, apperr.NotFound("ticket")
		}
		return TicketSchool{}, err
	}
	return TicketSchool{ID: r.TenantID, Name: r.SchoolName, Slug: r.SchoolSlug}, nil
}

// SupportTicket is a ticket with its thread for the console; reading it clears the console's unread flag.
func (s *Service) SupportTicket(ctx context.Context, id uuid.UUID) (TicketThread, error) {
	sc, err := s.ticketSchool(ctx, id)
	if err != nil {
		return TicketThread{}, err
	}
	var t TicketThread
	err = database.WithTenantTx(ctx, s.db, sc.ID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		var err error
		if t, err = thread(ctx, q, sc.ID, id, true); err != nil {
			return err
		}
		if t.Unread {
			t.Unread = false
			return q.MarkSupportTicketReadByPlatform(ctx, sqlc.MarkSupportTicketReadByPlatformParams{ID: id, TenantID: sc.ID})
		}
		return nil
	})
	if err == nil {
		t.School = &sc
	}
	return t, err
}

// SupportReply answers a ticket: it goes back to the school (answered) and is assigned to the agent if nobody has it.
func (s *Service) SupportReply(ctx context.Context, p *auth.Principal, id uuid.UUID, req TicketReplyRequest) (TicketThread, error) {
	sc, err := s.ticketSchool(ctx, id)
	if err != nil {
		return TicketThread{}, err
	}
	t, err := s.reply(ctx, sc.ID, p.UserID, id, req, true)
	if err == nil {
		t.School = &sc
	}
	return t, err
}

// TriageTicket changes a ticket's status, priority or assignee from the console.
func (s *Service) TriageTicket(ctx context.Context, id uuid.UUID, req TriageRequest) (TicketThread, error) {
	sc, err := s.ticketSchool(ctx, id)
	if err != nil {
		return TicketThread{}, err
	}
	if req.AssignedTo != nil {
		ok, err := sqlc.New(s.db).IsSupportAgent(ctx, *req.AssignedTo)
		if err != nil {
			return TicketThread{}, err
		}
		if !ok {
			return TicketThread{}, apperr.Validation([]apperr.FieldError{{Field: "assigned_to", Code: "not_agent", Message: "Tickets can only go to Campus OS staff."}})
		}
	}
	var t TicketThread
	err = database.WithTenantTx(ctx, s.db, sc.ID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.SupportTicket(ctx, sqlc.SupportTicketParams{ID: id, TenantID: sc.ID})
		if err != nil {
			return err
		}
		priority, to := cur.Priority, cur.AssignedTo
		if req.Priority != nil {
			priority = *req.Priority
		}
		if req.Unassign {
			to = nil
		} else if req.AssignedTo != nil {
			to = req.AssignedTo
		}
		if err := q.TriageSupportTicket(ctx, sqlc.TriageSupportTicketParams{Priority: priority, AssignedTo: to, ID: id, TenantID: sc.ID}); err != nil {
			return err
		}
		if req.Status != nil && *req.Status != cur.Status {
			if err := q.SetSupportTicketStatus(ctx, sqlc.SetSupportTicketStatusParams{Status: *req.Status,
				ResolvedAt: resolvedAt(*req.Status, s.clock.Now()), ID: id, TenantID: sc.ID}); err != nil {
				return err
			}
		}
		t, err = thread(ctx, q, sc.ID, id, true)
		return err
	})
	if err == nil {
		t.School = &sc
	}
	return t, err
}

// ── Shared ──────────────────────────────────────────────────────────────────────────────────

func (s *Service) reply(ctx context.Context, tenantID, author, id uuid.UUID, req TicketReplyRequest, platform bool) (TicketThread, error) {
	req.Body = strings.TrimSpace(req.Body)
	if req.Body == "" {
		return TicketThread{}, blank("body", "Write a message.")
	}
	now := s.clock.Now()
	var t TicketThread
	err := database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := q.SupportTicketStatusForUpdate(ctx, sqlc.SupportTicketStatusForUpdateParams{ID: id, TenantID: tenantID})
		if err != nil {
			if database.IsNoRows(err) {
				return apperr.NotFound("ticket")
			}
			return err
		}
		if err := q.InsertSupportMessage(ctx, sqlc.InsertSupportMessageParams{ID: uuid.Must(uuid.NewV7()),
			TenantID: tenantID, TicketID: id, AuthorID: author, FromPlatform: platform, Body: req.Body}); err != nil {
			return err
		}
		upd := sqlc.UpdateSupportTicketAfterMessageParams{ID: id, TenantID: tenantID, LastMessageAt: now, AssignedTo: cur.AssignedTo}
		if platform {
			upd.Status, upd.SchoolUnread = TicketAnswered, true
			if upd.AssignedTo == nil {
				upd.AssignedTo = &author
			}
		} else {
			upd.Status, upd.PlatformUnread = TicketOpen, true
		}
		if err := q.UpdateSupportTicketAfterMessage(ctx, upd); err != nil {
			return err
		}
		t, err = thread(ctx, q, tenantID, id, platform)
		return err
	})
	return t, err
}

func (s *Service) setStatus(ctx context.Context, tenantID, id uuid.UUID, status string, platform bool) (TicketThread, error) {
	var t TicketThread
	err := database.WithTenantTx(ctx, s.db, tenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		cur, err := thread(ctx, q, tenantID, id, platform)
		if err != nil {
			return err
		}
		if cur.Status != status {
			if err := q.SetSupportTicketStatus(ctx, sqlc.SetSupportTicketStatusParams{Status: status,
				ResolvedAt: resolvedAt(status, s.clock.Now()), ID: id, TenantID: tenantID}); err != nil {
				return err
			}
		}
		t, err = thread(ctx, q, tenantID, id, platform)
		return err
	})
	return t, err
}

// thread reads a ticket and its messages inside the school's transaction. platform picks whose unread flag shows.
func thread(ctx context.Context, q *sqlc.Queries, tenantID, id uuid.UUID, platform bool) (TicketThread, error) {
	r, err := q.SupportTicket(ctx, sqlc.SupportTicketParams{ID: id, TenantID: tenantID})
	if err != nil {
		if database.IsNoRows(err) {
			return TicketThread{}, apperr.NotFound("ticket")
		}
		return TicketThread{}, err
	}
	msgs, err := q.SupportMessages(ctx, sqlc.SupportMessagesParams{TicketID: id, TenantID: tenantID})
	if err != nil {
		return TicketThread{}, err
	}
	unread := r.SchoolUnread
	if platform {
		unread = r.PlatformUnread
	}
	t := TicketThread{Ticket: Ticket{ID: r.ID, Number: r.Number, Subject: r.Subject, Category: r.Category,
		Priority: r.Priority, Status: r.Status, Unread: unread, OpenedBy: r.OpenedByName, Messages: int64(len(msgs)),
		LastMessageAt: r.LastMessageAt, CreatedAt: r.CreatedAt, ResolvedAt: r.ResolvedAt,
		Assignee: assignee(r.AssignedTo, r.AssigneeName)}, Thread: make([]TicketMessage, len(msgs))}
	for i, m := range msgs {
		t.Thread[i] = TicketMessage{ID: m.ID, FromPlatform: m.FromPlatform, Author: m.AuthorName, Body: m.Body, CreatedAt: m.CreatedAt}
	}
	return t, nil
}
