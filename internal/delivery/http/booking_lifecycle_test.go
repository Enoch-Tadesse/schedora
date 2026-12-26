package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/worker"
)

type lifecycleJSON struct {
	bookingJSON
	AwaitingApproval bool    `json:"awaiting_approval"`
	StatusReason     *string `json:"status_reason"`
}

type previewJSON struct {
	Late          bool      `json:"late"`
	Consequence   string    `json:"consequence"`
	DepositEffect moneyJSON `json:"deposit_effect"`
	CutoffAt      time.Time `json:"cutoff_at"`
}

// nextTue is a week after tue: outside the 24 hour cancellation cutoff.
func nextTue(t *testing.T, hhmm string) time.Time { return tue(t, hhmm).AddDate(0, 0, 7) }

func (h *providerHarness) approvalMode(t *testing.T, tn tenant) {
	t.Helper()
	h.exec(t, `UPDATE providers SET booking_mode = 'approval' WHERE id = $1`, tn.providerID)
}

func (h *providerHarness) write(t *testing.T, c caller, path string, body map[string]any) (int, envelope) {
	t.Helper()
	return h.doKey(t, c, http.MethodPost, path, id.NewUUID(), body)
}

func (h *providerHarness) mustWrite(t *testing.T, c caller, path string, body map[string]any) lifecycleJSON {
	t.Helper()
	status, env := h.write(t, c, path, body)
	if status != http.StatusOK {
		t.Fatalf("POST %s = %d %+v", path, status, env.Error)
	}
	var b lifecycleJSON
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func deskPath(tn tenant, bookingID, action string) string {
	return "/v1/providers/" + tn.providerID + "/bookings/" + bookingID + "/" + action
}

func cancelPath(bookingID string) string { return "/v1/bookings/" + bookingID + "/cancel" }

func cancelBody(version int, acknowledge bool) map[string]any {
	return map[string]any{"expected_version": version, "acknowledge_consequence": acknowledge}
}

// expiryJob is the worker's job on its own clock, set to now.
func (h *providerHarness) expiryJob(t *testing.T, now time.Time) *worker.PendingExpiry {
	t.Helper()
	return worker.NewPendingExpiry(repository.NewDB(h.tdb.PoolAs(t, "schedora_worker"), clock.NewFixed(now), nil))
}

// expectMove checks what every transition writes with the row (S08-AC6).
func (h *providerHarness) expectMove(t *testing.T, bookingID, action, role, event, from, to string, version int) {
	t.Helper()
	if n := h.count(t, `SELECT count(*) FROM booking_history
		WHERE booking_id = $1 AND action = $2 AND actor_role = $3 AND before ->> 'status' = $4 AND after ->> 'status' = $5
		  AND (actor_role IN ('system', 'manage_link')) = (actor_user_id IS NULL)`, bookingID, action, role, from, to); n != 1 {
		t.Errorf("%s history rows = %d, want 1", action, n)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = $2 AND aggregate_version = $3`,
		bookingID, event, version); n != 1 {
		t.Errorf("%s events = %d, want 1", event, n)
	}
	if to != "pending" && to != "confirmed" {
		if n := h.count(t, `SELECT count(*) FROM reminders WHERE booking_id = $1 AND status = 'scheduled'`, bookingID); n != 0 {
			t.Errorf("%d reminders still scheduled after %s", n, action)
		}
	}
}

func TestBookingApprove_ConfirmsTheRequest(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "approve")
	h.approvalMode(t, tn)
	receptionist, _ := h.addMember(t, tn, "receptionist")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))

	var queue items[lifecycleJSON]
	requests := "/v1/providers/" + tn.providerID + "/booking-requests"
	h.must(t, receptionist, http.MethodGet, requests, nil, &queue)
	if len(queue.Items) != 1 || queue.Items[0].ID != b.ID || !queue.Items[0].AwaitingApproval {
		t.Fatalf("queue = %+v", queue.Items)
	}

	path := deskPath(tn, b.ID, "approve")
	status, env := h.write(t, receptionist, path, map[string]any{"expected_version": 7})
	expectError(t, "stale version", status, env, 409, "BOOKING_CHANGED")
	if cur, _ := errDetails(env)["current"].(map[string]any); cur["id"] != b.ID || cur["version"] != float64(1) {
		t.Fatalf("details.current = %v", errDetails(env))
	}

	got := h.mustWrite(t, receptionist, path, map[string]any{"expected_version": 1})
	if got.Status != "confirmed" || got.Version != 2 || got.ExpiresAt != nil || got.AwaitingApproval {
		t.Fatalf("approved booking = %+v", got)
	}
	h.expectMove(t, b.ID, "approved", "receptionist", "booking.approved", "pending", "confirmed", 2)
	h.must(t, receptionist, http.MethodGet, requests, nil, &queue)
	if len(queue.Items) != 0 {
		t.Fatalf("approved request is still queued: %+v", queue.Items)
	}

	status, env = h.write(t, receptionist, path, map[string]any{"expected_version": 2})
	expectError(t, "second approval", status, env, 409, "INVALID_TRANSITION")
	status, env = h.write(t, receptionist, deskPath(tn, b.ID, "decline"), map[string]any{"expected_version": 2, "reason": "Full"})
	expectError(t, "decline after approval", status, env, 409, "INVALID_TRANSITION")
}

// TSP §5.7: approval first leaves the booking pending until the deposit deadline.
func TestBookingApprove_WithDepositOwedWaitsForTheDeposit(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "approve-deposit")
	h.takeDeposits(t, &tn)
	h.approvalMode(t, tn)
	h.exec(t, `UPDATE providers SET response_window_minutes = 60, deposit_window_minutes = 240 WHERE id = $1`, tn.providerID)
	c, att := h.newCustomer(t, "Selam")
	created := h.clock.Now()
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.clock.Advance(30 * time.Minute)

	path := deskPath(tn, b.ID, "approve")
	got := h.mustWrite(t, tn.owner, path, map[string]any{"expected_version": 1})
	want := created.Add(4 * time.Hour)
	if got.Status != "pending" || got.AwaitingApproval || got.ExpiresAt == nil || !got.ExpiresAt.Equal(want) {
		t.Fatalf("approved booking = %+v, want pending until %v", got, want)
	}
	status, env := h.write(t, tn.owner, path, map[string]any{"expected_version": 2})
	expectError(t, "second approval", status, env, 409, "INVALID_TRANSITION")

	// The deposit never comes (S08-AC5).
	if n, err := h.expiryJob(t, want).RunOnce(context.Background()); err != nil || n != 1 {
		t.Fatalf("expiry = %d, %v", n, err)
	}
	if got := h.scan1(t, `SELECT status || '/' || payment_status FROM bookings WHERE id = $1`, b.ID); got != "expired/released" {
		t.Errorf("unpaid booking = %s", got)
	}
	if n := h.count(t, `SELECT count(*) FROM ledger_entries WHERE booking_id = $1 AND entry_type = 'released' AND amount_minor = 15000`, b.ID); n != 1 {
		t.Errorf("released entries = %d, want 1", n)
	}
}

func TestBookingRequests_ListsOnlyUnansweredRequestsOldestDeadlineFirst(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "queue")
	c, att := h.newCustomer(t, "Selam")
	confirmed, confirmedAtt := h.newCustomer(t, "Hirut")
	h.mustBook(t, confirmed, bookBody(tn, confirmedAtt, nextTue(t, "09:00"), nil)) // confirmed at once
	h.approvalMode(t, tn)
	second := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "11:00"), nil))
	h.exec(t, `UPDATE providers SET response_window_minutes = 30 WHERE id = $1`, tn.providerID)
	first := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	// An instant booking that only waits for its deposit is not a request.
	h.takeDeposits(t, &tn)
	h.exec(t, `UPDATE providers SET booking_mode = 'instant' WHERE id = $1`, tn.providerID)
	d, dAtt := h.newCustomer(t, "Dawit")
	h.mustBook(t, d, bookBody(tn, dAtt, nextTue(t, "10:00").AddDate(0, 0, 7), nil))

	path := "/v1/providers/" + tn.providerID + "/booking-requests"
	var page struct {
		Items      []lifecycleJSON `json:"items"`
		NextCursor *string         `json:"next_cursor"`
	}
	h.must(t, tn.owner, http.MethodGet, path+"?limit=1", nil, &page)
	if len(page.Items) != 1 || page.Items[0].ID != first.ID || page.NextCursor == nil {
		t.Fatalf("first page = %+v", page)
	}
	next := *page.NextCursor
	page.NextCursor = nil
	h.must(t, tn.owner, http.MethodGet, path+"?limit=1&cursor="+next, nil, &page)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID || page.NextCursor != nil {
		t.Fatalf("second page = %+v", page)
	}
	status, env := h.do(t, tn.owner, http.MethodGet, path+"?cursor=nonsense", nil)
	expectError(t, "bad cursor", status, env, 400, "VALIDATION_FAILED")

	// Overdue requests leave the queue before the job runs.
	h.clock.Set(*first.ExpiresAt)
	h.must(t, tn.owner, http.MethodGet, path, nil, &page)
	if len(page.Items) != 1 || page.Items[0].ID != second.ID {
		t.Fatalf("queue after the first deadline = %+v", page.Items)
	}
	status, env = h.write(t, tn.owner, deskPath(tn, first.ID, "approve"), map[string]any{"expected_version": 1})
	expectError(t, "approve at the deadline", status, env, 409, "INVALID_TRANSITION")
}

func TestBookingDecline_NeedsAReasonAndFreesTheTime(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "decline")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	path := deskPath(tn, b.ID, "decline")
	status, env := h.write(t, tn.owner, path, map[string]any{"expected_version": 1, "reason": "  "})
	expectError(t, "blank reason", status, env, 400, "VALIDATION_FAILED")

	h.clock.Advance(time.Minute) // history is ordered by time
	got := h.mustWrite(t, tn.owner, path, map[string]any{"expected_version": 1, "reason": " Hana is away "})
	if got.Status != "declined" || got.StatusReason == nil || *got.StatusReason != "Hana is away" || got.ExpiresAt != nil {
		t.Fatalf("declined booking = %+v", got)
	}
	h.expectMove(t, b.ID, "declined", "owner", "booking.declined", "pending", "declined", 2)
	other, otherAtt := h.newCustomer(t, "Dawit")
	h.mustBook(t, other, bookBody(tn, otherAtt, nextTue(t, "10:00"), nil))

	// The customer reads the reason in their own timeline (AC-043).
	var history items[struct {
		Action string  `json:"action"`
		Reason *string `json:"reason"`
	}]
	h.must(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/history", nil, &history)
	if len(history.Items) != 2 || history.Items[0].Action != "declined" || *history.Items[0].Reason != "Hana is away" {
		t.Fatalf("history = %+v", history.Items)
	}
}

func TestBookingCancelByBusiness(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "business-cancel")
	h.takeDeposits(t, &tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	path := deskPath(tn, b.ID, "cancel")
	body := map[string]any{"expected_version": 1, "reason": "Water is out"}
	status, env := h.write(t, tn.owner, path, body)
	expectError(t, "cancel a request", status, env, 409, "INVALID_TRANSITION")

	// S11 records payments; until then the row is set directly.
	h.exec(t, `UPDATE bookings SET status = 'confirmed', payment_status = 'paid', expires_at = NULL WHERE id = $1`, b.ID)
	status, env = h.write(t, tn.owner, path, map[string]any{"expected_version": 1, "reason": ""})
	expectError(t, "no reason", status, env, 400, "VALIDATION_FAILED")
	h.clock.Set(b.Appointment.Start)
	status, env = h.write(t, tn.owner, path, body)
	expectError(t, "cancel at the start", status, env, 409, "INVALID_TRANSITION")

	h.clock.Set(b.Appointment.Start.Add(-time.Second))
	got := h.mustWrite(t, tn.owner, path, body)
	if got.Status != "cancelled" || got.PaymentStatus != "refund_due" || *got.StatusReason != "Water is out" {
		t.Fatalf("cancelled booking = %+v", got)
	}
	h.expectMove(t, b.ID, "cancelled", "owner", "booking.cancelled", "confirmed", "cancelled", 2)
	for what, sql := range map[string]string{
		"refund due": `SELECT 1 - count(*) FROM ledger_entries WHERE booking_id = $1 AND entry_type = 'refund_due' AND amount_minor = 15000`,
		"live token": `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL`,
		"strike":     `SELECT count(*) FROM strikes WHERE booking_id = $1`,
		"penalty":    `SELECT count(*) FROM bookings WHERE id = $1 AND penalty_applied_at IS NOT NULL`,
	} {
		if n := h.count(t, sql, b.ID); n != 0 {
			t.Errorf("%s: off by %d", what, n)
		}
	}
}

func TestBookingCancel_ConsequenceFollowsThePolicy(t *testing.T) {
	t.Parallel()
	cutoffAt := func(b bookingJSON) time.Time { return b.Appointment.Start.Add(-24 * time.Hour) }
	tests := []struct {
		name        string
		consequence string
		paid        bool
		freeUntil   time.Duration // after the cutoff
		at          time.Duration // after the cutoff
		late        bool
		want        string
		payment     string
	}{
		{"exactly at the cutoff", "strike", false, 0, 0, false, "none", "not_required"},
		{"a second late, strike", "strike", false, 0, time.Second, true, "strike", "not_required"},
		{"late, no consequence", "none", false, 0, time.Hour, true, "none", "not_required"},
		{"late, deposit kept", "deposit_forfeited", true, 0, time.Hour, true, "deposit_forfeited", "paid"},
		{"on time, deposit due back", "deposit_forfeited", true, 0, 0, false, "none", "refund_due"},
		{"inside free_cancel_until", "strike", false, 2 * time.Hour, time.Hour, false, "none", "not_required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t)
			tn := h.bookableTenant(t, "cancel")
			if tt.paid {
				h.takeDeposits(t, &tn)
			} else {
				h.setPolicy(t, &tn, tt.consequence, "none", 0)
			}
			c, att := h.newCustomer(t, "Selam")
			b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
			if tt.paid {
				h.exec(t, `UPDATE bookings SET status = 'confirmed', payment_status = 'paid', expires_at = NULL WHERE id = $1`, b.ID)
			}
			free := cutoffAt(b)
			if tt.freeUntil > 0 {
				free = free.Add(tt.freeUntil)
				h.exec(t, `UPDATE bookings SET free_cancel_until = $2 WHERE id = $1`, b.ID, free)
			}
			now := cutoffAt(b).Add(tt.at)
			h.clock.Set(now)

			var p previewJSON
			h.must(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/cancellation-preview", nil, &p)
			deposit := int64(0)
			if tt.paid {
				deposit = 15000
			}
			if p.Late != tt.late || p.Consequence != tt.want || !p.CutoffAt.Equal(free) || p.DepositEffect.AmountMinor != deposit {
				t.Fatalf("preview = %+v", p)
			}
			if tt.late {
				status, env := h.write(t, c, cancelPath(b.ID), cancelBody(1, false))
				expectError(t, "unacknowledged", status, env, 422, "CONSEQUENCE_NOT_ACKNOWLEDGED")
			}
			got := h.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, tt.late))
			if got.Status != "cancelled" || got.PaymentStatus != tt.payment || got.Version != 2 {
				t.Fatalf("cancelled booking = %+v", got)
			}
			h.expectMove(t, b.ID, "cancelled", "customer", "booking.cancelled", "confirmed", "cancelled", 2)
			if n := h.count(t, `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL`, b.ID); n != 0 {
				t.Error("the manage token is still live")
			}
			penalized := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND penalty_applied_at = $2`, b.ID, now) == 1
			if penalized != (tt.want != "none") {
				t.Errorf("penalty_applied_at set = %v for %s", penalized, tt.want)
			}
			strikes := h.count(t, `SELECT count(*) FROM strikes WHERE booking_id = $1 AND user_id = $2 AND status = 'pending' AND activates_at = $3`,
				b.ID, c.userID, now.Add(48*time.Hour))
			if (strikes == 1) != (tt.want == "strike") || h.count(t, `SELECT count(*) FROM strikes`) != strikes {
				t.Errorf("strikes = %d for %s", strikes, tt.want)
			}
		})
	}
}

func TestBookingCancel_RequestsAreAlwaysFreeAndEndingsAreFinal(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "cancel-request")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil)) // past the 24 hour cutoff
	status, env := h.write(t, c, cancelPath(b.ID), cancelBody(9, false))
	expectError(t, "stale version", status, env, 409, "BOOKING_CHANGED")
	key := id.NewUUID()
	for i := range 2 { // the retry replays the first answer
		status, env = h.doKey(t, c, http.MethodPost, cancelPath(b.ID), key, cancelBody(1, false))
		if status != http.StatusOK {
			t.Fatalf("cancel %d = %d %+v", i+1, status, env.Error)
		}
	}
	h.expectMove(t, b.ID, "cancelled", "customer", "booking.cancelled", "pending", "cancelled", 2)
	status, env = h.doKey(t, c, http.MethodPost, cancelPath(b.ID), key, cancelBody(2, false))
	expectError(t, "same key, other body", status, env, 422, "IDEMPOTENCY_KEY_REUSED")
	status, env = h.write(t, c, cancelPath(b.ID), cancelBody(1, true))
	expectError(t, "cancel twice", status, env, 409, "INVALID_TRANSITION")
	status, env = h.do(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/cancellation-preview", nil)
	expectError(t, "preview after the end", status, env, 409, "INVALID_TRANSITION")

	h.exec(t, `UPDATE providers SET booking_mode = 'instant' WHERE id = $1`, tn.providerID)
	over := h.mustBook(t, c, bookBody(tn, att, tue(t, "11:00"), nil))
	h.clock.Set(over.Appointment.End)
	status, env = h.write(t, c, cancelPath(over.ID), cancelBody(1, true))
	expectError(t, "cancel after the end", status, env, 409, "INVALID_TRANSITION")
}

func TestBookingLifecycle_IsHiddenFromEveryoneElse(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "lifecycle-a")
	other := h.bookableTenant(t, "lifecycle-b")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	stranger, _ := h.newCustomer(t, "Stranger")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	for _, who := range []caller{stranger, tn.owner} {
		status, env := h.write(t, who, cancelPath(b.ID), cancelBody(1, true))
		expectError(t, "cancel", status, env, 404, "NOT_FOUND")
		status, env = h.do(t, who, http.MethodGet, "/v1/bookings/"+b.ID+"/cancellation-preview", nil)
		expectError(t, "preview", status, env, 404, "NOT_FOUND")
	}
	noMFA := caller{userID: tn.owner.userID}
	for _, action := range []string{"approve", "decline", "cancel"} {
		body := map[string]any{"expected_version": 1, "reason": "x"}
		// Another business cannot reach the booking through its own address.
		status, env := h.write(t, other.owner, deskPath(other, b.ID, action), body)
		expectError(t, action+" by another business", status, env, 404, "NOT_FOUND")
		status, env = h.write(t, c, deskPath(tn, b.ID, action), body)
		expectError(t, action+" by the customer", status, env, 404, "NOT_FOUND")
		status, env = h.write(t, noMFA, deskPath(tn, b.ID, action), body)
		expectError(t, action+" without two-step verification", status, env, 401, "MFA_REQUIRED")
		if errDetails(env)["enrolled"] != true {
			t.Errorf("%s: details = %v", action, errDetails(env))
		}
		status, env = h.do(t, tn.owner, http.MethodPost, deskPath(tn, b.ID, action), body)
		expectError(t, action+" without a key", status, env, 400, "IDEMPOTENCY_KEY_REQUIRED")
	}
	if got := h.scan1(t, `SELECT status FROM bookings WHERE id = $1`, b.ID); got != "pending" {
		t.Fatalf("booking = %s", got)
	}
	// RLS: a customer cannot write a strike that no late cancellation caused.
	err := h.db.InTx(context.Background(), repository.Scope{Kind: repository.ScopeCustomer, UserID: c.userID}, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO strikes (id, user_id, booking_id, status, activates_at, expires_at, created_at, updated_at)
			VALUES ($1, $2, $3, 'pending', now(), now(), now(), now())`, id.New(id.Strike), c.userID, b.ID)
		return err
	})
	if err == nil {
		t.Error("a strike without a penalty was allowed")
	}
}

func TestPendingExpiry_IsIdempotentAndLeavesLiveRequests(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "expiry-job")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	due := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.clock.Advance(time.Minute)
	live := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "11:00"), nil))

	if n, err := h.expiryJob(t, due.ExpiresAt.Add(-time.Second)).RunOnce(context.Background()); err != nil || n != 0 {
		t.Fatalf("before the deadline = %d, %v", n, err)
	}
	job := h.expiryJob(t, *due.ExpiresAt)
	for i, want := range []int{1, 0} {
		if n, err := job.RunOnce(context.Background()); err != nil || n != want {
			t.Fatalf("run %d = %d, %v; want %d", i+1, n, err, want)
		}
	}
	h.expectMove(t, due.ID, "expired", "system", "booking.expired", "pending", "expired", 2)
	if got := h.scan1(t, `SELECT status || '/' || version FROM bookings WHERE id = $1`, live.ID); got != "pending/1" {
		t.Errorf("live request = %s", got)
	}
}

// AC-058, S08-AC2: the worker's clock is at the deadline, the API's just
// before it, so both sides may act and the row lock decides.
func TestConcurrencyLifecycle_ApprovalRacingExpiry(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-expiry")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.clock.Set(b.ExpiresAt.Add(-time.Millisecond))
	job := h.expiryJob(t, *b.ExpiresAt)

	const approvals, jobs = 4, 4
	outcomes := make([]outcome, approvals)
	expired := make([]int, jobs)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := range approvals {
		wg.Go(func() {
			<-gate
			status, env := h.write(t, tn.owner, deskPath(tn, b.ID, "approve"), map[string]any{"expected_version": 1})
			outcomes[i] = outcome{status: status}
			if env.Error != nil {
				outcomes[i].code = env.Error.Code
			}
		})
	}
	for i := range jobs {
		wg.Go(func() {
			<-gate
			n, err := job.RunOnce(context.Background())
			if err != nil {
				t.Errorf("expiry: %v", err)
			}
			expired[i] = n
		})
	}
	close(gate)
	wg.Wait()

	wins, sweeps := 0, 0
	for _, o := range outcomes {
		switch {
		case o.status == http.StatusOK:
			wins++
		case o.code != "INVALID_TRANSITION":
			t.Errorf("losing approval = %d %s", o.status, o.code)
		}
	}
	for _, n := range expired {
		sweeps += n
	}
	if wins+sweeps != 1 {
		t.Fatalf("%d approvals and %d expiries won, want exactly one", wins, sweeps)
	}
	want := map[bool]string{true: "confirmed/2", false: "expired/2"}[wins == 1]
	if got := h.scan1(t, `SELECT status || '/' || version FROM bookings WHERE id = $1`, b.ID); got != want {
		t.Fatalf("booking = %s, want %s", got, want)
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1`, b.ID); n != 2 {
		t.Fatalf("history rows = %d, want created and one ending", n)
	}
}

// The customer cancels while the business approves, declines and cancels.
func TestConcurrencyLifecycle_CustomerAndBusinessAtOnce(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-desk")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	reason := map[string]any{"expected_version": 1, "reason": "Full"}
	calls := []struct {
		who  caller
		path string
		body map[string]any
	}{
		{c, cancelPath(b.ID), cancelBody(1, false)}, {c, cancelPath(b.ID), cancelBody(1, false)},
		{tn.owner, deskPath(tn, b.ID, "approve"), map[string]any{"expected_version": 1}},
		{tn.owner, deskPath(tn, b.ID, "decline"), reason}, {tn.owner, deskPath(tn, b.ID, "decline"), reason},
	}
	codes := make([]string, len(calls))
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Go(func() {
			<-gate
			status, env := h.write(t, call.who, call.path, call.body)
			codes[i] = fmt.Sprint(status)
			if env.Error != nil {
				codes[i] = env.Error.Code
			}
		})
	}
	close(gate)
	wg.Wait()
	won := 0
	for i, code := range codes {
		switch code {
		case "200":
			won++
		case "INVALID_TRANSITION", "BOOKING_CHANGED":
		default:
			t.Errorf("%s = %s", calls[i].path, code)
		}
	}
	if won != 1 || h.count(t, `SELECT version FROM bookings WHERE id = $1`, b.ID) != 2 {
		t.Fatalf("outcomes = %v, want one winner", codes)
	}
}
