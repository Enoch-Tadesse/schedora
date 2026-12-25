package http_test

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/id"
)

type outcome struct {
	status int
	code   string
	data   string
}

type bookingAttempt struct {
	who  caller
	key  string
	body map[string]any
}

// race sends every attempt at the same moment and returns their outcomes.
func (h *providerHarness) race(t *testing.T, attempts []bookingAttempt) []outcome {
	t.Helper()
	out := make([]outcome, len(attempts))
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i, a := range attempts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			key := a.key
			if key == "" {
				key = id.NewUUID()
			}
			status, env := h.doKey(t, a.who, http.MethodPost, "/v1/bookings", key, a.body)
			out[i] = outcome{status: status, data: string(env.Data)}
			if env.Error != nil {
				out[i].code = env.Error.Code
			}
		}()
	}
	close(gate)
	wg.Wait()
	return out
}

func tally(outcomes []outcome) map[string]int {
	got := map[string]int{}
	for _, o := range outcomes {
		if o.status == http.StatusCreated {
			got["created"]++
			continue
		}
		got[fmt.Sprintf("%d %s", o.status, o.code)]++
	}
	return got
}

func expectTally(t *testing.T, got, want map[string]int) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("outcomes = %v, want %v", got, want)
	}
}

// expectNoDoubleBooking runs the nightly audit query (S06-AC6).
func (h *providerHarness) expectNoDoubleBooking(t *testing.T) {
	t.Helper()
	if n := h.count(t, `
		SELECT count(*) FROM bookings a JOIN bookings b
		  ON a.id < b.id
		 AND a.status IN ('pending', 'confirmed') AND b.status IN ('pending', 'confirmed')
		 AND ((a.staff_id = b.staff_id AND a.staff_blocked_during && b.staff_blocked_during)
		   OR (a.overlap_key = b.overlap_key AND a.appointment_during && b.appointment_during))`); n != 0 {
		t.Fatalf("%d double bookings", n)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE NOT staff_blocked_during @> appointment_during`); n != 0 {
		t.Fatalf("%d bookings outside their blocked range", n)
	}
}

// AC-014: the product's central claim.
func TestConcurrencyBooking_FiftyCustomersOneSlot(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "fifty")
	attempts := make([]bookingAttempt, 50)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "10:00"), map[string]any{"staff_id": tn.staffID})}
	}
	outcomes := tally(h.race(t, attempts))
	expectTally(t, outcomes, map[string]int{"created": 1, "409 SLOT_UNAVAILABLE": 49})
	rows := h.count(t, `SELECT count(*) FROM bookings`)
	if rows != 1 {
		t.Fatalf("booking rows = %d, want 1", rows)
	}
	h.expectNoDoubleBooking(t)
	t.Logf("50 customers, one slot: %v, booking rows: %d", outcomes, rows)
}

// Requests that wait for a booking which is then abandoned must not deadlock
// on each other: PostgreSQL ends one deadlock per second, and every retry joins
// the queue again until all of them fail.
func TestConcurrencyBooking_WaitingForAnAbandonedBooking(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "abandoned")
	first, att := h.newCustomer(t, "First")
	other := h.mustBook(t, first, bookBody(tn, att, tue(t, "09:00"), nil))
	attempts := make([]bookingAttempt, 8)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "11:00"), nil)}
	}

	ctx := context.Background()
	tx, err := h.ownerPool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE bookings SET appointment_during = tstzrange($2, $3), staff_blocked_during = tstzrange($2, $3) WHERE id = $1`,
		other.ID, tue(t, "11:00"), tue(t, "11:45")); err != nil {
		t.Fatal(err)
	}
	done := make(chan []outcome)
	go func() { done <- h.race(t, attempts) }()
	for deadline := time.Now().Add(30 * time.Second); h.count(t, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`) < len(attempts); {
		if time.Now().After(deadline) {
			t.Fatal("the requests never waited")
		}
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	expectTally(t, tally(<-done), map[string]int{"created": 1, "409 SLOT_UNAVAILABLE": 7})
	if n := h.count(t, `SELECT deadlocks FROM pg_stat_database WHERE datname = current_database()`); n != 0 {
		t.Errorf("deadlocks = %d", n)
	}
	h.expectNoDoubleBooking(t)
}

// addStaff adds eligible staff working Tuesdays and Wednesdays.
func (h *providerHarness) addStaff(t *testing.T, tn tenant, n int) []string {
	t.Helper()
	all := []string{tn.staffID}
	h.addRule(t, tn, tn.staffID, 2, "09:00", "12:00")
	for i := range n {
		var s idOnly
		h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff", map[string]any{"display_name": fmt.Sprintf("Staff %d", i)}, &s)
		h.addRule(t, tn, s.ID, 1, "09:00", "12:00")
		h.addRule(t, tn, s.ID, 2, "09:00", "12:00")
		all = append(all, s.ID)
	}
	h.must(t, tn.owner, http.MethodPut, "/v1/providers/"+tn.providerID+"/services/"+tn.serviceID+"/eligible-staff",
		map[string]any{"staff_ids": all}, nil)
	return all
}

// AC-017: N any-staff requests over K free staff give exactly K bookings with
// distinct staff.
func TestConcurrencyBooking_AnyStaffFillsEveryFreeCalendar(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "any-staff")
	h.addStaff(t, tn, 3)
	attempts := make([]bookingAttempt, 12)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "10:00"), nil)}
	}
	expectTally(t, tally(h.race(t, attempts)), map[string]int{"created": 4, "409 SLOT_UNAVAILABLE": 8})
	if n := h.count(t, `SELECT count(DISTINCT staff_id) FROM bookings`); n != 4 {
		t.Fatalf("distinct staff = %d, want 4", n)
	}
	h.expectNoDoubleBooking(t)
}

// Two days whose rankings run in opposite directions lock the same staff rows
// in opposite orders.
func TestConcurrencyBooking_ReversedCandidateOrders(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "reversed")
	staff := h.addStaff(t, tn, 1)
	wednesday := tue(t, "11:00").AddDate(0, 0, 1)
	for i, busy := range []struct {
		staffID string
		start   time.Time
	}{{staff[0], tue(t, "11:00")}, {staff[1], wednesday}} {
		c, att := h.newCustomer(t, fmt.Sprintf("Early %d", i))
		h.mustBook(t, c, bookBody(tn, att, busy.start, map[string]any{"staff_id": busy.staffID}))
	}
	attempts := make([]bookingAttempt, 20)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "10:00").AddDate(0, 0, i%2), nil)}
	}
	expectTally(t, tally(h.race(t, attempts)), map[string]int{"created": 4, "409 SLOT_UNAVAILABLE": 16})
	h.expectNoDoubleBooking(t)
}

// AC-073: the customer lock makes the pending limit hold under concurrency.
func TestConcurrencyBooking_TenPendingRequestsFromOneCustomer(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	c, att := h.newCustomer(t, "Selam")
	h.exec(t, `UPDATE platform_settings SET value = '50' WHERE key = 'max_bookings_per_day'`)
	attempts := make([]bookingAttempt, 10)
	for i := range attempts {
		tn := h.bookableTenant(t, fmt.Sprintf("pending-%d", i))
		h.exec(t, `UPDATE providers SET booking_mode = 'approval' WHERE id = $1`, tn.providerID)
		h.exec(t, `UPDATE services SET duration_minutes = 15 WHERE id = $1`, tn.serviceID)
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "09:00").Add(time.Duration(i)*15*time.Minute), nil)}
	}
	expectTally(t, tally(h.race(t, attempts)), map[string]int{"created": 3, "422 PENDING_LIMIT_REACHED": 7})
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE status = 'pending'`); n != 3 {
		t.Fatalf("pending bookings = %d, want 3", n)
	}
}

// AC-018: one attendee, two providers, one time.
func TestConcurrencyBooking_SameAttendeeAtTwoProviders(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	one, two := h.bookableTenant(t, "two-one"), h.bookableTenant(t, "two-two")
	c, att := h.newCustomer(t, "Selam")
	got := h.race(t, []bookingAttempt{
		{who: c, body: bookBody(one, att, tue(t, "10:00"), nil)},
		{who: c, body: bookBody(two, att, tue(t, "10:15"), nil)},
	})
	expectTally(t, tally(got), map[string]int{"created": 1, "409 ATTENDEE_OVERLAP": 1})
	h.expectNoDoubleBooking(t)
}

// AC-010: ten copies of one tap are one booking and ten equal answers.
func TestConcurrencyBooking_SameKeyTenTimes(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "same-key")
	c, att := h.newCustomer(t, "Selam")
	attempts := make([]bookingAttempt, 10)
	for i := range attempts {
		attempts[i] = bookingAttempt{who: c, key: "one-tap-only", body: bookBody(tn, att, tue(t, "10:00"), nil)}
	}
	got := h.race(t, attempts)
	expectTally(t, tally(got), map[string]int{"created": 10})
	for i, o := range got {
		if o.data != got[0].data {
			t.Errorf("response %d differs", i)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM bookings`); n != 1 {
		t.Fatalf("bookings = %d, want 1", n)
	}
}

// A lapsed hold is expired once however many requests find it.
func TestConcurrencyBooking_OneLazyExpiry(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "one-expiry")
	h.takeDeposits(t, &tn)
	first, firstAtt := h.newCustomer(t, "First")
	old := h.mustBook(t, first, bookBody(tn, firstAtt, tue(t, "10:00"), nil))
	h.clock.Set(*old.ExpiresAt)
	attempts := make([]bookingAttempt, 10)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		attempts[i] = bookingAttempt{who: c, body: bookBody(tn, att, tue(t, "10:00"), nil)}
	}
	expectTally(t, tally(h.race(t, attempts)), map[string]int{"created": 1, "409 SLOT_UNAVAILABLE": 9})
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'lazy_expired'`, old.ID); n != 1 {
		t.Fatalf("lazy_expired rows = %d, want 1", n)
	}
	h.expectNoDoubleBooking(t)
}
