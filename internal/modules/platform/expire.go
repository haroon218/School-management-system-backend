package platform

import (
	"context"
	"errors"
	"time"

	"github.com/riverqueue/river"

	"github.com/haroon218/school-management-system-backend/internal/core/apperr"
	"github.com/haroon218/school-management-system-backend/internal/core/audit"
	"github.com/haroon218/school-management-system-backend/internal/db/sqlc"
)

// trialEndedReason is recorded on the automatic trial → past_due move.
const trialEndedReason = "Trial ended"

// expireTrialsArgs is the hourly trial-expiry job (5.6).
type expireTrialsArgs struct{}

func (expireTrialsArgs) Kind() string { return "platform.expire_trials" }

type expireTrialsWorker struct {
	river.WorkerDefaults[expireTrialsArgs]
	svc *Service
}

func (w *expireTrialsWorker) Work(ctx context.Context, _ *river.Job[expireTrialsArgs]) error {
	_, err := w.svc.ExpireTrials(ctx)
	return err
}

// expireEvery is how often trials are checked; a trial ends at most this late.
const expireEvery = time.Hour

// ExpireTrials moves every school whose trial is over from trial to past_due, so it keeps working while
// someone follows up, and the console shows it as overdue (D081). Returns how many moved. Safe to re-run:
// a school another move got to first is skipped.
func (s *Service) ExpireTrials(ctx context.Context) (int, error) {
	ids, err := sqlc.New(s.db).PlatformExpiredTrials(ctx, s.clock.Now())
	if err != nil {
		return 0, err
	}
	moved := 0
	for _, id := range ids {
		err := s.move(ctx, id, StatusPastDue, trialEndedReason, nil, audit.Meta{})
		var ae *apperr.Error
		if errors.As(err, &ae) {
			continue // moved by someone else meanwhile, or gone
		} else if err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}
