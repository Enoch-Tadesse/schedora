package booking

import (
	"testing"
	"time"

	"github.com/schedora/schedora/internal/domain/provider"
)

// Every from-to pair for every actor, allowed or refused (TSP §5.5).
func TestCanMove_AllowsOnlyTheSpecTable(t *testing.T) {
	statuses := []Status{Pending, Confirmed, Completed, NoShow, ProviderNoShow, Declined, Cancelled, Expired}
	actors := []Actor{ActorCustomer, ActorOwner, ActorReceptionist, ActorStaff, ActorAdmin, ActorSystem}
	allowed := map[Status]map[Status]string{ // initials of the actors above, S for system
		Pending:   {Confirmed: "or", Declined: "or", Expired: "S", Cancelled: "c"},
		Confirmed: {Confirmed: "cors", Completed: "orsSa", NoShow: "ors", ProviderNoShow: "a", Cancelled: "cora"},
		NoShow:    {Completed: "a", ProviderNoShow: "a"},
		Completed: {ProviderNoShow: "a"},
	}
	initial := map[Actor]rune{
		ActorCustomer: 'c', ActorOwner: 'o', ActorReceptionist: 'r', ActorStaff: 's', ActorAdmin: 'a', ActorSystem: 'S',
	}
	for _, from := range statuses {
		for _, to := range statuses {
			for _, actor := range actors {
				want := false
				for _, c := range allowed[from][to] {
					want = want || c == initial[actor]
				}
				if got := CanMove(from, to, actor); got != want {
					t.Errorf("CanMove(%s, %s, %s) = %v, want %v", from, to, actor, got, want)
				}
			}
		}
	}
}

func TestTimes_WindowBoundaries(t *testing.T) {
	start := time.Date(2026, 6, 2, 7, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	w := Times{Start: start, End: end, Grace: 15 * time.Minute}
	customer := func(now time.Time) bool { return w.CancelOpen(ActorCustomer, now) }
	desk := func(now time.Time) bool { return w.CancelOpen(ActorOwner, now) }
	tests := []struct {
		name        string
		open        func(time.Time) bool
		first, last time.Time // last is the first closed instant
	}{
		{"arrival", w.ArrivalOpen, start.Add(-time.Hour), end},
		{"late outcome", w.LateOutcomeOpen, start.Add(15 * time.Minute), end},
		{"no-show", w.NoShowOpen, start.Add(15 * time.Minute), end.Add(24 * time.Hour)},
		{"complete", w.CompleteOpen, start, end.Add(48 * time.Hour)},
		{"customer cancel", customer, time.Time{}, end},
		{"business cancel", desk, time.Time{}, start},
	}
	for _, tt := range tests {
		if !tt.first.IsZero() && (tt.open(tt.first.Add(-time.Nanosecond)) || !tt.open(tt.first)) {
			t.Errorf("%s does not open exactly at %v", tt.name, tt.first)
		}
		if !tt.open(tt.last.Add(-time.Nanosecond)) || tt.open(tt.last) {
			t.Errorf("%s does not close exactly at %v", tt.name, tt.last)
		}
	}
}

func TestAwaitingApproval(t *testing.T) {
	tests := []struct {
		name               string
		status             Status
		required, approved bool
		payment            string
		want               bool
	}{
		{"request", Pending, true, false, PaymentNotRequired, true},
		{"request with a deposit", Pending, true, false, PaymentAwaiting, true},
		{"approved, deposit owed", Pending, true, true, PaymentAwaiting, false},
		{"instant booking, deposit owed", Pending, false, false, PaymentAwaiting, false},
		{"deposit paid first", Pending, true, false, PaymentPaid, true},
		{"confirmed", Confirmed, true, true, PaymentNotRequired, false},
		{"expired", Expired, true, false, PaymentNotRequired, false},
	}
	for _, tt := range tests {
		if got := AwaitingApproval(tt.status, tt.required, tt.approved, tt.payment); got != tt.want {
			t.Errorf("%s = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestPreviewCancellation(t *testing.T) {
	start := time.Date(2026, 6, 10, 7, 0, 0, 0, time.UTC)
	cutoff := start.Add(-24 * time.Hour)
	later := cutoff.Add(12 * time.Hour)
	earlier := cutoff.Add(-time.Hour)
	const strike, forfeit, none = provider.ConsequenceStrike, provider.ConsequenceDepositForfeited, provider.ConsequenceNone
	tests := []struct {
		name        string
		status      Status
		consequence string
		payment     string
		free        *time.Time
		now         time.Time
		want        Cancellation
	}{
		{"exactly at the cutoff is on time", Confirmed, strike, PaymentNotRequired, nil, cutoff, Cancellation{false, none, cutoff, 0}},
		{"just after the cutoff is late", Confirmed, strike, PaymentNotRequired, nil, cutoff.Add(1), Cancellation{true, strike, cutoff, 0}},
		{"a request is never late", Pending, strike, PaymentNotRequired, nil, start.Add(-1), Cancellation{false, none, cutoff, 0}},
		{"a paid request is due back", Pending, forfeit, PaymentPaid, nil, start.Add(-1), Cancellation{false, none, cutoff, 5000}},
		{"late with a paid deposit", Confirmed, forfeit, PaymentPaid, nil, later, Cancellation{true, forfeit, cutoff, 5000}},
		{"late with a waived deposit", Confirmed, forfeit, PaymentWaived, nil, later, Cancellation{true, none, cutoff, 0}},
		{"late without a consequence", Confirmed, none, PaymentNotRequired, nil, later, Cancellation{true, none, cutoff, 0}},
		{"free until the extended time", Confirmed, strike, PaymentNotRequired, &later, later, Cancellation{false, none, later, 0}},
		{"late after the extended time", Confirmed, strike, PaymentNotRequired, &later, later.Add(1), Cancellation{true, strike, later, 0}},
		{"an earlier extension changes nothing", Confirmed, strike, PaymentNotRequired, &earlier, cutoff, Cancellation{false, none, cutoff, 0}},
	}
	for _, tt := range tests {
		got := PreviewCancellation(CancelFacts{
			Status: tt.status, PaymentStatus: tt.payment, Start: start, FreeCancelUntil: tt.free, DepositMinor: 5000,
			Policy: SnapshotPolicy{CancellationCutoffHours: 24, LateCancelConsequence: tt.consequence},
		}, tt.now)
		if got != tt.want {
			t.Errorf("%s = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestEndCancelled_KeepsOnlyAForfeitedDeposit(t *testing.T) {
	tests := []struct{ payment, consequence, status, entry string }{
		{PaymentPaid, provider.ConsequenceDepositForfeited, PaymentPaid, ""},
		{PaymentPaid, provider.ConsequenceStrike, PaymentRefundDue, EntryRefundDue},
		{PaymentPaid, provider.ConsequenceNone, PaymentRefundDue, EntryRefundDue},
		{PaymentAwaiting, provider.ConsequenceNone, PaymentReleased, EntryReleased},
		{PaymentNotRequired, provider.ConsequenceStrike, PaymentNotRequired, ""},
	}
	for _, tt := range tests {
		if s, e := EndCancelled(tt.payment, tt.consequence); s != tt.status || e != tt.entry {
			t.Errorf("EndCancelled(%s, %s) = %s, %q", tt.payment, tt.consequence, s, e)
		}
	}
}

func TestDepositDeadline(t *testing.T) {
	created := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	start := created.Add(10 * time.Hour)
	current := created.Add(time.Hour)
	tests := []struct {
		name           string
		window, cutoff time.Duration
		want           time.Time
	}{
		{"window after booking", 4 * time.Hour, time.Hour, created.Add(4 * time.Hour)},
		{"capped by the cutoff", 24 * time.Hour, time.Hour, start.Add(-time.Hour)},
		{"never earlier than now set", 30 * time.Minute, time.Hour, current},
	}
	for _, tt := range tests {
		if got := DepositDeadline(created, start, current, tt.window, tt.cutoff); !got.Equal(tt.want) {
			t.Errorf("%s = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestStrikeTimes_ActiveAfterTheDisputeWindowForAYear(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	activates, expires := StrikeTimes(at)
	if !activates.Equal(at.Add(48*time.Hour)) || !expires.Equal(time.Date(2027, 6, 3, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("strike runs %v to %v", activates, expires)
	}
}
