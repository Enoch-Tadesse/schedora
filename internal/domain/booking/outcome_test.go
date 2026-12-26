package booking

import (
	"testing"
	"time"
)

// S10-AC2, AC-079: at every minute from 60 minutes before the start to 49 hours
// after the end, exactly the documented actions are open.
func TestTimes_EveryMinuteAllowsExactlyTheDocumentedActions(t *testing.T) {
	start := time.Date(2026, 6, 2, 7, 0, 0, 0, time.UTC)
	const length, grace = 45, 15
	end := start.Add(length * time.Minute)
	w := Times{Start: start, End: end, Grace: grace * time.Minute}
	const day = 24 * 60
	for m := -61; m <= length+49*60; m++ {
		now := start.Add(time.Duration(m) * time.Minute)
		tests := []struct {
			action    string
			got, want bool
		}{
			{"arrival", w.ArrivalOpen(now), m >= -60 && m < length},
			{"late outcome", w.LateOutcomeOpen(now), m >= grace && m < length},
			{"no-show", w.NoShowOpen(now), m >= grace && m < length+day},
			{"complete", w.CompleteOpen(now), m >= 0 && m < length+2*day},
			{"auto-complete", w.AutoCompleteDue(now), m >= length+2*day},
			{"report", w.ReportOpen(now), m >= 0 && m < length+day},
		}
		for _, tt := range tests {
			if tt.got != tt.want {
				t.Fatalf("minute %d: %s open = %v, want %v", m, tt.action, tt.got, tt.want)
			}
		}
		if w.AutoCompleteDue(now) && (w.CompleteOpen(now) || w.NoShowOpen(now)) {
			t.Fatalf("minute %d: auto-completion overlaps a manual outcome", m)
		}
		if w.AutoCompleteDue(now) == end.After(AutoCompleteBefore(now)) {
			t.Fatalf("minute %d: AutoCompleteBefore disagrees with AutoCompleteDue", m)
		}
	}
}

func TestCheckNewEnd(t *testing.T) {
	now := time.Date(2026, 6, 2, 7, 20, 30, 0, time.UTC)
	end := time.Date(2026, 6, 2, 7, 45, 0, 0, time.UTC)
	tests := []struct {
		name   string
		newEnd time.Time
		ok     bool
	}{
		{"four and a half minutes left", now.Add(4*time.Minute + 30*time.Second), false},
		{"first whole minute with five left", time.Date(2026, 6, 2, 7, 26, 0, 0, time.UTC), true},
		{"the booked end", end, true},
		{"after the booked end", end.Add(time.Minute), false},
		{"in the past", now.Add(-time.Hour).Truncate(time.Minute), false},
		{"with seconds", end.Add(-time.Second), false},
	}
	for _, tt := range tests {
		if problem := CheckNewEnd(tt.newEnd, end, now); (problem == "") != tt.ok {
			t.Errorf("%s: problem = %q, want ok %v", tt.name, problem, tt.ok)
		}
	}
	exact := end.Add(-20 * time.Minute)
	if problem := CheckNewEnd(exact.Add(5*time.Minute), end, exact); problem != "" {
		t.Errorf("exactly five minutes left: %q", problem)
	}
}

func TestClaimFits(t *testing.T) {
	for claim, want := range map[string]map[Status]bool{
		ClaimAttendedServed:         {NoShow: true},
		ClaimAttendedProviderAbsent: {NoShow: true},
		ClaimPenaltyIncorrect:       {NoShow: true, Cancelled: true},
		"something_else":            {},
	} {
		for _, s := range []Status{Pending, Confirmed, Completed, NoShow, ProviderNoShow, Declined, Cancelled, Expired} {
			if got := ClaimFits(claim, s); got != want[s] {
				t.Errorf("ClaimFits(%s, %s) = %v, want %v", claim, s, got, want[s])
			}
		}
	}
}

func TestSettlePenalty(t *testing.T) {
	applied := time.Date(2026, 6, 2, 8, 0, 0, 0, time.UTC)
	closes := applied.Add(48 * time.Hour)
	before := closes.Add(-time.Nanosecond)
	both := Settlement{ActivateStrike: true, Forfeit: true}
	tests := []struct {
		name string
		f    PenaltyFacts
		now  time.Time
		want Settlement
	}{
		{"still disputable", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentPaid, StrikePending: true}, before, Settlement{}},
		{"window closed", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentPaid, StrikePending: true}, closes, both},
		{"no deposit", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentNotRequired, StrikePending: true}, closes, Settlement{ActivateStrike: true}},
		{"walk-in with a deposit", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentPaid}, closes, Settlement{Forfeit: true}},
		{"walk-in without one", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentWaived}, closes, Settlement{}},
		{"late cancellation that forfeits", PenaltyFacts{Status: Cancelled, PaymentStatus: PaymentPaid}, closes, Settlement{Forfeit: true}},
		{"late cancellation with a strike", PenaltyFacts{Status: Cancelled, PaymentStatus: "refund_due", StrikePending: true}, closes, Settlement{ActivateStrike: true}},
		{"already settled", PenaltyFacts{Status: NoShow, PaymentStatus: "forfeited"}, closes, Settlement{}},
		{"dispute open", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentPaid, StrikePending: true, Dispute: DisputePends}, closes.AddDate(1, 0, 0), Settlement{}},
		{"report open", PenaltyFacts{Status: Cancelled, PaymentStatus: PaymentPaid, StrikePending: true, ReportOpen: true}, closes.AddDate(1, 0, 0), Settlement{}},
		{"dispute upheld early", PenaltyFacts{Status: NoShow, PaymentStatus: PaymentPaid, StrikePending: true, Dispute: DisputeUpheld}, before, both},
		{"dispute won", PenaltyFacts{Status: Cancelled, PaymentStatus: PaymentPaid, StrikePending: true, Dispute: DisputeWon}, closes, Settlement{}},
		{"resolved to completed", PenaltyFacts{Status: Completed, PaymentStatus: PaymentPaid, Dispute: DisputeWon}, closes, Settlement{}},
	}
	for _, tt := range tests {
		tt.f.AppliedAt = applied
		if got := SettlePenalty(tt.f, tt.now); got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}
