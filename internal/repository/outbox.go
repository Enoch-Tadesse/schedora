package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// OutboxEvent is a side effect recorded in the same transaction as the change
// that causes it (TSP §5.9). Payload must not contain secrets.
type OutboxEvent struct {
	ID               string
	AggregateType    string
	AggregateID      string
	AggregateVersion *int32
	EventType        string
	Payload          json.RawMessage
	Attempts         int
}

// OutboxWriter appends events inside a caller's transaction.
type OutboxWriter struct {
	clock clock.Clock
}

// NewOutboxWriter returns a writer.
func NewOutboxWriter(c clock.Clock) *OutboxWriter { return &OutboxWriter{clock: c} }

// Write inserts an event in tx and returns its ID. payload is JSON-encoded.
func (w *OutboxWriter) Write(ctx context.Context, tx pgx.Tx, aggregateType, aggregateID string,
	aggregateVersion *int32, eventType string, payload any,
) (string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode outbox payload: %w", err)
	}
	evtID := id.New(id.OutboxEvent)
	version := pgtype.Int4{}
	if aggregateVersion != nil {
		version = pgtype.Int4{Int32: *aggregateVersion, Valid: true}
	}
	if err := sqlcgen.New(tx).InsertOutboxEvent(ctx, sqlcgen.InsertOutboxEventParams{
		ID:               evtID,
		AggregateType:    aggregateType,
		AggregateID:      aggregateID,
		AggregateVersion: version,
		EventType:        eventType,
		Payload:          body,
		Now:              timestamptz(w.clock.Now()),
	}); err != nil {
		return "", fmt.Errorf("insert outbox event: %w", err)
	}
	return evtID, nil
}

// OutboxQueue is the worker's side of the outbox.
type OutboxQueue struct{}

// Claim locks up to limit due pending events with FOR UPDATE SKIP LOCKED, so
// concurrent workers never receive the same event.
func (OutboxQueue) Claim(ctx context.Context, tx pgx.Tx, now time.Time, limit int) ([]OutboxEvent, error) {
	rows, err := sqlcgen.New(tx).ClaimOutboxEvents(ctx, sqlcgen.ClaimOutboxEventsParams{
		Now: timestamptz(now), BatchSize: int32(limit), // #nosec G115 -- batch size is small
	})
	if err != nil {
		return nil, fmt.Errorf("claim outbox events: %w", err)
	}
	out := make([]OutboxEvent, len(rows))
	for i, r := range rows {
		out[i] = OutboxEvent{
			ID: r.ID, AggregateType: r.AggregateType, AggregateID: r.AggregateID,
			EventType: r.EventType, Payload: r.Payload, Attempts: int(r.Attempts),
		}
		if r.AggregateVersion.Valid {
			v := r.AggregateVersion.Int32
			out[i].AggregateVersion = &v
		}
	}
	return out, nil
}

// MarkProcessed records a successful dispatch.
func (OutboxQueue) MarkProcessed(ctx context.Context, tx pgx.Tx, eventID string, now time.Time) error {
	if err := sqlcgen.New(tx).MarkOutboxProcessed(ctx, sqlcgen.MarkOutboxProcessedParams{
		ID: eventID, Now: timestamptz(now),
	}); err != nil {
		return fmt.Errorf("mark outbox event processed: %w", err)
	}
	return nil
}

// MarkRetry schedules another attempt.
func (OutboxQueue) MarkRetry(ctx context.Context, tx pgx.Tx, eventID string, next time.Time, lastError string) error {
	if err := sqlcgen.New(tx).MarkOutboxRetry(ctx, sqlcgen.MarkOutboxRetryParams{
		ID: eventID, NextAttemptAt: timestamptz(next), LastError: pgtype.Text{String: lastError, Valid: true},
	}); err != nil {
		return fmt.Errorf("mark outbox event for retry: %w", err)
	}
	return nil
}

// MarkFailed gives up on an event.
func (OutboxQueue) MarkFailed(ctx context.Context, tx pgx.Tx, eventID, lastError string) error {
	if err := sqlcgen.New(tx).MarkOutboxFailed(ctx, sqlcgen.MarkOutboxFailedParams{
		ID: eventID, LastError: pgtype.Text{String: lastError, Valid: true},
	}); err != nil {
		return fmt.Errorf("mark outbox event failed: %w", err)
	}
	return nil
}

// LagSeconds returns the age of the oldest due pending event.
func (OutboxQueue) LagSeconds(ctx context.Context, tx pgx.Tx, now time.Time) (float64, error) {
	lag, err := sqlcgen.New(tx).OutboxLagSeconds(ctx, timestamptz(now))
	if err != nil {
		return 0, fmt.Errorf("outbox lag: %w", err)
	}
	return lag, nil
}

func timestamptz(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}
