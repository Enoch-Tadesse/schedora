package booking

// Outcomes an admin gives a dispute (TSP §5.8).
const (
	OutcomeCompleted      = "completed"
	OutcomeProviderNoShow = "provider_no_show"
	OutcomeUpheld         = "upheld_no_show"
	OutcomePenaltyRemoved = "penalty_removed"
)

// OutcomeFits reports whether a dispute about a booking in status s can end
// with outcome. A late cancellation was never an appointment, so its penalty
// is only kept or removed.
func OutcomeFits(outcome string, s Status) bool {
	switch outcome {
	case OutcomeCompleted, OutcomeProviderNoShow:
		return s == NoShow
	case OutcomePenaltyRemoved:
		return s == Cancelled
	case OutcomeUpheld:
		return s == NoShow || s == Cancelled
	}
	return false
}

// Decisions an admin makes about a provider-failure report.
const (
	ReportUpheld   = "upheld"
	ReportRejected = "rejected"
)

// AfterReport is the status of a booking once a report about it is decided. A
// rejected report ends an appointment that is over and leaves any other as it
// is; an upheld one keeps a booking that was cancelled in the meantime.
func AfterReport(decision string, s Status, over bool) Status {
	switch {
	case decision == ReportUpheld && (s == Confirmed || s == Completed):
		return ProviderNoShow
	case decision == ReportRejected && s == Confirmed && over:
		return Completed
	}
	return s
}
