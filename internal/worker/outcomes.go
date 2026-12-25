package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

const (
	completionBatch = 100
	penaltyBatch    = 100
)

var workerScope = repository.Scope{Kind: repository.ScopeWorker}

// AutoCompletion completes confirmed bookings 48 hours after their end (TSP
// Appendix A, every 15 minutes).
type AutoCompletion struct {
	db     *repository.DB
	outbox *repository.OutboxWriter
}

// NewAutoCompletion returns the job.
func NewAutoCompletion(db *repository.DB) *AutoCompletion {
	return &AutoCompletion{db: db, outbox: repository.NewOutboxWriter(db.Clock())}
}

// RunOnce completes every booking that is due, a batch per transaction, and
// returns how many.
func (j *AutoCompletion) RunOnce(ctx context.Context) (int, error) {
	total := 0
	for {
		n := 0
		err := j.db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
			n, err = usecase.CompleteFinishedBookings(ctx, tx, j.outbox, completionBatch, j.db.Clock().Now())
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < completionBatch {
			return total, nil
		}
	}
}

// PenaltySettlement makes penalties final when their dispute window has closed
// (TSP Appendix A, every 15 minutes).
type PenaltySettlement struct {
	db       *repository.DB
	outbox   *repository.OutboxWriter
	settings usecase.SettingsGetter
	logger   *slog.Logger
}

// NewPenaltySettlement returns the job.
func NewPenaltySettlement(db *repository.DB, settings usecase.SettingsGetter, logger *slog.Logger) *PenaltySettlement {
	return &PenaltySettlement{db: db, outbox: repository.NewOutboxWriter(db.Clock()), settings: settings, logger: logger}
}

// RunOnce settles every penalty that is due and returns how many. Each one
// commits on its own, so one that fails does not hold back the rest.
func (j *PenaltySettlement) RunOnce(ctx context.Context) (int, error) {
	limits, err := j.settings.Get(ctx)
	if err != nil {
		return 0, err
	}
	total := 0
	var failed error
	var last usecase.DuePenalty
	for {
		var due []usecase.DuePenalty
		err := j.db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
			due, err = usecase.DuePenalties(ctx, tx, last, penaltyBatch, j.db.Clock().Now())
			return err
		})
		if err != nil {
			return total, errors.Join(failed, err)
		}
		for _, p := range due {
			last = p
			settled := false
			err := j.db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
				settled, err = usecase.SettlePenalty(ctx, tx, j.outbox, p, limits.StrikeBlockThreshold, j.db.Clock().Now())
				return err
			})
			switch {
			case ctx.Err() != nil:
				return total, ctx.Err()
			case err != nil:
				j.logger.ErrorContext(ctx, "penalty not settled", "booking_id", p.BookingID, "error", err)
				failed = errors.Join(failed, fmt.Errorf("settle %s: %w", p.BookingID, err))
			case settled:
				total++
			}
		}
		if len(due) < penaltyBatch {
			return total, failed
		}
	}
}

// ExpireStrikes ends strikes past their 12 months and returns how many.
func ExpireStrikes(ctx context.Context, db *repository.DB) (int, error) {
	n := 0
	err := db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
		n, err = usecase.ExpireStrikes(ctx, tx, db.Clock().Now())
		return err
	})
	return n, err
}

// Daily runs fn now, which makes up for a run missed while the worker was
// down, and then every day at the given time after midnight UTC.
func Daily(ctx context.Context, c clock.Clock, at time.Duration, name string, logger *slog.Logger, fn func(ctx context.Context) error) {
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			logger.ErrorContext(ctx, "scheduled job failed", "job", name, "error", err)
		}
		now := c.Now()
		t := time.NewTimer(nextDaily(now, at).Sub(now))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// nextDaily is the first instant after now that is at past midnight UTC.
func nextDaily(now time.Time, at time.Duration) time.Time {
	next := now.UTC().Truncate(24 * time.Hour).Add(at)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}
