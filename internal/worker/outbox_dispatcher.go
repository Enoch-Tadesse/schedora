// Package worker implements background jobs (TSP Appendix A).
package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/metrics"
	"github.com/schedora/schedora/internal/platform/redact"
	"github.com/schedora/schedora/internal/repository"
)

// Dispatcher defaults (TSP §5.9).
const (
	DefaultBatchSize    = 100
	DefaultPollInterval = time.Second
	// DefaultMaxAttempts is how many times an event is tried before it is failed.
	DefaultMaxAttempts = 5
	maxErrorLength     = 500
)

// DefaultBackoff is the wait before attempts 2, 3, 4 and 5.
var DefaultBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute}

// OutboxHandler processes one event inside the dispatcher's transaction. Its
// database writes commit together with marking the event processed.
type OutboxHandler func(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error

// ErrNoHandler is recorded for events whose type has no registered handler.
var ErrNoHandler = errors.New("no handler registered for event type")

// OutboxDispatcher claims pending events and routes them to handlers.
type OutboxDispatcher struct {
	db       *repository.DB
	queue    repository.OutboxQueue
	logger   *slog.Logger
	metrics  *metrics.App
	batch    int
	poll     time.Duration
	attempts int
	backoff  []time.Duration

	mu       sync.RWMutex
	handlers map[string]OutboxHandler
}

// NewOutboxDispatcher returns a dispatcher with the default batch size,
// backoff and attempt limit.
func NewOutboxDispatcher(db *repository.DB, logger *slog.Logger, m *metrics.App) *OutboxDispatcher {
	return &OutboxDispatcher{
		db: db, logger: logger, metrics: metrics.OrNoop(m),
		batch: DefaultBatchSize, poll: DefaultPollInterval,
		attempts: DefaultMaxAttempts, backoff: DefaultBackoff,
		handlers: map[string]OutboxHandler{},
	}
}

// Register routes eventType to h. Registering a type twice panics.
func (d *OutboxDispatcher) Register(eventType string, h OutboxHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, dup := d.handlers[eventType]; dup {
		panic("worker: duplicate outbox handler for " + eventType)
	}
	d.handlers[eventType] = h
}

func (d *OutboxDispatcher) handler(eventType string) (OutboxHandler, bool) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	h, ok := d.handlers[eventType]
	return h, ok
}

// Run dispatches until ctx is cancelled, waiting PollInterval whenever a batch
// comes back empty.
func (d *OutboxDispatcher) Run(ctx context.Context) error {
	for {
		n, err := d.RunOnce(ctx)
		if err != nil && ctx.Err() == nil {
			d.logger.ErrorContext(ctx, "outbox dispatch failed", "error", err)
		}
		if ctx.Err() != nil {
			return nil
		}
		if n > 0 && err == nil {
			continue
		}
		t := time.NewTimer(d.poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil
		case <-t.C:
		}
	}
}

// RunOnce claims one batch with FOR UPDATE SKIP LOCKED and processes it in a
// single transaction. Each event runs in its own savepoint, so one failing
// handler does not undo the others. If the process dies before commit, the
// locks are released and the whole batch is claimed again later.
func (d *OutboxDispatcher) RunOnce(ctx context.Context) (int, error) {
	var claimed int
	var results []string
	err := d.db.InTx(ctx, repository.Scope{Kind: repository.ScopeWorker}, func(ctx context.Context, tx pgx.Tx) error {
		claimed, results = 0, results[:0]
		now := d.db.Clock().Now()
		events, err := d.queue.Claim(ctx, tx, now, d.batch)
		if err != nil {
			return err
		}
		claimed = len(events)
		for _, ev := range events {
			result, err := d.dispatch(ctx, tx, ev, now)
			if err != nil {
				return err
			}
			results = append(results, result)
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("outbox batch: %w", err)
	}
	for _, r := range results {
		d.metrics.OutboxEvents.Inc(r)
	}
	d.updateLag(ctx)
	return claimed, nil
}

func (d *OutboxDispatcher) dispatch(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent, now time.Time) (string, error) {
	handlerErr := ErrNoHandler
	if h, ok := d.handler(ev.EventType); ok {
		sp, err := tx.Begin(ctx)
		if err != nil {
			return "", fmt.Errorf("outbox savepoint: %w", err)
		}
		handlerErr = h(ctx, sp, ev)
		if handlerErr == nil {
			if err := sp.Commit(ctx); err != nil {
				return "", fmt.Errorf("release outbox savepoint: %w", err)
			}
			if err := d.queue.MarkProcessed(ctx, tx, ev.ID, now); err != nil {
				return "", err
			}
			return "processed", nil
		}
		if err := sp.Rollback(ctx); err != nil {
			return "", fmt.Errorf("roll back outbox savepoint: %w", err)
		}
	}

	msg := truncate(redact.MaskPhones(handlerErr.Error()), maxErrorLength)
	attempt := ev.Attempts + 1
	if attempt >= d.attempts {
		d.logger.ErrorContext(ctx, "outbox event failed", "event_id", ev.ID, "event_type", ev.EventType,
			"attempts", attempt, "error", msg)
		if err := d.queue.MarkFailed(ctx, tx, ev.ID, msg); err != nil {
			return "", err
		}
		return "failed", nil
	}
	wait := d.backoff[min(attempt-1, len(d.backoff)-1)]
	d.logger.WarnContext(ctx, "outbox event will be retried", "event_id", ev.ID, "event_type", ev.EventType,
		"attempts", attempt, "retry_in", wait.String(), "error", msg)
	if err := d.queue.MarkRetry(ctx, tx, ev.ID, now.Add(wait), msg); err != nil {
		return "", err
	}
	return "retry", nil
}

func (d *OutboxDispatcher) updateLag(ctx context.Context) {
	err := d.db.InTx(ctx, repository.Scope{Kind: repository.ScopeWorker}, func(ctx context.Context, tx pgx.Tx) error {
		lag, err := d.queue.LagSeconds(ctx, tx, d.db.Clock().Now())
		if err != nil {
			return err
		}
		d.metrics.OutboxLagSeconds.Set(lag)
		return nil
	})
	if err != nil && ctx.Err() == nil {
		d.logger.WarnContext(ctx, "outbox lag not updated", "error", err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
