// Package jobs wraps River (Postgres-backed background jobs, D008). Modules register workers in their
// constructors and enqueue with InsertTx inside their business transaction, so a job exists only if the
// transaction commits.
package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// Queue owns the River client. Build it after every module registered its workers.
type Queue struct {
	pool    *pgxpool.Pool
	log     *slog.Logger
	workers *river.Workers
	client  *river.Client[pgx.Tx]
	// PollInterval overrides River's fallback fetch poll (tests use a short one).
	PollInterval time.Duration
	MaxWorkers   int
}

// New returns a queue with an empty worker registry.
func New(pool *pgxpool.Pool, log *slog.Logger) *Queue {
	return &Queue{pool: pool, log: log, workers: river.NewWorkers(), MaxWorkers: 10}
}

// Register adds a worker. Call before Build.
func Register[T river.JobArgs](q *Queue, w river.Worker[T]) { river.AddWorker(q.workers, w) }

// Build creates the River client.
func (q *Queue) Build() error {
	cfg := &river.Config{
		Logger:  q.log,
		Workers: q.workers,
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: q.MaxWorkers}},
	}
	if q.PollInterval > 0 {
		cfg.FetchPollInterval, cfg.FetchCooldown = q.PollInterval, q.PollInterval/2
	}
	c, err := river.NewClient(riverpgxv5.New(q.pool), cfg)
	if err != nil {
		return err
	}
	q.client = c
	return nil
}

// Start begins working jobs until Stop (or ctx is cancelled).
func (q *Queue) Start(ctx context.Context) error {
	if q.client == nil {
		return errors.New("jobs: Build not called")
	}
	return q.client.Start(ctx)
}

// Stop waits for running jobs to finish (bounded by ctx).
func (q *Queue) Stop(ctx context.Context) error {
	if q.client == nil {
		return nil
	}
	return q.client.Stop(ctx)
}

// InsertTx enqueues a job inside tx.
func (q *Queue) InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) error {
	if q.client == nil {
		return errors.New("jobs: Build not called")
	}
	_, err := q.client.InsertTx(ctx, tx, args, opts)
	return err
}
