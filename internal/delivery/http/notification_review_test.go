package http_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/worker"
)

// A sign-in from an unknown device has no booking, and so no business and no
// time zone, behind it.
func TestNotifications_NewDeviceSignIn(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	c, _ := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	r.exec(t, `INSERT INTO outbox_events (id, aggregate_type, aggregate_id, event_type, payload, next_attempt_at, created_at)
		VALUES ('evt_00000000000000000001', 'user', $1, 'account.new_device',
			jsonb_build_object('user_id', $1::text, 'device_label', 'Firefox on Linux'), $2, $2)`, c.userID, r.clock.Now())
	r.work(t)
	r.expectInbox(t, "customer", c, "new_sign_in")
	if msg := r.push.last(t, phone); msg.Title != "New sign-in to your account" || !strings.Contains(msg.Body, "Firefox on Linux") {
		t.Errorf("push = %+v", msg)
	}
}

// A reminder for a time that no longer stands needs no call from the desk.
func TestReminders_MovedBookingIsNotReportedAsUnconfirmed(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "moved-reminder")
	desk, _ := r.addMember(t, tn, "receptionist")
	c, att := r.newCustomer(t, "Selam")
	r.device(t, c, "phone")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	r.work(t)
	r.clock.Set(nextTue(t, "09:00").Add(-24 * time.Hour))
	r.reminders(t)
	r.work(t)
	r.mustMove(t, tn.owner, deskPath(tn, b.ID, "reschedule"),
		moveBody(1, nextTue(t, "09:00").AddDate(0, 0, 7), map[string]any{"reason": "Hana is away"}))
	r.clock.Advance(31 * time.Minute)
	if _, err := worker.CheckReceipts(context.Background(), r.workerPool); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	r.expectInbox(t, "desk", desk, "new_booking")
	if n := r.count(t, `SELECT count(*) FROM reminders WHERE booking_id = $1 AND status = 'undelivered'`, b.ID); n != 0 {
		t.Errorf("%d reminders of the old time count as undelivered", n)
	}
}

func (r *notifyRig) failures(t *testing.T, c caller, tn tenant) []string {
	t.Helper()
	var out struct {
		Items []struct {
			Type string `json:"type"`
		} `json:"items"`
	}
	r.must(t, c, http.MethodGet, "/v1/providers/"+tn.providerID+"/notification-failures", nil, &out)
	types := []string{}
	for _, f := range out.Items {
		types = append(types, f.Type)
	}
	return types
}

// A push that newer news made pointless did not fail.
func TestPushDelivery_OvertakenIsNotAFailure(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "overtaken")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	r.clock.Set(addisTime(t, "2026-06-01 22:00"))
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	r.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, false))
	r.work(t)
	r.clock.Set(addisTime(t, "2026-06-02 07:00"))
	r.work(t)
	expectTitles(t, "phone", r.push.to(phone))
	expectTitles(t, "failed notifications", r.failures(t, tn.owner, tn))
}

// Quiet hours also hold what is tried again.
func TestPushDelivery_RetriesWaitForQuietHours(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "quiet-retry")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	r.push.answer(phone, http.StatusServiceUnavailable)
	r.clock.Set(addisTime(t, "2026-06-01 20:59"))
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	r.push.answer(phone, http.StatusCreated)
	r.clock.Set(addisTime(t, "2026-06-02 06:59"))
	if n := r.sendPushes(t); n != 0 {
		t.Errorf("%d retries before 07:00", n)
	}
	r.clock.Set(addisTime(t, "2026-06-02 07:00"))
	r.sendPushes(t)
	expectTitles(t, "phone", r.push.to(phone), "Booking confirmed", "Booking confirmed")

	// Urgent news is tried again at night.
	r.clock.Set(addisTime(t, "2026-06-02 22:00"))
	r.push.answer(phone, http.StatusServiceUnavailable)
	r.mustMove(t, tn.owner, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "Hana is late"}))
	r.work(t)
	r.clock.Advance(time.Minute)
	if n := r.sendPushes(t); n != 1 {
		t.Errorf("urgent retries at night = %d, want 1", n)
	}
}

// When someone else signs in on the only device, the first account's message
// has reached nobody, and the business is told so.
func TestPushDelivery_DeviceThatChangedHandsCountsAsFailed(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "changed-hands")
	c, att := r.newCustomer(t, "Selam")
	next, _ := r.newCustomer(t, "Next")
	phone := r.device(t, c, "phone")
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.dispatch(t)
	r.do(t, next, http.MethodPost, "/v1/me/push-subscriptions", subscription(t, phone))
	r.sendPushes(t)
	expectTitles(t, "phone", r.push.to(phone))
	expectTitles(t, "failed notifications", r.failures(t, tn.owner, tn), "booking_confirmed")
	if n := r.count(t, `SELECT count(*) FROM push_subscriptions WHERE user_id = $1 AND deleted_at IS NULL`, next.userID); n != 1 {
		t.Errorf("the next account has %d devices, want 1", n)
	}
}

// Deposits have their own words: the business did answer.
func TestNotifications_ApprovedRequestThatOwesADeposit(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "deposit-words")
	r.approvalMode(t, tn)
	r.takeDeposits(t, &tn)
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.mustWrite(t, tn.owner, deskPath(tn, b.ID, "approve"), map[string]any{"expected_version": 1})
	r.work(t)
	r.expectInbox(t, "customer", c, "deposit_due")
	if msg := r.push.last(t, phone); msg.Title != "Request approved, deposit needed" || !strings.Contains(msg.Body, "Pay the deposit by") || !msg.options.High {
		t.Errorf("push = %+v", msg)
	}
	r.clock.Advance(3 * time.Hour)
	if _, err := worker.NewPendingExpiry(r.workerPool).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	r.expectInbox(t, "customer", c, "deposit_due", "deposit_expired")
	if msg := r.push.last(t, phone); strings.Contains(msg.Body, "did not answer") {
		t.Errorf("push = %+v", msg)
	}
}

// The link a customer holds works until its replacement has been handed to
// the push service.
func TestManageLink_StaysUntilItsReplacementIsSent(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "link-handover")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	opens := func(what, token string, want int) {
		t.Helper()
		if status, env := r.do(t, anonymous, http.MethodGet, managePath(token, ""), nil); status != want {
			t.Errorf("%s = %d %+v, want %d", what, status, env.Error, want)
		}
	}
	link := func() string {
		t.Helper()
		token, ok := strings.CutPrefix(r.push.last(t, phone).DeepLink, "/m/")
		if !ok {
			t.Fatalf("deep link = %s", r.push.last(t, phone).DeepLink)
		}
		return token
	}

	r.clock.Set(nextTue(t, "10:00").Add(-24 * time.Hour))
	r.reminders(t)
	r.work(t)
	first := link()
	opens("first reminder", first, http.StatusOK)

	// The business moves the booking: the message about it carries the link.
	r.mustMove(t, tn.owner, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "Hana is late"}))
	r.work(t)
	changed := link()
	opens("the old link", first, http.StatusGone)
	opens("the link of the change", changed, http.StatusOK)

	// The next reminder does not get through, then it does.
	r.push.answer(phone, http.StatusServiceUnavailable)
	r.clock.Set(nextTue(t, "11:00").Add(-24 * time.Hour))
	r.reminders(t)
	r.work(t)
	opens("a link in a push that was refused", link(), http.StatusNotFound)
	opens("the link the customer holds", changed, http.StatusOK)
	r.push.answer(phone, http.StatusCreated)
	r.clock.Advance(2 * time.Minute)
	r.sendPushes(t)
	opens("the replaced link", changed, http.StatusGone)
	opens("the new link", link(), http.StatusOK)
}
