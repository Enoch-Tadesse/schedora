// Package booking holds the pure rules of a booking: price and deposit
// computation, the status a new booking starts in, cancellation cutoff,
// snapshots and reminder planning (TSP §5.4, §5.7, §5.9).
package booking

import (
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

// Status is a booking state (TSP §5.5).
type Status string

// Booking states.
const (
	Pending        Status = "pending"
	Confirmed      Status = "confirmed"
	Completed      Status = "completed"
	NoShow         Status = "no_show"
	ProviderNoShow Status = "provider_no_show"
	Declined       Status = "declined"
	Cancelled      Status = "cancelled"
	Expired        Status = "expired"
)

// Payment states of a booking (TSP §3.2 bookings.payment_status).
const (
	PaymentNotRequired = "not_required"
	PaymentAwaiting    = "awaiting"
	PaymentPaid        = "paid"
	PaymentWaived      = "waived"
	PaymentReleased    = "released"
	PaymentForfeited   = "forfeited"
	PaymentRefundDue   = "refund_due"
)

// Ledger entry types (TSP §3.2 ledger_entries.entry_type).
const (
	EntryOwed      = "owed"
	EntryReleased  = "released"
	EntryRefundDue = "refund_due"
	EntryForfeited = "forfeited"
)

// EffectiveStatus is the status to show and count: a pending booking whose
// expires_at has passed is expired even before the expiry job runs.
func EffectiveStatus(s Status, expiresAt *time.Time, now time.Time) Status {
	if s == Pending && expiresAt != nil && !expiresAt.After(now) {
		return Expired
	}
	return s
}

// wholeUnit is 1 dollar in minor units; percentage deposits round to it.
const wholeUnit = 100

// Price is the commercial result of a quote, in minor units.
type Price struct {
	ServiceMinor int64
	OptionsMinor int64
	TotalMinor   int64
	DepositMinor int64
	BalanceMinor int64
}

// ComputePrice adds the options to the service price and applies the policy's
// deposit. A deposit is never more than the total.
func ComputePrice(serviceMinor int64, optionMinor []int64, pol provider.Policy) Price {
	p := Price{ServiceMinor: serviceMinor}
	for _, m := range optionMinor {
		p.OptionsMinor += m
	}
	p.TotalMinor = p.ServiceMinor + p.OptionsMinor
	p.DepositMinor = min(depositFor(pol, p.TotalMinor), p.TotalMinor)
	p.BalanceMinor = p.TotalMinor - p.DepositMinor
	return p
}

// depositFor returns the fixed amount, or the percentage of total (basis
// points) rounded half up to the whole dollar.
func depositFor(pol provider.Policy, total int64) int64 {
	switch pol.DepositType {
	case provider.DepositFixed:
		return pol.DepositValue
	case provider.DepositPercent:
		// total*bp/10000 is the exact deposit; rounding to 100 minor units in
		// one step avoids rounding twice.
		const unit = 10000 * wholeUnit
		return (total*pol.DepositValue + unit/2) / unit * wholeUnit
	default:
		return 0
	}
}

// Terms decide how a customer booking starts.
type Terms struct {
	ApprovalMode    bool
	DepositRequired bool
	ResponseWindow  time.Duration
	DepositWindow   time.Duration
}

// Hold is how long a new booking may stay pending: the shorter of the windows
// that apply. Zero means it is confirmed at once.
func (t Terms) Hold() time.Duration {
	switch {
	case t.ApprovalMode && t.DepositRequired:
		return min(t.ResponseWindow, t.DepositWindow)
	case t.ApprovalMode:
		return t.ResponseWindow
	case t.DepositRequired:
		return t.DepositWindow
	default:
		return 0
	}
}

// InitialStatus is confirmed for instant bookings without a deposit and
// pending otherwise (S06-T08).
func (t Terms) InitialStatus() Status {
	if t.Hold() > 0 {
		return Pending
	}
	return Confirmed
}

// CancellationCutoff is the last instant of free cancellation.
func CancellationCutoff(start time.Time, cutoffHours int) time.Time {
	return start.Add(-time.Duration(cutoffHours) * time.Hour)
}

// EndPending returns how money settles when a pending booking ends as
// declined, expired or cancelled: an unpaid deposit is released and a paid one
// is due back (TSP §5.5). entry is the ledger entry to write, empty for none.
func EndPending(paymentStatus string) (newStatus, entry string) {
	switch paymentStatus {
	case PaymentAwaiting:
		return PaymentReleased, EntryReleased
	case PaymentPaid:
		return PaymentRefundDue, EntryRefundDue
	default:
		return paymentStatus, ""
	}
}
