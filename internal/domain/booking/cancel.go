package booking

import (
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

// PenaltyWindow is how long a penalty can be disputed before it settles.
const PenaltyWindow = 48 * time.Hour

// Cancellation is what a customer cancelling now would face (TSP §4.6, §5.5).
type Cancellation struct {
	Late        bool
	Consequence string    // none, deposit_forfeited or strike
	FreeUntil   time.Time // the last instant of free cancellation
	// DepositMinor is the paid deposit: kept by the business when it is
	// forfeited, due back otherwise. Zero when nothing was paid.
	DepositMinor int64
}

// CancelFacts are the parts of a booking a cancellation depends on.
type CancelFacts struct {
	Status          Status
	PaymentStatus   string
	Start           time.Time
	FreeCancelUntil *time.Time
	Policy          SnapshotPolicy
	DepositMinor    int64
}

// PreviewCancellation applies the accepted policy. Cancelling a request is
// always free, and so is cancelling until FreeCancelUntil.
func PreviewCancellation(f CancelFacts, now time.Time) Cancellation {
	c := Cancellation{
		Consequence: provider.ConsequenceNone,
		FreeUntil:   CancellationCutoff(f.Start, f.Policy.CancellationCutoffHours),
	}
	if f.FreeCancelUntil != nil && f.FreeCancelUntil.After(c.FreeUntil) {
		c.FreeUntil = *f.FreeCancelUntil
	}
	paid := f.PaymentStatus == PaymentPaid
	if paid {
		c.DepositMinor = f.DepositMinor
	}
	c.Late = f.Status == Confirmed && now.After(c.FreeUntil)
	if !c.Late {
		return c
	}
	switch f.Policy.LateCancelConsequence {
	case provider.ConsequenceStrike:
		c.Consequence = provider.ConsequenceStrike
	case provider.ConsequenceDepositForfeited:
		// Without a paid deposit there is nothing to keep.
		if paid {
			c.Consequence = provider.ConsequenceDepositForfeited
		}
	}
	return c
}

// EndCancelled settles the money of a cancelled booking. A deposit that will
// be forfeited stays paid until the penalty settles.
func EndCancelled(paymentStatus, consequence string) (newStatus, entry string) {
	if consequence == provider.ConsequenceDepositForfeited && paymentStatus == PaymentPaid {
		return paymentStatus, ""
	}
	return EndPending(paymentStatus)
}

// StrikeTimes are when a strike from a penalty at t starts and stops counting.
func StrikeTimes(t time.Time) (activates, expires time.Time) {
	activates = t.Add(PenaltyWindow)
	return activates, activates.AddDate(0, 12, 0)
}

// DepositDeadline is when an approved booking lapses without its deposit. It
// never moves the current deadline earlier.
func DepositDeadline(createdAt, start, current time.Time, depositWindow, approvalCutoff time.Duration) time.Time {
	d := createdAt.Add(depositWindow)
	if latest := start.Add(-approvalCutoff); d.After(latest) {
		d = latest
	}
	if d.Before(current) {
		return current
	}
	return d
}
