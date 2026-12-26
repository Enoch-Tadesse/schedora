package booking

import "time"

// Front desk rules (TSP §4.17, §5.2).
const (
	// MaxOverrideReasonLength matches bookings.override_reason.
	MaxOverrideReasonLength = 300
	// maxDeskAdvance bounds typing mistakes: the desk may book beyond the
	// business's maximum advance, but not years ahead.
	maxDeskAdvance = 366 * 24 * time.Hour

	// ClaimCodeTTL is how long a claim code works.
	ClaimCodeTTL = 10 * time.Minute
	// MaxClaimMisses wrong codes within ClaimCodeTTL block an account's next
	// attempts, the right code included.
	MaxClaimMisses = 5
)

// CheckDeskTime returns what is wrong with a time the desk chose, or "". The
// desk may record someone who is already in the chair, but not an appointment
// that is over.
func CheckDeskTime(start, end, now time.Time) string {
	switch {
	case !end.After(now):
		return "must not be in the past"
	case start.Sub(now) > maxDeskAdvance:
		return "must be within a year"
	default:
		return ""
	}
}
