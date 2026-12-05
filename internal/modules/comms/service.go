// Package comms implements M12 Communication (2.5, D038): notices with read receipts, the in-app
// inbox, notification templates and the email / SMS outbox, plus guardian alerts other modules raise.
package comms

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/core/auth"
	"github.com/haroon218/school-management-system-backend/internal/core/clock"
	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/jobs"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/sms"
	"github.com/haroon218/school-management-system-backend/internal/core/storage"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// Service implements M12.
type Service struct {
	db     *pgxpool.Pool
	clock  clock.Clock
	jobs   *jobs.Queue
	mailer mailer.Mailer
	sms    sms.Sender
	store  storage.Storage
}

const (
	permView   = "comms.announcement.view"
	permManage = "comms.announcement.manage"
)

var (
	errAnnouncement  = apperr.NotFound("Notice")
	errNotification  = apperr.NotFound("Notification")
	errTemplate      = apperr.NotFound("Template")
	errBranchScope   = apperr.ForbiddenCode("branch_scope", "You can only send notices to your own branches.")
	errNotEditable   = apperr.Conflict("not_editable", "Published notices can't be edited; archive it and send a new one.")
	errNotDeletable  = apperr.Conflict("not_deletable", "Published notices can't be deleted; archive them instead.")
	errNoRecipients  = apperr.Rule("no_recipients", "Nobody matches this audience.")
	errNotArchivable = apperr.Conflict("not_published", "Only published notices can be archived.")
	errNoAck         = apperr.Conflict("no_ack_needed", "This notice doesn't ask for an acknowledgement.")
)

type fieldError struct{ field, code, msg string }

func validation(fe []fieldError) error {
	out := make([]apperr.FieldError, len(fe))
	for i, f := range fe {
		out[i] = apperr.FieldError{Field: f.field, Code: f.code, Message: f.msg}
	}
	return apperr.Validation(out)
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func (s *Service) tx(ctx context.Context, p *auth.Principal, fn func(context.Context, pgx.Tx, *sqlc.Queries) error) error {
	return database.WithTenantTx(ctx, s.db, p.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, tx, sqlc.New(tx))
	})
}

func (s *Service) audit(ctx context.Context, tx pgx.Tx, p *auth.Principal, action, entity string, id *uuid.UUID,
	branchID *uuid.UUID, before, after any, m audit.Meta) error {
	var actor *uuid.UUID
	if p.UserID != uuid.Nil {
		actor = &p.UserID
	}
	return audit.Write(ctx, tx, audit.Entry{
		TenantID: p.TenantID, ActorID: actor, Action: action, EntityType: entity, EntityID: id,
		BranchID: branchID, Before: before, After: after,
	}, m)
}

// school returns the school's name and time zone.
func (s *Service) school(ctx context.Context, q *sqlc.Queries, tenantID uuid.UUID) (string, *time.Location) {
	t, err := q.CommTenant(ctx, tenantID)
	if err != nil {
		return "", time.UTC
	}
	loc, err := time.LoadLocation(t.Timezone)
	if err != nil {
		loc = time.UTC
	}
	return t.Name, loc
}

// ── Sending ─────────────────────────────────────────────────────────────

// contact is one person a message goes to. UserID is uuid.Nil for people without a portal account
// (they only get email / SMS).
type contact struct {
	UserID uuid.UUID
	Name   string
	Email  string
	Phone  string
	// NameVar is the variable the name fills ("recipient.name", "guardian.name").
	NameVar string
}

// message is one event sent to a set of contacts with shared variables.
type message struct {
	Event    string
	Ref      string // de-duplicates per recipient; "" = never de-duplicated
	Link     string
	Data     map[string]any
	Vars     map[string]string
	Contacts []contact
	// Channels limits the external channels (nil = every channel with an active template).
	Channels       []string
	AnnouncementID *uuid.UUID
}

type sent struct{ inApp, queued int }

// send writes in-app notifications and queues email / SMS deliveries for msgs, inside tx.
// Delivery jobs are enqueued in the same transaction, so nothing goes out if it rolls back.
func (s *Service) send(ctx context.Context, tx pgx.Tx, q *sqlc.Queries, tenantID uuid.UUID, tpls templateSet, msgs []message) (sent, error) {
	var out sent
	schoolName, _ := s.school(ctx, q, tenantID)
	type batchKey struct {
		event string
		ann   uuid.UUID
	}
	notes := map[string]*sqlc.CommInsertNotificationsParams{}
	dels := map[batchKey]*sqlc.CommInsertDeliveriesParams{}
	for _, msg := range msgs {
		vars := map[string]string{"school.name": schoolName}
		for k, v := range msg.Vars {
			vars[k] = v
		}
		data, _ := json.Marshal(msg.Data)
		if msg.Data == nil {
			data = []byte("{}")
		}
		seenUser, seenAddr := map[uuid.UUID]bool{}, map[string]bool{}
		for _, c := range msg.Contacts {
			cv := vars
			if c.NameVar != "" {
				cv = make(map[string]string, len(vars)+1)
				for k, v := range vars {
					cv[k] = v
				}
				cv[c.NameVar] = c.Name
			}
			if tpl, ok := tpls.active(msg.Event, ChannelInApp); ok && c.UserID != uuid.Nil && !seenUser[c.UserID] {
				seenUser[c.UserID] = true
				n := notes[msg.Event]
				if n == nil {
					n = &sqlc.CommInsertNotificationsParams{TenantID: tenantID, EventKey: msg.Event}
					notes[msg.Event] = n
				}
				n.Ids = append(n.Ids, newID())
				n.UserIds = append(n.UserIds, c.UserID)
				n.Refs = append(n.Refs, msg.Ref)
				n.Titles = append(n.Titles, render(tpl.Subject, cv))
				n.Bodies = append(n.Bodies, render(tpl.Body, cv))
				n.Links = append(n.Links, msg.Link)
				n.Datas = append(n.Datas, data)
			}
			for _, ch := range []string{ChannelEmail, ChannelSMS} {
				addr, provider := c.Email, "email"
				if ch == ChannelSMS {
					addr, provider = c.Phone, s.sms.Name()
					if !s.sms.Enabled() {
						continue
					}
				}
				tpl, ok := tpls.active(msg.Event, ch)
				if !ok || addr == "" || seenAddr[ch+addr] || (msg.Channels != nil && !contains(msg.Channels, ch)) {
					continue
				}
				seenAddr[ch+addr] = true
				var ann uuid.UUID
				if msg.AnnouncementID != nil {
					ann = *msg.AnnouncementID
				}
				k := batchKey{msg.Event, ann}
				d := dels[k]
				if d == nil {
					d = &sqlc.CommInsertDeliveriesParams{TenantID: tenantID, EventKey: msg.Event, AnnouncementID: msg.AnnouncementID}
					dels[k] = d
				}
				d.Ids = append(d.Ids, newID())
				d.Refs = append(d.Refs, msg.Ref)
				d.Channels = append(d.Channels, ch)
				d.Recipients = append(d.Recipients, addr)
				d.Names = append(d.Names, c.Name)
				d.Subjects = append(d.Subjects, render(tpl.Subject, cv))
				d.Bodies = append(d.Bodies, render(tpl.Body, cv))
				d.Providers = append(d.Providers, provider)
			}
		}
	}
	for _, n := range notes {
		ids, err := q.CommInsertNotifications(ctx, *n)
		if err != nil {
			return out, err
		}
		out.inApp += len(ids)
	}
	for _, d := range dels {
		ids, err := q.CommInsertDeliveries(ctx, *d)
		if err != nil {
			return out, err
		}
		for _, id := range ids {
			if err := s.jobs.InsertTx(ctx, tx, deliverArgs{TenantID: tenantID, DeliveryID: id},
				&river.InsertOpts{MaxAttempts: deliverAttempts}); err != nil {
				return out, err
			}
		}
		out.queued += len(ids)
	}
	return out, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ── Guardian alerts (raised by other modules) ───────────────────────────

// GuardianAlert is one student's event, sent to all of their guardians.
type GuardianAlert struct {
	StudentID uuid.UUID
	Ref       string // de-duplicates (e.g. the date); combined with the student id
	Link      string
	Vars      map[string]string // student.name is filled in
}

// NotifyGuardians tells each student's guardians about event, inside the caller's transaction.
// Unknown events and students without guardians are skipped.
func (s *Service) NotifyGuardians(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, event string, alerts []GuardianAlert) error {
	if len(alerts) == 0 {
		return nil
	}
	q := sqlc.New(tx)
	ids := make([]uuid.UUID, len(alerts))
	for i, a := range alerts {
		ids[i] = a.StudentID
	}
	rows, err := q.CommGuardiansOf(ctx, sqlc.CommGuardiansOfParams{TenantID: tenantID, StudentIds: ids})
	if err != nil {
		return err
	}
	byStudent := map[uuid.UUID][]sqlc.CommGuardiansOfRow{}
	for _, r := range rows {
		byStudent[r.StudentID] = append(byStudent[r.StudentID], r)
	}
	tpls, err := s.templates(ctx, q, tenantID)
	if err != nil {
		return err
	}
	msgs := make([]message, 0, len(alerts))
	for _, a := range alerts {
		gs := byStudent[a.StudentID]
		if len(gs) == 0 {
			continue
		}
		vars := map[string]string{"student.name": gs[0].StudentName}
		for k, v := range a.Vars {
			vars[k] = v
		}
		m := message{Event: event, Link: a.Link, Vars: vars, Data: map[string]any{"student_id": a.StudentID}}
		if a.Ref != "" {
			m.Ref = a.Ref + "/" + a.StudentID.String()
		}
		for _, g := range gs {
			m.Contacts = append(m.Contacts, contact{UserID: g.UserID, Name: g.FullName, Email: g.Email, Phone: g.Phone, NameVar: "guardian.name"})
		}
		msgs = append(msgs, m)
	}
	_, err = s.send(ctx, tx, q, tenantID, tpls, msgs)
	return err
}

// ContactAlert is a message for someone who may have no portal account (e.g. an admission applicant's guardian):
// email and SMS only.
type ContactAlert struct {
	Name, Email, Phone string
	Ref                string // de-duplicates per address
	Vars               map[string]string
}

// UserAlert is an event for a staff login (in-app plus email).
type UserAlert struct {
	UserID      uuid.UUID
	Name, Email string
	Ref         string // de-duplicates per user
	Link        string
	Vars        map[string]string // recipient.name is filled in
}

// NotifyUsers sends event to each user in-app and by email, inside the caller's transaction.
func (s *Service) NotifyUsers(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, event string, alerts []UserAlert) error {
	if len(alerts) == 0 {
		return nil
	}
	q := sqlc.New(tx)
	tpls, err := s.templates(ctx, q, tenantID)
	if err != nil {
		return err
	}
	msgs := make([]message, 0, len(alerts))
	for _, a := range alerts {
		msgs = append(msgs, message{Event: event, Ref: a.Ref, Link: a.Link, Vars: a.Vars, Channels: []string{ChannelEmail},
			Contacts: []contact{{UserID: a.UserID, Name: a.Name, Email: a.Email, NameVar: "recipient.name"}}})
	}
	_, err = s.send(ctx, tx, q, tenantID, tpls, msgs)
	return err
}

// NotifyContacts sends event to each contact by email / SMS, inside the caller's transaction.
func (s *Service) NotifyContacts(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, event string, alerts []ContactAlert) error {
	if len(alerts) == 0 {
		return nil
	}
	q := sqlc.New(tx)
	tpls, err := s.templates(ctx, q, tenantID)
	if err != nil {
		return err
	}
	msgs := make([]message, 0, len(alerts))
	for _, a := range alerts {
		msgs = append(msgs, message{Event: event, Ref: a.Ref, Vars: a.Vars,
			Contacts: []contact{{Name: a.Name, Email: a.Email, Phone: a.Phone, NameVar: "guardian.name"}}})
	}
	_, err = s.send(ctx, tx, q, tenantID, tpls, msgs)
	return err
}
