package comms

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Notification is an entry in the caller's in-app inbox.
type Notification struct {
	ID        uuid.UUID       `json:"id"`
	EventKey  string          `json:"event_key"`
	Title     string          `json:"title"`
	Body      string          `json:"body"`
	Link      string          `json:"link"`
	Data      json.RawMessage `json:"data"`
	ReadAt    *time.Time      `json:"read_at"`
	CreatedAt time.Time       `json:"created_at"`
}

// Unread counts the caller's unread notifications and notices (for the bell badge).
type Unread struct {
	Notifications int64 `json:"notifications"`
	Notices       int64 `json:"notices"`
	Messages      int64 `json:"messages"` // conversations with unread messages
}

// Inbox lists the caller's notifications, newest first.
func (s *Service) Inbox(ctx context.Context, p *auth.Principal, unreadOnly bool, page httpx.PageParams) ([]Notification, httpx.ListMeta, error) {
	out := []Notification{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.CommInboxParams{TenantID: p.TenantID, UserID: p.UserID, UnreadOnly: unreadOnly, Lim: int32(page.Limit + 1)}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.CommInbox(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			out = append(out, Notification{ID: r.ID, EventKey: r.EventKey, Title: r.Title, Body: r.Body, Link: r.Link,
				Data: r.Data, ReadAt: r.ReadAt, CreatedAt: r.CreatedAt})
		}
		return nil
	})
	return out, meta, err
}

// UnreadCounts returns the bell badge numbers.
func (s *Service) UnreadCounts(ctx context.Context, p *auth.Principal) (Unread, error) {
	var out Unread
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		now := s.clock.Now()
		r, err := q.CommUnreadCounts(ctx, sqlc.CommUnreadCountsParams{TenantID: p.TenantID, UserID: p.UserID, Now: &now})
		if err != nil {
			return err
		}
		out = Unread{Notifications: r.Notifications, Notices: r.Announcements}
		out.Messages, err = q.MsgUnreadThreads(ctx, sqlc.MsgUnreadThreadsParams{TenantID: p.TenantID, UserID: p.UserID})
		return err
	})
	return out, err
}

// ReadNotification marks one notification read.
func (s *Service) ReadNotification(ctx context.Context, p *auth.Principal, id uuid.UUID) error {
	return s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		now := s.clock.Now()
		n, err := q.CommReadNotification(ctx, sqlc.CommReadNotificationParams{TenantID: p.TenantID, UserID: p.UserID, ID: id, Now: &now})
		if err == nil && n == 0 {
			return errNotification
		}
		return err
	})
}

// ReadAll marks every notification read.
func (s *Service) ReadAll(ctx context.Context, p *auth.Principal) (int64, error) {
	var n int64
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		now := s.clock.Now()
		var err error
		n, err = q.CommReadAllNotifications(ctx, sqlc.CommReadAllNotificationsParams{TenantID: p.TenantID, UserID: p.UserID, Now: &now})
		return err
	})
	return n, err
}

// ── Delivery log ──

// Delivery is one email / SMS in the outbox.
type Delivery struct {
	ID             uuid.UUID  `json:"id"`
	EventKey       string     `json:"event_key"`
	AnnouncementID *uuid.UUID `json:"announcement_id"`
	Channel        string     `json:"channel"`
	Recipient      string     `json:"recipient"`
	RecipientName  string     `json:"recipient_name"`
	Subject        string     `json:"subject"`
	Status         string     `json:"status"`
	Provider       string     `json:"provider"`
	Error          *string    `json:"error"`
	Attempts       int32      `json:"attempts"`
	CostUnits      int32      `json:"cost_units"`
	SentAt         *time.Time `json:"sent_at"`
	CreatedAt      time.Time  `json:"created_at"`
}

// DeliveryFilter narrows the delivery log.
type DeliveryFilter struct {
	Channel        *string
	Status         *string
	EventKey       *string
	AnnouncementID *uuid.UUID
	Q              *string
}

// DeliveryStat totals deliveries over the last 30 days.
type DeliveryStat struct {
	Channel string `json:"channel"`
	Status  string `json:"status"`
	Count   int64  `json:"count"`
	Units   int64  `json:"units"`
}

// Deliveries lists the outbox, newest first.
func (s *Service) Deliveries(ctx context.Context, p *auth.Principal, f DeliveryFilter, page httpx.PageParams) ([]Delivery, httpx.ListMeta, error) {
	out := []Delivery{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.CommDeliveriesParams{TenantID: p.TenantID, Channel: f.Channel, Status: f.Status, EventKey: f.EventKey,
			AnnouncementID: f.AnnouncementID, Q: f.Q, Lim: int32(page.Limit + 1)}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.CommDeliveries(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			out = append(out, Delivery(r))
		}
		return nil
	})
	return out, meta, err
}

// DeliveryStats totals the last 30 days by channel and status.
func (s *Service) DeliveryStats(ctx context.Context, p *auth.Principal) ([]DeliveryStat, error) {
	out := []DeliveryStat{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		rows, err := q.CommDeliveryStats(ctx, sqlc.CommDeliveryStatsParams{TenantID: p.TenantID, Since: s.clock.Now().AddDate(0, 0, -30)})
		for _, r := range rows {
			out = append(out, DeliveryStat{Channel: r.Channel, Status: r.Status, Count: r.N, Units: r.Units})
		}
		return err
	})
	return out, err
}
