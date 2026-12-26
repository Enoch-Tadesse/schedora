package booking

import (
	"testing"
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

func TestCheckReschedule(t *testing.T) {
	start := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	cutoff := start.Add(-24 * time.Hour)
	policy := SnapshotPolicy{CancellationCutoffHours: 24, RescheduleLimit: 2}
	cases := map[string]struct {
		used   int
		policy SnapshotPolicy
		now    time.Time
		want   RescheduleRefusal
	}{
		"in time":                    {0, policy, cutoff.Add(-time.Hour), RescheduleAllowed},
		"last one left":              {1, policy, cutoff.Add(-time.Hour), RescheduleAllowed},
		"limit reached":              {2, policy, cutoff.Add(-time.Hour), RescheduleLimitReached},
		"exactly at the cutoff":      {0, policy, cutoff, RescheduleAllowed},
		"just after the cutoff":      {0, policy, cutoff.Add(time.Nanosecond), RescheduleCutoffPassed},
		"limit comes first":          {2, policy, start, RescheduleLimitReached},
		"policy without reschedules": {0, SnapshotPolicy{CancellationCutoffHours: 24}, cutoff.Add(-time.Hour), RescheduleLimitReached},
		"no cutoff":                  {0, SnapshotPolicy{RescheduleLimit: 1}, start, RescheduleAllowed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := CheckReschedule(start, c.used, c.policy, c.now); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestCanReschedule_OnlyConfirmedBeforeTheStart(t *testing.T) {
	start := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	before := start.Add(-time.Minute)
	for _, s := range []Status{Pending, Completed, NoShow, ProviderNoShow, Declined, Cancelled, Expired} {
		if CanReschedule(s, ActorOwner, start, before) {
			t.Errorf("%s can be rescheduled", s)
		}
	}
	for _, a := range []Actor{ActorCustomer, ActorOwner, ActorReceptionist} {
		if !CanReschedule(Confirmed, a, start, before) {
			t.Errorf("%s cannot reschedule", a)
		}
		if CanReschedule(Confirmed, a, start, start) {
			t.Errorf("%s can reschedule at the start", a)
		}
	}
}

func TestLinkConsequence_StrikeNeedsAnAccount(t *testing.T) {
	if got := LinkConsequence(provider.ConsequenceStrike, false); got != provider.ConsequenceNone {
		t.Errorf("walk-in: got %q", got)
	}
	if got := LinkConsequence(provider.ConsequenceStrike, true); got != provider.ConsequenceStrike {
		t.Errorf("account: got %q", got)
	}
	if got := LinkConsequence(provider.ConsequenceDepositForfeited, false); got != provider.ConsequenceDepositForfeited {
		t.Errorf("deposit: got %q", got)
	}
}
