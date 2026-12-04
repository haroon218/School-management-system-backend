package comms

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/database"
	"github.com/haroon218/school-management-system-backend/internal/core/mailer"
	"github.com/haroon218/school-management-system-backend/internal/core/sms"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

const deliverAttempts = 5

// deliverArgs sends one queued delivery.
type deliverArgs struct {
	TenantID   uuid.UUID `json:"tenant_id"`
	DeliveryID uuid.UUID `json:"delivery_id"`
}

func (deliverArgs) Kind() string { return "comms.deliver" }

type deliverWorker struct {
	river.WorkerDefaults[deliverArgs]
	svc *Service
}

func (w *deliverWorker) Timeout(*river.Job[deliverArgs]) time.Duration { return time.Minute }

func (w *deliverWorker) Work(ctx context.Context, job *river.Job[deliverArgs]) error {
	return w.svc.deliver(ctx, job.Args, job.Attempt >= job.MaxAttempts)
}

// deliver sends one delivery and records the outcome. Errors are retried by River until the last
// attempt, which marks the delivery failed; a missing SMS provider fails at once.
func (s *Service) deliver(ctx context.Context, a deliverArgs, last bool) error {
	var sendErr error
	err := database.WithTenantTx(ctx, s.db, a.TenantID, func(ctx context.Context, tx pgx.Tx) error {
		q := sqlc.New(tx)
		d, err := q.CommGetDelivery(ctx, sqlc.CommGetDeliveryParams{TenantID: a.TenantID, ID: a.DeliveryID})
		if database.IsNoRows(err) {
			return nil
		} else if err != nil {
			return err
		}
		if d.Status != "queued" {
			return nil
		}
		var ref, provider string
		switch d.Channel {
		case ChannelEmail:
			provider = "email"
			sendErr = s.mailer.Send(ctx, mailer.Message{To: d.Recipient, Subject: d.Subject, Text: d.Body})
		case ChannelSMS:
			provider = s.sms.Name()
			ref, sendErr = s.sms.Send(ctx, d.Recipient, d.Body)
		default:
			sendErr = errors.New("channel not supported yet")
		}
		arg := sqlc.CommFinishDeliveryParams{TenantID: a.TenantID, ID: d.ID, Provider: provider, Status: "sent"}
		if ref != "" {
			arg.ProviderRef = &ref
		}
		if d.Channel == ChannelSMS {
			arg.CostUnits = smsParts(d.Body)
		}
		if sendErr != nil {
			msg := sendErr.Error()
			arg.Error, arg.CostUnits = &msg, 0
			permanent := errors.Is(sendErr, sms.ErrDisabled) || d.Channel != ChannelEmail && d.Channel != ChannelSMS
			if !last && !permanent {
				arg.Status = "queued"
				return q.CommFinishDelivery(ctx, arg)
			}
			arg.Status, sendErr = "failed", nil
			return q.CommFinishDelivery(ctx, arg)
		}
		now := s.clock.Now()
		arg.SentAt = &now
		return q.CommFinishDelivery(ctx, arg)
	})
	if err != nil {
		return err
	}
	return sendErr // retried by River
}

// smsParts is how many SMS segments a message takes (GSM-7: 160, then 153 per part; Unicode: 70 / 67).
func smsParts(text string) int32 {
	n, unicode := 0, false
	for _, r := range text {
		n++
		if r > 127 {
			unicode = true
		}
	}
	single, multi := 160, 153
	if unicode {
		single, multi = 70, 67
	}
	if n <= single {
		return 1
	}
	return int32((n + multi - 1) / multi)
}

// ── Scheduled notices ───────────────────────────────────────────────────

// publishArgs publishes a scheduled notice when its time comes.
type publishArgs struct {
	TenantID       uuid.UUID `json:"tenant_id"`
	AnnouncementID uuid.UUID `json:"announcement_id"`
}

func (publishArgs) Kind() string { return "comms.publish_announcement" }

type publishWorker struct {
	river.WorkerDefaults[publishArgs]
	svc *Service
}

func (w *publishWorker) Work(ctx context.Context, job *river.Job[publishArgs]) error {
	return w.svc.publishScheduled(ctx, job.Args)
}
