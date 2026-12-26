package booking

import (
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

// RescheduleRefusal is why a customer may not move a confirmed booking.
type RescheduleRefusal string

// Reschedule refusals.
const (
	RescheduleAllowed      RescheduleRefusal = ""
	RescheduleLimitReached RescheduleRefusal = "limit_reached"
	RescheduleCutoffPassed RescheduleRefusal = "cutoff_passed"
)

// CheckReschedule applies the accepted policy to a customer's reschedule (TSP
// §4.6). used counts the customer's own earlier ones. Exactly at the cutoff is
// still in time, as for a cancellation.
func CheckReschedule(start time.Time, used int, policy SnapshotPolicy, now time.Time) RescheduleRefusal {
	switch {
	case used >= policy.RescheduleLimit:
		return RescheduleLimitReached
	case now.After(CancellationCutoff(start, policy.CancellationCutoffHours)):
		return RescheduleCutoffPassed
	default:
		return RescheduleAllowed
	}
}

// CanReschedule reports whether actor may move a booking at all: a confirmed
// one that has not started. A pending booking is cancelled and booked again.
func CanReschedule(s Status, actor Actor, start, now time.Time) bool {
	return s == Confirmed && CanMove(s, Confirmed, actor) && now.Before(start)
}

// LinkConsequence is what a late cancellation costs the holder of a manage
// link. Without a customer account nobody can receive the strike.
func LinkConsequence(consequence string, hasAccount bool) string {
	if consequence == provider.ConsequenceStrike && !hasAccount {
		return provider.ConsequenceNone
	}
	return consequence
}
