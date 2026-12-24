package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

// CacheBumper is implemented by *availcache.Cache.
type CacheBumper interface {
	Bump(ctx context.Context, staffIDs []string) error
}

// CacheBumpHandler increments staffver:{staff_id} for every staff member in a
// cache.bump event (S05-T07). A Redis error fails the event, which the
// dispatcher retries with backoff.
func CacheBumpHandler(cache CacheBumper) OutboxHandler {
	return func(ctx context.Context, _ pgx.Tx, ev repository.OutboxEvent) error {
		var p usecase.CacheBumpPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return fmt.Errorf("decode cache.bump payload: %w", err)
		}
		return cache.Bump(ctx, p.StaffIDs)
	}
}

// NextOpenSlotsHandler recomputes next_open_slots for the services in a
// next_open_slots.refresh event inside the dispatcher's transaction (S05-T08).
func NextOpenSlotsHandler(c clock.Clock) OutboxHandler {
	return func(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error {
		var p usecase.NextOpenSlotsRefreshPayload
		if err := json.Unmarshal(ev.Payload, &p); err != nil {
			return fmt.Errorf("decode next_open_slots.refresh payload: %w", err)
		}
		return usecase.RefreshNextOpenSlots(ctx, tx, p.ProviderID, p.ServiceIDs, c.Now())
	}
}

// RegisterAvailabilityHandlers registers the two availability event handlers.
func RegisterAvailabilityHandlers(d *OutboxDispatcher, cache CacheBumper, c clock.Clock) {
	d.Register(usecase.EventCacheBump, CacheBumpHandler(cache))
	d.Register(usecase.EventNextOpenSlotsRefresh, NextOpenSlotsHandler(c))
}

// RegisterBookingHandlers accepts booking events. Nothing consumes them until
// notifications (S12); without a handler the dispatcher would retry each one
// and then report it as failed.
func RegisterBookingHandlers(d *OutboxDispatcher) {
	accept := func(context.Context, pgx.Tx, repository.OutboxEvent) error { return nil }
	for _, event := range []string{
		usecase.EventBookingCreated, usecase.EventBookingApproved, usecase.EventBookingDeclined,
		usecase.EventBookingExpired, usecase.EventBookingCancelled,
	} {
		d.Register(event, accept)
	}
}

// NextOpenSlotSweep recomputes next_open_slots for every bookable (provider,
// service) pair (TSP Appendix A, hourly). Each provider commits on its own,
// so one failing provider does not hold back the rest.
type NextOpenSlotSweep struct {
	db     *repository.DB
	logger *slog.Logger
}

// NewNextOpenSlotSweep returns the sweep job.
func NewNextOpenSlotSweep(db *repository.DB, logger *slog.Logger) *NextOpenSlotSweep {
	return &NextOpenSlotSweep{db: db, logger: logger}
}

// RunOnce sweeps every provider and returns how many providers it refreshed.
func (j *NextOpenSlotSweep) RunOnce(ctx context.Context) (int, error) {
	scope := repository.Scope{Kind: repository.ScopeWorker}
	var providers []string
	err := j.db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		if _, err := q.DeleteNextOpenSlotsForDeletedServices(ctx); err != nil {
			return err
		}
		pairs, err := q.ListSlotSweepPairs(ctx)
		if err != nil {
			return err
		}
		providers = providers[:0]
		for _, p := range pairs {
			if len(providers) == 0 || providers[len(providers)-1] != p.ProviderID {
				providers = append(providers, p.ProviderID)
			}
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("list slot sweep pairs: %w", err)
	}
	done := 0
	var firstErr error
	for _, pid := range providers {
		err := j.db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
			return usecase.RefreshNextOpenSlots(ctx, tx, pid, nil, j.db.Clock().Now())
		})
		if err != nil {
			if ctx.Err() != nil {
				return done, ctx.Err()
			}
			j.logger.ErrorContext(ctx, "next open slot sweep failed for provider", "provider_id", pid, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		done++
	}
	return done, firstErr
}

// Every runs fn now and then every interval until ctx is cancelled, logging
// failures. It is the scheduler for periodic jobs (TSP Appendix A).
func Every(ctx context.Context, interval time.Duration, name string, logger *slog.Logger, fn func(ctx context.Context) error) {
	for {
		if err := fn(ctx); err != nil && ctx.Err() == nil {
			logger.ErrorContext(ctx, "scheduled job failed", "job", name, "error", err)
		}
		t := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}
