package comms

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/httpx"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Audience says who a notice reaches (D038). Guardians are those of students currently enrolled
// (active year) in the chosen classes / sections; staff are matched by role within the notice's branch.
type Audience struct {
	AllStaff     bool        `json:"all_staff"`
	AllGuardians bool        `json:"all_guardians"`
	RoleIDs      []uuid.UUID `json:"role_ids"`
	ClassIDs     []uuid.UUID `json:"class_ids"`
	SectionIDs   []uuid.UUID `json:"section_ids"`
	UserIDs      []uuid.UUID `json:"user_ids"`
}

func (a Audience) empty() bool {
	return !a.AllStaff && !a.AllGuardians && len(a.RoleIDs)+len(a.ClassIDs)+len(a.SectionIDs)+len(a.UserIDs) == 0
}

func (a *Audience) normalize() {
	for _, l := range []*[]uuid.UUID{&a.RoleIDs, &a.ClassIDs, &a.SectionIDs, &a.UserIDs} {
		if *l == nil {
			*l = []uuid.UUID{}
		}
		slices.SortFunc(*l, func(x, y uuid.UUID) int { return strings.Compare(x.String(), y.String()) })
		*l = slices.Compact(*l)
	}
}

// AnnouncementInput creates or edits a draft notice.
type AnnouncementInput struct {
	BranchID    *uuid.UUID
	Title       string
	Body        string
	Audience    Audience
	Channels    []string // extra channels besides in-app: email, sms
	Attachments []uuid.UUID
	RequiresAck bool
	PublishAt   *time.Time // nil = publish immediately when published
	ExpiresAt   *time.Time
}

// Attachment is a file on a notice.
type Attachment struct {
	ID        uuid.UUID `json:"id"`
	FileName  string    `json:"file_name"`
	Mime      string    `json:"mime"`
	SizeBytes int64     `json:"size_bytes"`
}

// Announcement is a notice with its read receipt totals.
type Announcement struct {
	ID          uuid.UUID    `json:"id"`
	BranchID    *uuid.UUID   `json:"branch_id"`
	BranchName  string       `json:"branch_name"`
	Title       string       `json:"title"`
	Body        string       `json:"body"`
	Audience    Audience     `json:"audience"`
	Channels    []string     `json:"channels"`
	Attachments []Attachment `json:"attachments"`
	RequiresAck bool         `json:"requires_ack"`
	PublishAt   *time.Time   `json:"publish_at"`
	ExpiresAt   *time.Time   `json:"expires_at"`
	Status      string       `json:"status"`
	PublishedAt *time.Time   `json:"published_at"`
	Recipients  int32        `json:"recipients"`
	// Readers is how many recipients have a portal account (read receipts are counted among them).
	Readers       int64     `json:"readers"`
	ReadCount     int64     `json:"read_count"`
	AckCount      int64     `json:"ack_count"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// AnnouncementSummary is a row of the notices list.
type AnnouncementSummary struct {
	ID          uuid.UUID  `json:"id"`
	BranchID    *uuid.UUID `json:"branch_id"`
	BranchName  string     `json:"branch_name"`
	Title       string     `json:"title"`
	Status      string     `json:"status"`
	RequiresAck bool       `json:"requires_ack"`
	Channels    []string   `json:"channels"`
	PublishAt   *time.Time `json:"publish_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
	PublishedAt *time.Time `json:"published_at"`
	Recipients  int32      `json:"recipients"`
	// Readers is how many recipients have a portal account (read receipts are counted among them).
	Readers       int64     `json:"readers"`
	ReadCount     int64     `json:"read_count"`
	AckCount      int64     `json:"ack_count"`
	CreatedByName string    `json:"created_by_name"`
	CreatedAt     time.Time `json:"created_at"`
}

// AnnouncementFilter narrows the notices list.
type AnnouncementFilter struct {
	BranchID *uuid.UUID
	Status   *string
	Q        *string
}

// Receipt is one recipient's read state.
type Receipt struct {
	UserID         uuid.UUID  `json:"user_id"`
	FullName       string     `json:"full_name"`
	UserType       string     `json:"user_type"`
	ReadAt         *time.Time `json:"read_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
}

// FeedItem is a notice as its recipient sees it.
type FeedItem struct {
	ID             uuid.UUID    `json:"id"`
	Title          string       `json:"title"`
	Body           string       `json:"body"`
	Attachments    []Attachment `json:"attachments"`
	RequiresAck    bool         `json:"requires_ack"`
	PublishedAt    *time.Time   `json:"published_at"`
	ExpiresAt      *time.Time   `json:"expires_at"`
	CreatedByName  string       `json:"created_by_name"`
	ReadAt         *time.Time   `json:"read_at"`
	AcknowledgedAt *time.Time   `json:"acknowledged_at"`
}

func (s *Service) checkInput(ctx context.Context, q *sqlc.Queries, p *auth.Principal, in *AnnouncementInput) error {
	in.Title, in.Body = strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	in.Audience.normalize()
	if in.Channels == nil {
		in.Channels = []string{}
	}
	slices.Sort(in.Channels)
	in.Channels = slices.Compact(in.Channels)
	if in.Attachments == nil {
		in.Attachments = []uuid.UUID{}
	}
	in.Attachments = slices.Compact(in.Attachments)
	var fe []fieldError
	if in.Title == "" {
		fe = append(fe, fieldError{"title", "required", "Give the notice a title."})
	} else if len([]rune(in.Title)) > 200 {
		fe = append(fe, fieldError{"title", "too_long", "Titles can be at most 200 characters."})
	}
	if in.Body == "" {
		fe = append(fe, fieldError{"body", "required", "Write the notice."})
	} else if len([]rune(in.Body)) > 20000 {
		fe = append(fe, fieldError{"body", "too_long", "Notices can be at most 20,000 characters."})
	}
	if in.Audience.empty() {
		fe = append(fe, fieldError{"audience", "required", "Choose who the notice is for."})
	}
	for _, c := range in.Channels {
		if c != ChannelEmail && c != ChannelSMS {
			fe = append(fe, fieldError{"channels", "invalid", "Channels can be email and sms."})
		} else if c == ChannelSMS && !s.sms.Enabled() {
			fe = append(fe, fieldError{"channels", "sms_unavailable", "SMS isn't set up for this school."})
		}
	}
	now := s.clock.Now()
	if in.ExpiresAt != nil {
		start := now
		if in.PublishAt != nil && in.PublishAt.After(now) {
			start = *in.PublishAt
		}
		if !in.ExpiresAt.After(start) {
			fe = append(fe, fieldError{"expires_at", "before_publish", "The notice must expire after it's published."})
		}
	}
	if len(in.Attachments) > 10 {
		fe = append(fe, fieldError{"attachments", "too_many", "Attach at most 10 files."})
	} else if len(in.Attachments) > 0 {
		n, err := q.CommFilesExist(ctx, sqlc.CommFilesExistParams{TenantID: p.TenantID, Ids: in.Attachments})
		if err != nil {
			return err
		}
		if int(n) != len(in.Attachments) {
			fe = append(fe, fieldError{"attachments", "not_found", "An attached file was not found."})
		}
	}
	if len(fe) > 0 {
		return validation(fe)
	}
	if in.BranchID == nil && len(p.BranchIDs) > 0 || in.BranchID != nil && !p.CanAccessBranch(*in.BranchID) {
		return errBranchScope
	}
	return nil
}

// Create saves a draft notice.
func (s *Service) Create(ctx context.Context, p *auth.Principal, in AnnouncementInput, m audit.Meta) (Announcement, error) {
	var out Announcement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		if err := s.checkInput(ctx, q, p, &in); err != nil {
			return err
		}
		aud, _ := json.Marshal(in.Audience)
		id := newID()
		if err := q.CommInsertAnnouncement(ctx, sqlc.CommInsertAnnouncementParams{
			ID: id, TenantID: p.TenantID, BranchID: in.BranchID, Title: in.Title, Body: in.Body, Audience: aud,
			Channels: in.Channels, Attachments: in.Attachments, RequiresAck: in.RequiresAck, PublishAt: in.PublishAt,
			ExpiresAt: in.ExpiresAt, CreatedBy: p.UserID,
		}); err != nil {
			return err
		}
		var err error
		if out, err = s.get(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "comms.announcement.create", "announcement", &id, in.BranchID, nil, out, m)
	})
	return out, err
}

// Update edits a draft or scheduled notice; a scheduled one goes back to draft until published again.
func (s *Service) Update(ctx context.Context, p *auth.Principal, id uuid.UUID, in AnnouncementInput, m audit.Meta) (Announcement, error) {
	var out Announcement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.get(ctx, q, p, id)
		if err != nil {
			return err
		}
		if err := s.checkInput(ctx, q, p, &in); err != nil {
			return err
		}
		aud, _ := json.Marshal(in.Audience)
		n, err := q.CommUpdateAnnouncement(ctx, sqlc.CommUpdateAnnouncementParams{
			ID: id, TenantID: p.TenantID, BranchID: in.BranchID, Title: in.Title, Body: in.Body, Audience: aud,
			Channels: in.Channels, Attachments: in.Attachments, RequiresAck: in.RequiresAck, PublishAt: in.PublishAt,
			ExpiresAt: in.ExpiresAt, UpdatedBy: &p.UserID,
		})
		if err != nil {
			return err
		} else if n == 0 {
			return errNotEditable
		}
		if out, err = s.get(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "comms.announcement.update", "announcement", &id, in.BranchID, before, out, m)
	})
	return out, err
}

// Delete removes a draft or scheduled notice.
func (s *Service) Delete(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) error {
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.get(ctx, q, p, id)
		if err != nil {
			return err
		}
		n, err := q.CommDeleteAnnouncement(ctx, sqlc.CommDeleteAnnouncementParams{TenantID: p.TenantID, ID: id})
		if err != nil {
			return err
		} else if n == 0 {
			return errNotDeletable
		}
		return s.audit(ctx, tx, p, "comms.announcement.delete", "announcement", &id, before.BranchID, before, nil, m)
	})
}

func (s *Service) get(ctx context.Context, q *sqlc.Queries, p *auth.Principal, id uuid.UUID) (Announcement, error) {
	r, err := q.CommGetAnnouncement(ctx, sqlc.CommGetAnnouncementParams{TenantID: p.TenantID, ID: id})
	if database.IsNoRows(err) || err == nil && r.BranchID != nil && !p.CanAccessBranch(*r.BranchID) {
		return Announcement{}, errAnnouncement
	} else if err != nil {
		return Announcement{}, err
	}
	out := Announcement{
		ID: r.ID, BranchID: r.BranchID, Title: r.Title, Body: r.Body, Channels: r.Channels, RequiresAck: r.RequiresAck,
		PublishAt: r.PublishAt, ExpiresAt: r.ExpiresAt, Status: r.Status, PublishedAt: r.PublishedAt,
		Recipients: r.Recipients, Readers: r.Readers, ReadCount: r.ReadCount, AckCount: r.AckCount, CreatedByName: r.CreatedByName,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.BranchName != nil {
		out.BranchName = *r.BranchName
	}
	_ = json.Unmarshal(r.Audience, &out.Audience)
	out.Audience.normalize()
	if out.Attachments, err = s.attachments(ctx, q, p.TenantID, r.Attachments); err != nil {
		return out, err
	}
	return out, nil
}

func (s *Service) attachments(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, ids []uuid.UUID) ([]Attachment, error) {
	out := []Attachment{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.CommFiles(ctx, sqlc.CommFilesParams{TenantID: tenantID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range ids { // keep the author's order
		for _, f := range rows {
			if f.ID == id {
				out = append(out, Attachment(f))
			}
		}
	}
	return out, nil
}

// Get returns one notice.
func (s *Service) Get(ctx context.Context, p *auth.Principal, id uuid.UUID) (Announcement, error) {
	var out Announcement
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		var err error
		out, err = s.get(ctx, q, p, id)
		return err
	})
	return out, err
}

// List returns notices, newest first.
func (s *Service) List(ctx context.Context, p *auth.Principal, f AnnouncementFilter, page httpx.PageParams) ([]AnnouncementSummary, httpx.ListMeta, error) {
	out := []AnnouncementSummary{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.CommListAnnouncementsParams{TenantID: p.TenantID, BranchID: f.BranchID, Status: f.Status, Q: f.Q,
			Lim: int32(page.Limit + 1)}
		if len(p.BranchIDs) > 0 {
			arg.BranchIds = p.BranchIDs
		}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.CommListAnnouncements(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: last.CreatedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			a := AnnouncementSummary{
				ID: r.ID, BranchID: r.BranchID, Title: r.Title, Status: r.Status, RequiresAck: r.RequiresAck,
				Channels: r.Channels, PublishAt: r.PublishAt, ExpiresAt: r.ExpiresAt, PublishedAt: r.PublishedAt,
				Recipients: r.Recipients, Readers: r.Readers, ReadCount: r.ReadCount, AckCount: r.AckCount, CreatedByName: r.CreatedByName,
				CreatedAt: r.CreatedAt,
			}
			if r.BranchName != nil {
				a.BranchName = *r.BranchName
			}
			out = append(out, a)
		}
		return nil
	})
	return out, meta, err
}

// Publish sends a draft notice now, or schedules it when publish_at is in the future.
func (s *Service) Publish(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Announcement, error) {
	var out Announcement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.get(ctx, q, p, id)
		if err != nil {
			return err
		}
		if _, err := q.CommLockAnnouncement(ctx, sqlc.CommLockAnnouncementParams{TenantID: p.TenantID, ID: id}); err != nil {
			return err
		}
		if before.Status != "draft" {
			return errNotEditable
		}
		action := "comms.announcement.publish"
		if before.PublishAt != nil && before.PublishAt.After(s.clock.Now()) {
			// Check the audience now so a schedule can't silently reach nobody.
			if rows, err := s.audience(ctx, q, p.TenantID, before); err != nil {
				return err
			} else if len(rows) == 0 {
				return errNoRecipients
			}
			if err := q.CommSetAnnouncementStatus(ctx, sqlc.CommSetAnnouncementStatusParams{
				TenantID: p.TenantID, ID: id, Status: "scheduled", PublishAt: before.PublishAt, UpdatedBy: &p.UserID,
			}); err != nil {
				return err
			}
			if err := s.jobs.InsertTx(ctx, tx, publishArgs{TenantID: p.TenantID, AnnouncementID: id},
				&river.InsertOpts{ScheduledAt: *before.PublishAt, MaxAttempts: 5}); err != nil {
				return err
			}
			action = "comms.announcement.schedule"
		} else if err := s.publishNow(ctx, tx, q, p, before); err != nil {
			return err
		}
		if out, err = s.get(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, action, "announcement", &id, before.BranchID,
			map[string]any{"status": before.Status}, map[string]any{"status": out.Status, "recipients": out.Recipients}, m)
	})
	return out, err
}

func (s *Service) audience(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, a Announcement) ([]sqlc.CommAudienceRow, error) {
	return q.CommAudience(ctx, sqlc.CommAudienceParams{
		TenantID: tenantID, BranchID: a.BranchID, AllGuardians: a.Audience.AllGuardians, ClassIds: a.Audience.ClassIDs,
		SectionIds: a.Audience.SectionIDs, AllStaff: a.Audience.AllStaff, RoleIds: a.Audience.RoleIDs, UserIds: a.Audience.UserIDs,
	})
}

// publishNow snapshots the audience into read receipts, fills the inbox and queues email / SMS.
func (s *Service) publishNow(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, p *auth.Principal, a Announcement) error {
	rows, err := s.audience(ctx, q, p.TenantID, a)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return errNoRecipients
	}
	reads := sqlc.CommInsertReadsParams{TenantID: p.TenantID, AnnouncementID: a.ID}
	seen := map[uuid.UUID]bool{}
	contacts := make([]contact, 0, len(rows))
	for _, r := range rows {
		if r.UserID != uuid.Nil && !seen[r.UserID] {
			seen[r.UserID] = true
			reads.Ids = append(reads.Ids, newID())
			reads.UserIds = append(reads.UserIds, r.UserID)
		}
		contacts = append(contacts, contact{UserID: r.UserID, Name: r.FullName, Email: r.Email, Phone: r.Phone, NameVar: "recipient.name"})
	}
	if len(reads.Ids) > 0 {
		if err := q.CommInsertReads(ctx, reads); err != nil {
			return err
		}
	}
	tpls, err := s.templates(ctx, q, p.TenantID)
	if err != nil {
		return err
	}
	id := a.ID
	if _, err := s.send(ctx, tx, q, p.TenantID, tpls, []message{{
		Event: EventAnnouncement, Ref: a.ID.String(), Link: "/notices/" + a.ID.String(), AnnouncementID: &id,
		Data: map[string]any{"announcement_id": a.ID}, Channels: a.Channels, Contacts: contacts,
		Vars: map[string]string{"announcement.title": a.Title, "announcement.body": a.Body, "announcement.excerpt": excerpt(a.Body, 140)},
	}}); err != nil {
		return err
	}
	now := s.clock.Now()
	var by *uuid.UUID
	if p.UserID != uuid.Nil {
		by = &p.UserID
	}
	return q.CommSetAnnouncementStatus(ctx, sqlc.CommSetAnnouncementStatusParams{
		TenantID: p.TenantID, ID: a.ID, Status: "published", PublishedAt: &now, PublishAt: a.PublishAt,
		Recipients: int32(len(contacts)), UpdatedBy: by,
	})
}

// publishScheduled runs when a scheduled notice's time comes; edits since then (back to draft or a
// later time) make it a no-op.
func (s *Service) publishScheduled(ctx context.Context, a publishArgs) error {
	p := &auth.Principal{TenantID: a.TenantID}
	return s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		row, err := q.CommLockAnnouncement(ctx, sqlc.CommLockAnnouncementParams{TenantID: a.TenantID, ID: a.AnnouncementID})
		if database.IsNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		if row.Status != "scheduled" || row.PublishAt != nil && row.PublishAt.After(s.clock.Now().Add(time.Minute)) {
			return nil
		}
		ann, err := s.get(ctx, q, p, a.AnnouncementID)
		if err != nil {
			return err
		}
		if err := s.publishNow(ctx, tx, q, p, ann); err != nil {
			if err == errNoRecipients { //nolint:errorlint // sentinel
				return q.CommSetAnnouncementStatus(ctx, sqlc.CommSetAnnouncementStatusParams{
					TenantID: a.TenantID, ID: ann.ID, Status: "draft", PublishAt: ann.PublishAt,
				})
			}
			return err
		}
		return s.audit(ctx, tx, p, "comms.announcement.publish", "announcement", &ann.ID, ann.BranchID,
			map[string]any{"status": "scheduled"}, map[string]any{"status": "published"}, audit.Meta{})
	})
}

// Archive takes a published notice out of feeds.
func (s *Service) Archive(ctx context.Context, p *auth.Principal, id uuid.UUID, m audit.Meta) (Announcement, error) {
	var out Announcement
	err := s.tx(ctx, p, func(ctx context.Context, tx pgx.Tx, q *sqlc.Queries) error {
		before, err := s.get(ctx, q, p, id)
		if err != nil {
			return err
		}
		if before.Status != "published" {
			return errNotArchivable
		}
		if err := q.CommSetAnnouncementStatus(ctx, sqlc.CommSetAnnouncementStatusParams{
			TenantID: p.TenantID, ID: id, Status: "archived", PublishedAt: before.PublishedAt, PublishAt: before.PublishAt,
			Recipients: before.Recipients, UpdatedBy: &p.UserID,
		}); err != nil {
			return err
		}
		if out, err = s.get(ctx, q, p, id); err != nil {
			return err
		}
		return s.audit(ctx, tx, p, "comms.announcement.archive", "announcement", &id, before.BranchID,
			map[string]any{"status": before.Status}, map[string]any{"status": out.Status}, m)
	})
	return out, err
}

// Receipts lists who has (not) read a published notice.
func (s *Service) Receipts(ctx context.Context, p *auth.Principal, id uuid.UUID, pendingOnly bool) ([]Receipt, error) {
	out := []Receipt{}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		a, err := s.get(ctx, q, p, id)
		if err != nil {
			return err
		}
		rows, err := q.CommReceipts(ctx, sqlc.CommReceiptsParams{TenantID: p.TenantID, AnnouncementID: id,
			PendingOnly: pendingOnly, RequiresAck: a.RequiresAck})
		if err != nil {
			return err
		}
		for _, r := range rows {
			rc := Receipt{UserID: r.UserID, FullName: r.FullName, ReadAt: r.ReadAt, AcknowledgedAt: r.AcknowledgedAt}
			if r.UserType != nil {
				rc.UserType = *r.UserType
			}
			out = append(out, rc)
		}
		return nil
	})
	return out, err
}

// ── My notices ──

// Feed lists the published notices sent to the caller, newest first.
func (s *Service) Feed(ctx context.Context, p *auth.Principal, unreadOnly bool, page httpx.PageParams) ([]FeedItem, httpx.ListMeta, error) {
	out := []FeedItem{}
	meta := httpx.ListMeta{Limit: page.Limit}
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		now := s.clock.Now()
		arg := sqlc.CommFeedParams{TenantID: p.TenantID, UserID: p.UserID, Now: &now, UnreadOnly: unreadOnly, Lim: int32(page.Limit + 1)}
		if page.Cursor != nil {
			arg.CursorTs, arg.CursorID = &page.Cursor.T, &page.Cursor.ID
		}
		rows, err := q.CommFeed(ctx, arg)
		if err != nil {
			return err
		}
		if len(rows) > page.Limit {
			rows = rows[:page.Limit]
			last := rows[len(rows)-1]
			meta.HasMore, meta.NextCursor = true, httpx.Cursor{T: *last.PublishedAt, ID: last.ID}.Encode()
		}
		for _, r := range rows {
			item, err := s.feedItem(ctx, q, p.TenantID, sqlc.CommFeedItemRow(r))
			if err != nil {
				return err
			}
			out = append(out, item)
		}
		return nil
	})
	return out, meta, err
}

func (s *Service) feedItem(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID, r sqlc.CommFeedItemRow) (FeedItem, error) {
	atts, err := s.attachments(ctx, q, tenantID, r.Attachments)
	return FeedItem{
		ID: r.ID, Title: r.Title, Body: r.Body, Attachments: atts, RequiresAck: r.RequiresAck, PublishedAt: r.PublishedAt,
		ExpiresAt: r.ExpiresAt, CreatedByName: r.CreatedByName, ReadAt: r.ReadAt, AcknowledgedAt: r.AcknowledgedAt,
	}, err
}

// FeedItem returns one of the caller's notices and marks it read.
func (s *Service) FeedItem(ctx context.Context, p *auth.Principal, id uuid.UUID) (FeedItem, error) {
	return s.markRead(ctx, p, id, false)
}

// Acknowledge records that the caller has read and accepted a notice.
func (s *Service) Acknowledge(ctx context.Context, p *auth.Principal, id uuid.UUID) (FeedItem, error) {
	return s.markRead(ctx, p, id, true)
}

func (s *Service) markRead(ctx context.Context, p *auth.Principal, id uuid.UUID, ack bool) (FeedItem, error) {
	var out FeedItem
	err := s.tx(ctx, p, func(ctx context.Context, _ pgx.Tx, q *sqlc.Queries) error {
		arg := sqlc.CommFeedItemParams{TenantID: p.TenantID, UserID: p.UserID, ID: id}
		r, err := q.CommFeedItem(ctx, arg)
		if database.IsNoRows(err) {
			return errAnnouncement
		} else if err != nil {
			return err
		}
		if ack && !r.RequiresAck {
			return errNoAck
		}
		now := s.clock.Now()
		if r.ReadAt == nil || ack && r.AcknowledgedAt == nil {
			if err := q.CommMarkRead(ctx, sqlc.CommMarkReadParams{TenantID: p.TenantID, AnnouncementID: id, UserID: p.UserID, Now: &now, Ack: ack}); err != nil {
				return err
			}
			if r, err = q.CommFeedItem(ctx, arg); err != nil {
				return err
			}
		}
		out, err = s.feedItem(ctx, q, p.TenantID, r)
		return err
	})
	return out, err
}
