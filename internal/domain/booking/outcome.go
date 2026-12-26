package booking

import "time"

// What happened at the appointment and what follows from it (TSP §5.5, §5.8).

const (
	reportTail = 24 * time.Hour
	// minShortened is the least that must be left of a shortened service.
	minShortened = 5 * time.Minute
)

// ReportOpen is from the start until 24 hours after the end.
func (t Times) ReportOpen(now time.Time) bool { return within(now, t.Start, t.End.Add(reportTail)) }

// AutoCompleteDue is from 48 hours after the end, when CompleteOpen closes.
func (t Times) AutoCompleteDue(now time.Time) bool { return !now.Before(t.End.Add(autoCompleteAfter)) }

// AutoCompleteBefore is the latest end that is due for auto-completion at now.
func AutoCompleteBefore(now time.Time) time.Time { return now.Add(-autoCompleteAfter) }

// CheckNewEnd says what is wrong with the end of a shortened service, or "".
func CheckNewEnd(newEnd, end, now time.Time) string {
	switch {
	case !newEnd.Equal(newEnd.Truncate(time.Minute)):
		return "must be a time on a whole minute"
	case newEnd.Before(now.Add(minShortened)):
		return "must be at least 5 minutes from now"
	case newEnd.After(end):
		return "must not be later than the booked end"
	}
	return ""
}

// Claim types of a dispute.
const (
	ClaimAttendedServed         = "attended_served"
	ClaimAttendedProviderAbsent = "attended_provider_absent"
	ClaimPenaltyIncorrect       = "penalty_incorrect"
)

// ClaimFits reports whether a dispute of a booking in status s can say claim.
// Nobody attended a cancelled booking.
func ClaimFits(claim string, s Status) bool {
	switch claim {
	case ClaimPenaltyIncorrect:
		return s == NoShow || s == Cancelled
	case ClaimAttendedServed, ClaimAttendedProviderAbsent:
		return s == NoShow
	}
	return false
}

// DisputeUntil is when a penalty can no longer be disputed.
func DisputeUntil(penaltyAppliedAt time.Time) time.Time { return penaltyAppliedAt.Add(PenaltyWindow) }

// DisputeOpen reports whether a penalty can still be disputed.
func DisputeOpen(penaltyAppliedAt, now time.Time) bool {
	return now.Before(DisputeUntil(penaltyAppliedAt))
}

// DisputeState is where the dispute of a penalty stands.
type DisputeState string

// Dispute states.
const (
	NotDisputed   DisputeState = ""
	DisputePends  DisputeState = "open"
	DisputeUpheld DisputeState = "upheld" // decided for the business
	DisputeWon    DisputeState = "won"    // decided for the customer
)

// PenaltyFacts are the parts of a booking its settlement depends on.
type PenaltyFacts struct {
	Status        Status
	PaymentStatus string
	AppliedAt     time.Time
	StrikePending bool
	Dispute       DisputeState
	// ReportOpen: the business may be the one that failed.
	ReportOpen bool
}

// Settlement is what becomes final.
type Settlement struct {
	ActivateStrike bool
	Forfeit        bool
}

// SettlePenalty decides which parts of a penalty are final at now: none while
// it can be disputed or a dispute is open, or after the customer won it.
func SettlePenalty(f PenaltyFacts, now time.Time) Settlement {
	if f.Status != NoShow && f.Status != Cancelled || f.ReportOpen {
		return Settlement{}
	}
	switch f.Dispute {
	case DisputePends, DisputeWon:
		return Settlement{}
	case NotDisputed:
		if DisputeOpen(f.AppliedAt, now) {
			return Settlement{}
		}
	}
	// Of the endings with a penalty, only one that forfeits leaves the deposit
	// paid; every other is refunded at once.
	return Settlement{ActivateStrike: f.StrikePending, Forfeit: f.PaymentStatus == PaymentPaid}
}
