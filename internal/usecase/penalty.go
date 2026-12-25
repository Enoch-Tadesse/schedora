package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Settlement of penalties once they can no longer be disputed (TSP §5.8,
// S10-T06), run by the worker.

// DuePenalty names a booking whose penalty may be final.
type DuePenalty struct {
	BookingID string
	accountID string
	appliedAt time.Time
}

// DuePenalties lists up to limit penalties that may be final at now, oldest
// first, starting after the given one.
func DuePenalties(ctx context.Context, tx pgx.Tx, after DuePenalty, limit int32, now time.Time) ([]DuePenalty, error) {
	rows, err := repository.Queries(tx).ListDuePenalties(ctx, sqlcgen.ListDuePenaltiesParams{
		AppliedBefore: repository.Timestamptz(now.Add(-booking.PenaltyWindow)),
		AfterApplied:  repository.Timestamptz(after.appliedAt), AfterID: after.BookingID, RowLimit: limit,
	})
	if err != nil {
		return nil, fmt.Errorf("list due penalties: %w", err)
	}
	out := make([]DuePenalty, len(rows))
	for i, r := range rows {
		out[i] = DuePenalty{BookingID: r.ID, accountID: r.BookingAccountID.String, appliedAt: r.PenaltyAppliedAt.Time}
	}
	return out, nil
}

// SettlePenalty makes one penalty final: the strike counts, a deposit marked
// for forfeiture is kept by the business, and an account with too many strikes
// goes under review. It reports whether anything changed; settling twice
// changes nothing. The customer's lock comes first, so that a dispute or
// another settlement of the same customer is seen.
func SettlePenalty(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, p DuePenalty, blockThreshold int, now time.Time) (bool, error) {
	q := repository.Queries(tx)
	if p.accountID != "" {
		if err := q.LockCustomer(ctx, p.accountID); err != nil {
			return false, err
		}
	}
	r, err := q.LockPenalty(ctx, p.BookingID)
	if err != nil {
		return false, fmt.Errorf("lock penalty of %s: %w", p.BookingID, err)
	}
	if !r.PenaltyAppliedAt.Valid {
		return false, nil
	}
	dispute := booking.NotDisputed
	switch {
	case r.DisputeStatus == "open":
		dispute = booking.DisputePends
	case r.DisputeOutcome == booking.OutcomeUpheld:
		dispute = booking.DisputeUpheld
	case r.DisputeStatus != "":
		dispute = booking.DisputeWon
	}
	final := booking.SettlePenalty(booking.PenaltyFacts{
		Status: booking.Status(r.Status), PaymentStatus: r.PaymentStatus, AppliedAt: r.PenaltyAppliedAt.Time,
		StrikePending: r.PendingStrikeID != "", Dispute: dispute, ReportOpen: r.ReportOpen,
	}, now)
	if final == (booking.Settlement{}) {
		return false, nil
	}

	at := repository.Timestamptz(now)
	version := r.Version
	after := map[string]any{}
	if final.ActivateStrike {
		if err := q.ActivateStrike(ctx, sqlcgen.ActivateStrikeParams{ID: r.PendingStrikeID, Now: at}); err != nil {
			return false, fmt.Errorf("activate strike: %w", err)
		}
		after["strike"] = "active"
		if _, err := q.ReviewStrikingCustomer(ctx, sqlcgen.ReviewStrikingCustomerParams{
			UserID: r.BookingAccountID.String, Threshold: int32(blockThreshold), Now: at, // #nosec G115 -- a small setting
		}); err != nil {
			return false, fmt.Errorf("review account: %w", err)
		}
	}
	if final.Forfeit {
		var snap booking.Snapshot
		if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
			return false, fmt.Errorf("decode snapshot of %s: %w", r.ID, err)
		}
		if err := q.ForfeitDeposit(ctx, sqlcgen.ForfeitDepositParams{ID: r.ID, Now: at}); err != nil {
			return false, fmt.Errorf("forfeit deposit: %w", err)
		}
		if err := q.InsertLedgerEntry(ctx, sqlcgen.InsertLedgerEntryParams{
			ID: id.New(id.LedgerEntry), ProviderID: r.ProviderID, BookingID: r.ID, EntryType: booking.EntryForfeited,
			AmountMinor: snap.DepositMinor, Currency: snap.Currency, Now: at,
		}); err != nil {
			return false, err
		}
		after["payment_status"] = booking.PaymentForfeited
		version++
	}
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: r.ID, providerID: r.ProviderID, actorRole: string(booking.ActorSystem), action: "penalty_settled", after: after,
	}, now); err != nil {
		return false, err
	}
	return true, emitBooking(ctx, tx, w, EventBookingPenaltySettled, r.ID, r.ProviderID, booking.Status(r.Status), version)
}

// ExpireStrikes ends strikes past their 12 months (TSP Appendix A, daily).
func ExpireStrikes(ctx context.Context, tx pgx.Tx, now time.Time) (int, error) {
	n, err := repository.Queries(tx).ExpireStrikes(ctx, repository.Timestamptz(now))
	if err != nil {
		return 0, fmt.Errorf("expire strikes: %w", err)
	}
	return int(n), nil
}
