package worker

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

// RegisterReliabilityHandler computes a score again after each reliability
// event.
func RegisterReliabilityHandler(d *OutboxDispatcher, c clock.Clock) {
	d.Register(usecase.EventReliabilityChanged, func(ctx context.Context, tx pgx.Tx, ev repository.OutboxEvent) error {
		return usecase.RecomputeReliability(ctx, tx, ev.AggregateID, c.Now())
	})
}

// RecomputeReliability corrects every score that no longer matches its events
// (TSP Appendix A, nightly at 01:00 UTC) and returns how many. Each business
// commits on its own, so bookings wait for one row at most.
func RecomputeReliability(ctx context.Context, db *repository.DB) (int, error) {
	var ids []string
	err := db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) (err error) {
		ids, err = usecase.ListOutdatedReliability(ctx, tx, db.Clock().Now())
		return err
	})
	if err != nil {
		return 0, err
	}
	for i, id := range ids {
		err := db.InTx(ctx, workerScope, func(ctx context.Context, tx pgx.Tx) error {
			return usecase.RecomputeReliability(ctx, tx, id, db.Clock().Now())
		})
		if err != nil {
			return i, err
		}
	}
	return len(ids), nil
}
