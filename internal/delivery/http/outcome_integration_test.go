package http_test

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/worker"
)

type outcomeJSON struct {
	lifecycleJSON
	ArrivedAt    *time.Time `json:"arrived_at"`
	DisputeUntil *time.Time `json:"dispute_until"`
	OpenReport   bool       `json:"open_report"`
	OpenDispute  bool       `json:"open_dispute"`
}

func (h *providerHarness) view(t *testing.T, c caller, bookingID string) outcomeJSON {
	t.Helper()
	var b outcomeJSON
	h.must(t, c, http.MethodGet, "/v1/bookings/"+bookingID, nil, &b)
	return b
}

func version(v int) map[string]any { return map[string]any{"expected_version": v} }

func reasoned(v int, reason string) map[string]any {
	return map[string]any{"expected_version": v, "reason": reason}
}

// missed books an hour at the given time of the coming Tuesday and marks it as
// a no-show a quarter of an hour in.
func (h *providerHarness) missed(t *testing.T, tn tenant, c caller, attendeeID, hhmm string) bookingJSON {
	t.Helper()
	b := h.mustBook(t, c, bookBody(tn, attendeeID, tue(t, hhmm), nil))
	h.clock.Set(b.Appointment.Start.Add(15 * time.Minute))
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "no-show"), reasoned(b.Version, "Did not come"))
	return b
}

func (h *providerHarness) workerDB(t *testing.T, now time.Time) *repository.DB {
	t.Helper()
	return repository.NewDB(h.tdb.PoolAs(t, "schedora_worker"), clock.NewFixed(now), nil)
}

func settlement(db *repository.DB) *worker.PenaltySettlement {
	return worker.NewPenaltySettlement(db, repository.NewSettingsReader(db), slog.New(slog.DiscardHandler))
}

func runJob(t *testing.T, job interface {
	RunOnce(context.Context) (int, error)
}, want int) {
	t.Helper()
	if n, err := job.RunOnce(context.Background()); err != nil || n != want {
		t.Fatalf("job = %d, %v; want %d", n, err, want)
	}
}

// S10-AC2: the edges of every window, through the API. The domain test walks
// every minute.
func TestOutcomes_WindowsThroughTheAPI(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "windows")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	start, end := b.Appointment.Start, b.Appointment.End
	const second = time.Second

	for _, tt := range []struct {
		action      string
		body        map[string]any
		arrived     bool
		opens, ends time.Time // the first and last open instants
	}{
		{"arrival", nil, false, start.Add(-time.Hour), end.Add(-second)},
		{"late-outcome", map[string]any{"outcome": "no_show", "reason": "Too late"}, true, start.Add(15 * time.Minute), end.Add(-second)},
		{"complete", nil, false, start, end.Add(48*time.Hour - second)},
		{"no-show", map[string]any{"reason": "Did not come"}, false, start.Add(15 * time.Minute), end.Add(24*time.Hour - second)},
	} {
		for _, at := range []struct {
			when time.Time
			open bool
		}{{tt.opens.Add(-second), false}, {tt.opens, true}, {tt.ends, true}, {tt.ends.Add(second), false}} {
			h.exec(t, `DELETE FROM strikes`)
			h.exec(t, `UPDATE bookings SET status = 'confirmed', version = 1, arrived_at = NULL, completed_at = NULL, penalty_applied_at = NULL, status_reason = NULL WHERE id = $1`, b.ID)
			if tt.arrived {
				h.exec(t, `UPDATE bookings SET arrived_at = lower(appointment_during) WHERE id = $1`, b.ID)
			}
			h.clock.Set(at.when)
			body := version(1)
			for k, v := range tt.body {
				body[k] = v
			}
			label := fmt.Sprintf("%s at %s", tt.action, at.when.Sub(start))
			status, env := h.write(t, tn.owner, deskPath(tn, b.ID, tt.action), body)
			if at.open {
				if status != http.StatusOK {
					t.Errorf("%s = %d %+v", label, status, env.Error)
				}
				continue
			}
			expectError(t, label, status, env, http.StatusUnprocessableEntity, "WINDOW_CLOSED")
			if got := h.scan1(t, `SELECT status || '/' || version FROM bookings WHERE id = $1`, b.ID); got != "confirmed/1" {
				t.Errorf("%s changed the booking to %s", label, got)
			}
		}
	}
}

func TestArrival_IsRecordedOnceByAnyMember(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "arrival")
	staff, _ := h.addMember(t, tn, "staff")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(-5 * time.Minute))
	path := deskPath(tn, b.ID, "arrival")

	status, env := h.write(t, staff, path, version(7))
	expectError(t, "old version", status, env, http.StatusConflict, "BOOKING_CHANGED")
	h.mustWrite(t, staff, path, version(1))
	status, env = h.write(t, tn.owner, path, version(2))
	expectError(t, "second arrival", status, env, http.StatusConflict, "INVALID_TRANSITION")

	got := h.view(t, c, b.ID)
	if got.Status != "confirmed" || got.Version != 2 || got.ArrivedAt == nil || !got.ArrivedAt.Equal(h.clock.Now()) {
		t.Errorf("booking = %+v", got)
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'arrived' AND actor_role = 'staff' AND actor_user_id = $2`, b.ID, staff.userID); n != 1 {
		t.Errorf("arrival history rows = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = 'booking.arrived' AND aggregate_version = 2`, b.ID); n != 1 {
		t.Errorf("arrival events = %d", n)
	}
}

// S10-AC5: staff record outcomes of their own bookings; others do not exist
// for them.
// Arriving for one time says nothing about another.
func TestArrival_DoesNotSurviveAReschedule(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "arrived-moved")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(-40 * time.Minute))
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "arrival"), version(1))
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "reschedule"), map[string]any{
		"expected_version": 2, "start": nextTue(t, "10:00"), "staff_id": tn.staffID, "reason": "Power cut",
	})
	got := h.view(t, c, b.ID)
	if got.ArrivedAt != nil {
		t.Errorf("arrived_at after the move = %s", got.ArrivedAt)
	}
	h.clock.Set(got.Appointment.Start)
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "arrival"), version(got.Version))
}

func TestOutcomes_StaffReachTheirOwnBookingsOnly(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "own-bookings")
	staff, _ := h.addMember(t, tn, "staff")
	other := h.addStaff(t, tn, 1)[1]
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), map[string]any{"staff_id": other}))
	own := h.mustBook(t, c, bookBody(tn, att, tue(t, "09:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	for action, body := range map[string]map[string]any{
		"arrival": version(1), "complete": version(1), "no-show": reasoned(1, "Did not come"),
		"late-outcome": {"expected_version": 1, "outcome": "no_show", "reason": "Too late"},
	} {
		status, env := h.write(t, staff, deskPath(tn, b.ID, action), body)
		expectError(t, action, status, env, http.StatusNotFound, "NOT_FOUND")
	}
	if got := h.mustWrite(t, staff, deskPath(tn, own.ID, "no-show"), reasoned(1, "Did not come")); got.Status != "no_show" {
		t.Errorf("own booking = %s", got.Status)
	}
	if n := h.count(t, `SELECT count(*) FROM strikes WHERE booking_id = $1 AND user_id = $2 AND status = 'pending'`, own.ID, c.userID); n != 1 {
		t.Errorf("strikes from a staff no-show = %d", n)
	}
}

func TestLateOutcome_ShorteningFreesTheEnd(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "shorten")
	h.exec(t, `UPDATE services SET buffer_after_minutes = 10 WHERE id = $1`, tn.serviceID)
	h.exec(t, `UPDATE providers SET min_notice_minutes = 0 WHERE id = $1`, tn.providerID)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	path := deskPath(tn, b.ID, "late-outcome")
	newEnd := b.Appointment.End.Add(-15 * time.Minute)
	body := func(v int, change map[string]any) map[string]any {
		out := map[string]any{"expected_version": v, "outcome": "shortened", "new_end": newEnd, "reason": "You came 20 minutes late"}
		for k, val := range change {
			out[k] = val
		}
		return out
	}
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	status, env := h.write(t, tn.owner, path, body(1, nil))
	expectError(t, "before the arrival", status, env, http.StatusConflict, "INVALID_TRANSITION")
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "arrival"), version(1))
	for name, change := range map[string]map[string]any{
		"no end": {"new_end": nil}, "end too soon": {"new_end": h.clock.Now().Add(4 * time.Minute)},
		"later end": {"new_end": b.Appointment.End.Add(time.Minute)}, "no reason": {"reason": "  "}, "unknown outcome": {"outcome": "completed"},
	} {
		status, env := h.write(t, tn.owner, path, body(2, change))
		expectError(t, name, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}

	got := h.mustWrite(t, tn.owner, path, body(2, nil))
	if got.Status != "confirmed" || got.Version != 3 || !got.Appointment.End.Equal(newEnd) || got.Snapshot.Total != b.Snapshot.Total {
		t.Errorf("shortened booking = %+v", got)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND upper(staff_blocked_during) = $2`, b.ID, newEnd.Add(10*time.Minute)); n != 1 {
		t.Error("the cleanup time did not move with the end")
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'shortened' AND reason = 'You came 20 minutes late'`, b.ID); n != 1 {
		t.Errorf("shortened history rows = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE event_type = 'cache.bump' AND payload::text LIKE '%' || $1 || '%' AND created_at = $2`, tn.staffID, h.clock.Now()); n != 1 {
		t.Errorf("availability events = %d, want 1", n)
	}
	next, nextAtt := h.newCustomer(t, "Hana")
	h.mustBook(t, next, bookBody(tn, nextAtt, newEnd.Add(10*time.Minute), nil))
	h.expectNoDoubleBooking(t)
}

func TestNoShow_StartsAPenaltyTheCustomerCanSee(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "no-show")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	path := deskPath(tn, b.ID, "no-show")
	status, env := h.write(t, tn.owner, path, version(1))
	expectError(t, "no reason", status, env, http.StatusBadRequest, "VALIDATION_FAILED")

	h.mustWrite(t, tn.owner, path, reasoned(1, "Did not come"))
	h.expectMove(t, b.ID, "no_show", "owner", "booking.no_show", "confirmed", "no_show", 2)
	got := h.view(t, c, b.ID)
	if got.Status != "no_show" || got.DisputeUntil == nil || !got.DisputeUntil.Equal(h.clock.Now().Add(48*time.Hour)) || got.StatusReason == nil || *got.StatusReason != "Did not come" {
		t.Errorf("booking = %+v", got)
	}
	if s := h.scan1(t, `SELECT status FROM strikes WHERE booking_id = $1 AND activates_at = $2`, b.ID, h.clock.Now().Add(48*time.Hour)); s != "pending" {
		t.Errorf("strike = %s", s)
	}
	status, env = h.write(t, tn.owner, deskPath(tn, b.ID, "complete"), version(2))
	expectError(t, "complete after a no-show", status, env, http.StatusConflict, "INVALID_TRANSITION")

	walkIn := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, nextTue(t, "10:00"), nil)).Booking
	h.clock.Set(walkIn.Appointment.Start.Add(20 * time.Minute))
	h.mustWrite(t, tn.owner, deskPath(tn, walkIn.ID, "no-show"), reasoned(1, "Did not come"))
	if n := h.count(t, `SELECT count(*) FROM strikes WHERE booking_id = $1`, walkIn.ID); n != 0 {
		t.Errorf("a walk-in got %d strikes", n)
	}
}

func TestCancelByBusiness_CountsAgainstItsReliability(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "reliability")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.mustWrite(t, tn.owner, deskPath(tn, b.ID, "cancel"), reasoned(1, "Closed that day"))
	if got := h.scan1(t, `SELECT string_agg(kind || '/' || weight::int, ',') FROM reliability_events WHERE provider_id = $1 AND booking_id = $2`, tn.providerID, b.ID); got != "provider_cancellation/3" {
		t.Errorf("reliability events = %s", got)
	}
}

func TestAutoCompletion_WaitsForOpenReports(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "auto")
	c, att := h.newCustomer(t, "Selam")
	served := h.mustBook(t, c, bookBody(tn, att, tue(t, "09:00"), nil))
	reported := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(reported.Appointment.Start.Add(time.Minute))
	h.mustOpen(t, c, reportPath(reported.ID), reportBody())

	due := reported.Appointment.End.Add(48 * time.Hour)
	runJob(t, worker.NewAutoCompletion(h.workerDB(t, served.Appointment.End.Add(48*time.Hour-time.Second))), 0)
	job := worker.NewAutoCompletion(h.workerDB(t, due))
	runJob(t, job, 1)
	runJob(t, job, 0)
	h.expectMove(t, served.ID, "completed", "system", "booking.completed", "confirmed", "completed", 2)
	if got := h.scan1(t, `SELECT status FROM bookings WHERE id = $1`, reported.ID); got != "confirmed" {
		t.Errorf("reported booking = %s", got)
	}
	h.exec(t, `UPDATE provider_failure_reports SET status = 'rejected', resolved_at = created_at, resolution_note = 'It was open'`)
	runJob(t, job, 1)
}

// S10-AC3, AC-053: a penalty settles once, after 48 hours without a dispute.
func TestPenaltySettlement_WaitsForTheWindowAndRunsOnce(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "settle")
	h.exec(t, `UPDATE providers SET min_notice_minutes = 0 WHERE id = $1`, tn.providerID)
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "09:00")
	applied := h.clock.Now()
	h.exec(t, `UPDATE bookings SET payment_status = 'paid', snapshot = jsonb_set(snapshot, '{deposit_minor}', '18000') WHERE id = $1`, b.ID)
	h.addStrikes(t, c, 4, "active", applied.AddDate(1, 0, 0))

	other, otherAtt := h.newCustomer(t, "Hana")
	disputed := h.missed(t, tn, other, otherAtt, "10:00")
	h.mustOpen(t, other, disputePath(disputed.ID), disputeBody("attended_served"))

	runJob(t, settlement(h.workerDB(t, applied.Add(48*time.Hour-time.Second))), 0)
	job := settlement(h.workerDB(t, applied.Add(72*time.Hour)))
	runJob(t, job, 1)
	runJob(t, job, 0)

	if got := h.scan1(t, `SELECT b.payment_status || '/' || b.version || '/' || s.status || '/' || u.account_status
		FROM bookings b JOIN strikes s ON s.booking_id = b.id JOIN users u ON u.id = s.user_id WHERE b.id = $1`, b.ID); got != "forfeited/3/active/under_review" {
		t.Errorf("settled = %s", got)
	}
	if got := h.scan1(t, `SELECT string_agg(entry_type || '/' || amount_minor, ',') FROM ledger_entries WHERE booking_id = $1`, b.ID); got != "forfeited/18000" {
		t.Errorf("ledger = %s", got)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = 'booking.penalty_settled'`, b.ID); n != 1 {
		t.Errorf("settlement events = %d", n)
	}
	if got := h.scan1(t, `SELECT s.status || '/' || u.account_status FROM strikes s JOIN users u ON u.id = s.user_id WHERE s.booking_id = $1`, disputed.ID); got != "pending/active" {
		t.Errorf("disputed penalty = %s", got)
	}

	// Decided for the business, the penalty settles at once; for the customer, never.
	h.exec(t, `UPDATE disputes SET status = 'resolved', outcome = 'penalty_removed', resolved_at = created_at, resolution_note = 'Decided'`)
	runJob(t, job, 0)
	h.exec(t, `UPDATE disputes SET outcome = 'upheld_no_show'`)
	runJob(t, settlement(h.workerDB(t, h.clock.Now().Add(time.Hour))), 1)
}

func TestStrikes_ExpireAfterAYear(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	c, _ := h.newCustomer(t, "Selam")
	now := h.clock.Now()
	h.addStrikes(t, c, 1, "active", now)
	h.addStrikes(t, c, 2, "active", now.Add(time.Second))
	h.addStrikes(t, c, 1, "pending", now)

	var got struct {
		ActiveCount int `json:"active_count"`
		Items       []struct {
			Status string `json:"status"`
		} `json:"items"`
	}
	h.must(t, c, http.MethodGet, "/v1/me/strikes", nil, &got)
	if got.ActiveCount != 2 || len(got.Items) != 4 {
		t.Errorf("before the job: %+v", got)
	}
	for _, want := range []int{1, 0} {
		if n, err := worker.ExpireStrikes(context.Background(), h.workerDB(t, now)); err != nil || n != want {
			t.Fatalf("expired = %d, %v; want %d", n, err, want)
		}
	}
	h.must(t, c, http.MethodGet, "/v1/me/strikes", nil, &got)
	if got.ActiveCount != 2 {
		t.Errorf("after the job: %+v", got)
	}
	stranger, _ := h.newCustomer(t, "Hana")
	h.must(t, stranger, http.MethodGet, "/v1/me/strikes", nil, &got)
	if len(got.Items) != 0 {
		t.Errorf("someone else's strikes: %+v", got)
	}
	status, env := h.do(t, anonymous, http.MethodGet, "/v1/me/strikes", nil)
	expectError(t, "signed out", status, env, http.StatusUnauthorized, "UNAUTHENTICATED")
}

// One booking, every member at once: one arrival, then one ending.
func TestConcurrencyOutcome_OneEndingWins(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-outcome")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	arrivals := tallyOK(fire(10, func(int) (int, envelope) {
		return h.write(t, tn.owner, deskPath(tn, b.ID, "arrival"), version(1))
	}))
	if arrivals["ok"] != 1 {
		t.Fatalf("arrivals = %v", arrivals)
	}
	endings := tallyOK(fire(12, func(i int) (int, envelope) {
		if i%2 == 0 {
			return h.write(t, tn.owner, deskPath(tn, b.ID, "complete"), version(2))
		}
		return h.write(t, tn.owner, deskPath(tn, b.ID, "no-show"), reasoned(2, "Did not come"))
	}))
	if endings["ok"] != 1 {
		t.Fatalf("endings = %v", endings)
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action IN ('completed', 'no_show')`, b.ID); n != 1 {
		t.Errorf("endings in the history = %d", n)
	}
}

// AC-054: a report and a no-show at the same moment never both count.
func TestConcurrencyOutcome_ReportAgainstNoShow(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-report")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	h.clock.Set(b.Appointment.Start.Add(20 * time.Minute))
	fire(10, func(i int) (int, envelope) {
		if i%2 == 0 {
			return h.write(t, c, reportPath(b.ID), reportBody())
		}
		return h.write(t, tn.owner, deskPath(tn, b.ID, "no-show"), reasoned(1, "Did not come"))
	})
	reports := h.count(t, `SELECT count(*) FROM provider_failure_reports WHERE booking_id = $1`, b.ID)
	missed := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND status = 'no_show'`, b.ID)
	if reports+missed != 1 {
		t.Fatalf("%d reports and %d no-shows, want exactly one of them", reports, missed)
	}
}

// The customer disputes in the last second while workers settle at the
// deadline: either the penalty is final or a dispute is open.
func TestConcurrencySettlement_AgainstADispute(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-settle")
	c, att := h.newCustomer(t, "Selam")
	b := h.missed(t, tn, c, att, "10:00")
	deadline := h.clock.Now().Add(48 * time.Hour)
	h.clock.Set(deadline.Add(-time.Millisecond))
	job := settlement(h.workerDB(t, deadline))
	settled := make([]int, 10)
	outcomes := fire(10, func(i int) (int, envelope) {
		if i%2 == 0 {
			return h.write(t, c, disputePath(b.ID), disputeBody("attended_served"))
		}
		n, err := job.RunOnce(context.Background())
		if err != nil {
			t.Errorf("settlement: %v", err)
		}
		settled[i] = n
		return 0, envelope{}
	})
	total := 0
	for _, n := range settled {
		total += n
	}
	disputes := h.count(t, `SELECT count(*) FROM disputes WHERE booking_id = $1`, b.ID)
	strike := h.scan1(t, `SELECT status FROM strikes WHERE booking_id = $1`, b.ID)
	if total+disputes != 1 || (total == 1) != (strike == "active") {
		t.Fatalf("settled %d times, %d disputes, strike %s; %v", total, disputes, strike, outcomes)
	}
}
