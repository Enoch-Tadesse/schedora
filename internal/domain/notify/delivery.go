package notify

import "time"

const (
	// MaxAttempts is the first try and five retries (FR-066).
	MaxAttempts = 6
	// DefaultTTL is how long a push service keeps a message for a device that
	// is offline.
	DefaultTTL = 24 * time.Hour
	// ReceiptWindow is how long a device has to confirm a reminder.
	ReceiptWindow = 30 * time.Minute
	// ReceiptLifetime is how long a receipt token works.
	ReceiptLifetime = 48 * time.Hour
	// ActionLifetime is how long Approve and Decline work after the push.
	ActionLifetime = 15 * time.Minute
)

var backoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// Outcome is what one push attempt led to.
type Outcome string

// Outcomes, as push_attempts stores them.
const (
	Accepted Outcome = "accepted"
	Retry    Outcome = "retry"
	Gone     Outcome = "gone"
	Failed   Outcome = "failed"
)

// Overtaken is a delivery that was never tried, because newer news about the
// booking had made it pointless.
const Overtaken Outcome = "overtaken"

// Classify reads the push service's answer to attempt number n; status 0
// means that no answer came. For Retry it also returns how long to wait.
func Classify(status, n int) (Outcome, time.Duration) {
	switch {
	case status >= 200 && status < 300:
		return Accepted, 0
	case status == 404 || status == 410:
		return Gone, 0
	case status == 0 || status == 408 || status == 429 || status >= 500:
		if n >= MaxAttempts {
			return Failed, 0
		}
		return Retry, backoff[n-1]
	}
	// Any other answer is about the request itself: the same one fails again.
	return Failed, 0
}

// TTL is how long a push stays useful: a reminder until its appointment
// starts, anything else for a day.
func TTL(t Type, start, now time.Time) time.Duration {
	if t.IsReminder() {
		return max(start.Sub(now), 0)
	}
	return DefaultTTL
}
