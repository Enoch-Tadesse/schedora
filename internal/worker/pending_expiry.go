package worker

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

const expiryBatch = 100

// PendingExpiry moves pending bookings past expires_at to expired (TSP
// Appendix A, every minute).
type PendingExpiry struct {
	db     *repository.DB
	outbox *repository.OutboxWriter
}

// NewPendingExpiry returns the expiry job.
func NewPendingExpiry(db *repository.DB) *PendingExpiry {
	return &PendingExpiry{db: db, outbox: repository.NewOutboxWriter(db.Clock())}
}

// RunOnce expires every overdue booking, a batch per transaction, and returns
// how many it moved.
func (j *PendingExpiry) RunOnce(ctx context.Context) (int, error) {
	total := 0
	for {
		n := 0
		err := j.db.InTx(ctx, repository.Scope{Kind: repository.ScopeWorker}, func(ctx context.Context, tx pgx.Tx) (err error) {
			n, err = usecase.ExpireOverdueBookings(ctx, tx, j.outbox, expiryBatch, j.db.Clock().Now())
			return err
		})
		if err != nil {
			return total, err
		}
		total += n
		if n < expiryBatch {
			return total, nil
		}
	}
}
