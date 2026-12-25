package booking

import "testing"

func TestOutcomeFits_DependsOnTheKindOfPenalty(t *testing.T) {
	outcomes := []string{OutcomeCompleted, OutcomeProviderNoShow, OutcomeUpheld, OutcomePenaltyRemoved, "forgiven"}
	fits := map[Status]map[string]bool{
		NoShow:    {OutcomeCompleted: true, OutcomeProviderNoShow: true, OutcomeUpheld: true},
		Cancelled: {OutcomeUpheld: true, OutcomePenaltyRemoved: true},
		Completed: {}, Confirmed: {},
	}
	for status, want := range fits {
		for _, outcome := range outcomes {
			if got := OutcomeFits(outcome, status); got != want[outcome] {
				t.Errorf("OutcomeFits(%s, %s) = %v", outcome, status, got)
			}
		}
	}
}

func TestAfterReport(t *testing.T) {
	for _, tt := range []struct {
		decision string
		from     Status
		over     bool
		want     Status
	}{
		{ReportUpheld, Confirmed, false, ProviderNoShow},
		{ReportUpheld, Confirmed, true, ProviderNoShow},
		{ReportUpheld, Completed, true, ProviderNoShow},
		{ReportUpheld, Cancelled, false, Cancelled},
		{ReportRejected, Confirmed, false, Confirmed},
		{ReportRejected, Confirmed, true, Completed},
		{ReportRejected, Completed, true, Completed},
		{ReportRejected, Cancelled, true, Cancelled},
	} {
		if got := AfterReport(tt.decision, tt.from, tt.over); got != tt.want {
			t.Errorf("AfterReport(%s, %s, over %v) = %s, want %s", tt.decision, tt.from, tt.over, got, tt.want)
		}
	}
}
