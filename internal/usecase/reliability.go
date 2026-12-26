package usecase

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// EventReliabilityChanged asks the worker to compute a business's score again.
// The request that caused it may hold booking and staff rows, after which the
// lock order forbids the provider row.
const EventReliabilityChanged = "provider.reliability_changed"

func emitReliabilityChanged(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, providerID string) error {
	_, err := w.Write(ctx, tx, "provider", providerID, nil, EventReliabilityChanged, map[string]string{"provider_id": providerID})
	return err
}

// RecomputeReliability stores a business's score: 100 minus the weights of its
// events of the last 90 days that were not voided, at least 0 (S15-T04).
func RecomputeReliability(ctx context.Context, tx pgx.Tx, providerID string, now time.Time) error {
	return repository.Queries(tx).RecomputeReliability(ctx, sqlcgen.RecomputeReliabilityParams{
		ProviderID: providerID, Since: repository.Timestamptz(now.Add(-provider.ReliabilityWindow)),
	})
}

// ListOutdatedReliability names the businesses whose score no longer matches
// their events, mostly because events have grown older than 90 days.
func ListOutdatedReliability(ctx context.Context, tx pgx.Tx, now time.Time) ([]string, error) {
	return repository.Queries(tx).ListOutdatedReliability(ctx, repository.Timestamptz(now.Add(-provider.ReliabilityWindow)))
}
