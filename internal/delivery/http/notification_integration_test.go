package http_test

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/push"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
	"github.com/schedora/schedora/internal/worker"
)

func pushSigner(t *testing.T) *push.Signer {
	t.Helper()
	s, err := push.NewSigner([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

type pushed struct {
	NotificationID string `json:"notification_id"`
	Title          string `json:"title"`
	Body           string `json:"body"`
	DeepLink       string `json:"deep_link"`
	Tag            string `json:"tag"`
	ReceiptToken   string `json:"receipt_token"`
	Actions        []struct {
		Action string `json:"action"`
		URL    string `json:"url"`
	} `json:"actions"`
	options push.Options
}

// fakePush is the push service: it records what each device was sent and
// answers with the status set for it (201 by default).
type fakePush struct {
	mu     sync.Mutex
	status map[string]int
	sent   map[string][]pushed
}

func (f *fakePush) Send(_ context.Context, s push.Subscription, payload []byte, o push.Options) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	msg := pushed{options: o}
	if err := json.Unmarshal(payload, &msg); err != nil {
		return 0, err
	}
	f.sent[s.Endpoint] = append(f.sent[s.Endpoint], msg)
	switch st, ok := f.status[s.Endpoint]; {
	case !ok:
		return http.StatusCreated, nil
	case st == 0:
		return 0, errors.New("timeout")
	default:
		return st, nil
	}
}

func (f *fakePush) answer(endpoint string, status int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[endpoint] = status
}

// to returns the titles a device was sent, oldest first.
func (f *fakePush) to(endpoint string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, m := range f.sent[endpoint] {
		out = append(out, m.Title)
	}
	return out
}

func (f *fakePush) last(t *testing.T, endpoint string) pushed {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	msgs := f.sent[endpoint]
	if len(msgs) == 0 {
		t.Fatalf("nothing was sent to %s", endpoint)
	}
	return msgs[len(msgs)-1]
}

// notifyRig is the worker beside the API, on the same clock.
type notifyRig struct {
	*providerHarness
	workerPool *repository.DB
	dispatcher *worker.OutboxDispatcher
	sender     *worker.PushSender
	push       *fakePush
}

type nopBumper struct{}

func (nopBumper) Bump(context.Context, []string) error { return nil }

func newNotifyRig(t *testing.T) *notifyRig {
	t.Helper()
	h := newProviderHarness(t)
	db := repository.NewDB(h.tdb.PoolAs(t, "schedora_worker"), h.clock, nil)
	r := &notifyRig{providerHarness: h, workerPool: db, push: &fakePush{status: map[string]int{}, sent: map[string][]pushed{}}}
	r.dispatcher, r.sender = r.newWorker(t)
	return r
}

func (r *notifyRig) newWorker(t *testing.T) (*worker.OutboxDispatcher, *worker.PushSender) {
	t.Helper()
	d := worker.NewOutboxDispatcher(r.workerPool, r.logger, nil)
	worker.RegisterAvailabilityHandlers(d, nopBumper{}, r.clock)
	worker.RegisterReliabilityHandler(d, r.clock)
	worker.RegisterNotificationHandlers(d, usecase.NewNotifier(r.clock))
	return d, worker.NewPushSender(usecase.NewPusher(usecase.PusherDeps{
		DB: r.workerPool, Client: r.push, Signer: pushSigner(t), Logger: r.logger, APIBaseURL: "https://api.schedora.test",
	}), r.logger)
}

// dispatch hands every due event to its handler.
func (r *notifyRig) dispatch(t *testing.T) {
	t.Helper()
	for {
		n, err := r.dispatcher.RunOnce(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
	}
	if n := r.count(t, `SELECT count(*) FROM outbox_events WHERE last_error IS NOT NULL`); n != 0 {
		t.Fatalf("%d events failed: %s", n, r.scan1(t, `SELECT min(event_type || ': ' || last_error) FROM outbox_events WHERE last_error IS NOT NULL`))
	}
}

func (r *notifyRig) sendPushes(t *testing.T) int {
	t.Helper()
	n, err := r.sender.RunOnce(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// work is one round of the worker: events, then pushes.
func (r *notifyRig) work(t *testing.T) {
	t.Helper()
	r.dispatch(t)
	r.sendPushes(t)
}

func (r *notifyRig) reminders(t *testing.T) int {
	t.Helper()
	n, err := worker.SendReminders(context.Background(), r.workerPool)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func subscription(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	enc := base64.RawURLEncoding.EncodeToString
	return map[string]any{
		"endpoint": endpoint, "platform": "android",
		"keys": map[string]any{"p256dh": enc(key.PublicKey().Bytes()), "auth": enc(make([]byte, 16))},
	}
}

// device subscribes a browser and returns its endpoint.
func (h *providerHarness) device(t *testing.T, c caller, name string) string {
	t.Helper()
	endpoint := "https://push.localhost/send/" + name
	status, env := h.do(t, c, http.MethodPost, "/v1/me/push-subscriptions", subscription(t, endpoint))
	if status != http.StatusCreated {
		t.Fatalf("subscribe = %d %+v", status, env.Error)
	}
	return endpoint
}

type inboxJSON struct {
	Items []struct {
		ID        string     `json:"id"`
		Type      string     `json:"type"`
		Title     string     `json:"title"`
		Body      string     `json:"body"`
		DeepLink  string     `json:"deep_link"`
		BookingID *string    `json:"booking_id"`
		Urgent    bool       `json:"urgent"`
		ReadAt    *time.Time `json:"read_at"`
	} `json:"items"`
	NextCursor  *string `json:"next_cursor"`
	UnreadCount int     `json:"unread_count"`
}

func (h *providerHarness) inbox(t *testing.T, c caller, query string) inboxJSON {
	t.Helper()
	var out inboxJSON
	h.must(t, c, http.MethodGet, "/v1/me/notifications"+query, nil, &out)
	return out
}

func (h *providerHarness) expectInbox(t *testing.T, who string, c caller, want ...string) {
	t.Helper()
	got := []string{}
	for _, n := range h.inbox(t, c, "").Items {
		got = append(got, n.Type)
	}
	slices.Reverse(got)
	if !slices.Equal(got, want) {
		t.Errorf("%s was told %v, want %v", who, got, want)
	}
}

func expectTitles(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", what, got, want)
	}
}

func addisTime(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", value, newYork(t))
	if err != nil {
		t.Fatal(err)
	}
	return at.UTC()
}

// S12-T03, S12-T11: who hears what, once each, about a booking's life.
func TestNotifications_EachEventReachesTheRightPeople(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "who-hears")
	desk, _ := r.addMember(t, tn, "receptionist")
	staff, _ := r.addMember(t, tn, "staff")
	c, att := r.newCustomer(t, "Selam")
	phone, laptop := r.device(t, c, "phone"), r.device(t, c, "laptop")

	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
	for who, m := range map[string]caller{"owner": tn.owner, "receptionist": desk, "staff": staff} {
		r.expectInbox(t, who, m, "new_booking")
	}
	expectTitles(t, "phone", r.push.to(phone), "Booking confirmed")
	expectTitles(t, "laptop", r.push.to(laptop), "Booking confirmed")

	// Handling an event again, as after a crash, tells nobody twice.
	r.exec(t, `UPDATE outbox_events SET status = 'pending', processed_at = NULL`)
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
	expectTitles(t, "phone after a replay", r.push.to(phone), "Booking confirmed")

	// The receptionist moves it: everyone who acted knows already.
	r.clock.Advance(time.Minute)
	r.mustMove(t, desk, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "Hana is late"}))
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed", "booking_changed")
	r.expectInbox(t, "receptionist", desk, "new_booking")

	r.clock.Advance(time.Minute)
	r.mustWrite(t, c, cancelPath(b.ID), cancelBody(2, false))
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed", "booking_changed")
	r.expectInbox(t, "owner", tn.owner, "new_booking", "customer_cancelled")
	r.expectInbox(t, "staff", staff, "new_booking", "customer_cancelled")

	in := r.inbox(t, c, "")
	if n := in.Items[0]; n.DeepLink != "/bookings/"+b.ID || n.BookingID == nil || *n.BookingID != b.ID || !n.Urgent {
		t.Errorf("entry = %+v", n)
	}
}

// S12-AC3, AC-032: a cancellation overtakes an older confirmation.
func TestNotifications_CancellationOvertakesALateConfirmation(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "overtake")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")

	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.mustWrite(t, tn.owner, deskPath(tn, b.ID, "cancel"), map[string]any{"expected_version": 1, "reason": "Closed that day"})
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_cancelled")
	expectTitles(t, "phone", r.push.to(phone), "Booking cancelled by the business")

	// The confirmation is in the inbox but its push still waits for a retry.
	second := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "11:00"), nil))
	r.push.answer(phone, http.StatusServiceUnavailable)
	r.work(t)
	r.push.answer(phone, http.StatusCreated)
	r.mustWrite(t, tn.owner, deskPath(tn, second.ID, "cancel"), map[string]any{"expected_version": 1, "reason": "Closed that day"})
	r.clock.Advance(2 * time.Minute)
	r.work(t)
	expectTitles(t, "phone", r.push.to(phone), "Booking cancelled by the business", "Booking confirmed", "Booking cancelled by the business")
}

// S12-AC2, AC-065, AC-066: every device is its own delivery.
func TestPushDelivery_OutcomesPerDevice(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "outcomes")
	c, att := r.newCustomer(t, "Selam")
	good, busy, old := r.device(t, c, "good"), r.device(t, c, "busy"), r.device(t, c, "old")
	r.push.answer(busy, http.StatusServiceUnavailable)
	r.push.answer(old, http.StatusGone)
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)

	status := func(endpoint string) string {
		return r.scan1(t, `SELECT d.status || ' ' || d.attempts FROM push_deliveries d
			JOIN push_subscriptions s ON s.id = d.subscription_id WHERE s.endpoint = $1`, endpoint)
	}
	for endpoint, want := range map[string]string{good: "accepted 1", busy: "pending 1", old: "gone 1"} {
		if got := status(endpoint); got != want {
			t.Errorf("%s = %s, want %s", endpoint, got, want)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM push_subscriptions WHERE deleted_at IS NOT NULL AND endpoint = $1`, old); n != 1 {
		t.Error("a device that is gone was kept")
	}
	rollUp := func() string {
		return r.scan1(t, `SELECT delivery_status FROM notifications WHERE recipient_user_id = $1`, c.userID)
	}
	if got := rollUp(); got != "delivered" {
		t.Errorf("notification = %s, want delivered", got)
	}

	// Only the failing device is tried again, after 1, 5, 15, 30 and 60 minutes.
	if n := r.sendPushes(t); n != 0 {
		t.Errorf("%d pushes before the first wait was over", n)
	}
	for i, wait := range []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour} {
		r.clock.Advance(wait - time.Second)
		if n := r.sendPushes(t); n != 0 {
			t.Errorf("retry %d came early", i+1)
		}
		r.push.answer(busy, []int{429, 500, 0, 503, 502}[i])
		r.clock.Advance(time.Second)
		if n := r.sendPushes(t); n != 1 {
			t.Errorf("retry %d sent %d pushes, want 1", i+1, n)
		}
	}
	if got := status(busy); got != "failed 6" {
		t.Errorf("busy = %s, want failed 6", got)
	}
	if n := len(r.push.to(good)); n != 1 {
		t.Errorf("the good device got %d pushes, want 1", n)
	}
	if n := r.count(t, `SELECT count(*) FROM push_attempts`); n != 8 {
		t.Errorf("attempts = %d, want 8", n)
	}
	if n := r.count(t, `SELECT count(*) FROM push_attempts WHERE http_status IS NULL AND outcome = 'retry'`); n != 1 {
		t.Errorf("attempts without an answer = %d, want 1", n)
	}
	if got := rollUp(); got != "delivered" {
		t.Errorf("notification = %s, want delivered", got)
	}
}

// AC-028, AC-067: a receipt marks the push as shown, and says nothing.
func TestPushReceipt_MarksThePushAsShown(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "receipt")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	msg := r.push.last(t, phone)
	if msg.Tag != b.ID+"-booking_confirmed" || len(msg.options.Topic) != 32 || msg.options.TTL != 24*time.Hour || msg.options.High {
		t.Errorf("push = %+v", msg)
	}
	receipt := func(token string) {
		t.Helper()
		if status, env := r.do(t, anonymous, http.MethodPost, "/v1/push-receipts", map[string]any{"receipt_token": token}); status != http.StatusAccepted || string(env.Data) != "{}" {
			t.Errorf("receipt = %d %s", status, env.Data)
		}
	}
	shown := func() string {
		return r.scan1(t, `SELECT delivery_status FROM notifications WHERE recipient_user_id = $1`, c.userID)
	}
	receipt("made-up")
	receipt(msg.ReceiptToken + "x")
	if got := shown(); got != "delivered" {
		t.Fatalf("status after bad receipts = %s", got)
	}
	receipt(msg.ReceiptToken)
	receipt(msg.ReceiptToken)
	if got := shown(); got != "displayed" {
		t.Errorf("status = %s, want displayed", got)
	}
	status, env := r.do(t, anonymous, http.MethodPost, "/v1/push-receipts", map[string]any{})
	expectError(t, "receipt without a token", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
}

// S12-T05: quiet hours hold what is not urgent until 07:00.
func TestNotifications_QuietHoursHoldWhatCanWait(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "quiet")
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	r.clock.Set(addisTime(t, "2026-06-01 22:00"))
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
	expectTitles(t, "pushes at night", r.push.to(phone))

	r.mustWrite(t, tn.owner, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "Hana is late"}))
	r.work(t)
	expectTitles(t, "urgent push at night", r.push.to(phone), "Your booking has changed")

	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	r.dispatch(t)
	r.clock.Set(addisTime(t, "2026-06-02 06:59"))
	if n := r.sendPushes(t); n != 0 {
		t.Errorf("%d pushes before 07:00", n)
	}
	r.clock.Set(addisTime(t, "2026-06-02 07:00"))
	r.sendPushes(t)
	expectTitles(t, "pushes at 07:00", r.push.to(phone), "Your booking has changed", "Booking confirmed")
}

// S12-AC4 and AC-029: booked at 21:15 for 08:30 the next day.
func TestReminders_BookedLateForTheNextMorning(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "late-booking")
	r.exec(t, `UPDATE schedule_rules SET start_local = '08:00' WHERE staff_id = $1`, tn.staffID)
	c, att := r.newCustomer(t, "Selam")
	r.device(t, c, "phone")
	r.clock.Set(addisTime(t, "2026-06-01 21:15"))
	b := r.mustBook(t, c, bookBody(tn, att, tue(t, "08:30"), nil))
	if got := r.scan1(t, `SELECT string_agg(kind || ' ' || status, ', ' ORDER BY kind) FROM reminders WHERE booking_id = $1`, b.ID); got != "h2 skipped, h24 skipped" {
		t.Fatalf("reminders = %s", got)
	}
	for r.clock.Now().Before(tue(t, "08:30")) {
		r.reminders(t)
		r.clock.Advance(15 * time.Minute)
	}
	r.dispatch(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
}

// AC-027, AC-030, AC-031 and AC-060: reminders are rechecked, confirmed by a
// receipt, and end in a call from the business when no device shows them.
func TestReminders_FromSendingToTheFailedList(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "reminders")
	desk, _ := r.addMember(t, tn, "receptionist")
	staff, _ := r.addMember(t, tn, "staff")
	seen, seenAtt := r.newCustomer(t, "Selam Bekele")
	unseen, unseenAtt := r.newCustomer(t, "Dawit Alemu")
	none, noneAtt := r.newCustomer(t, "Marta Haile")
	seenPhone, unseenPhone := r.device(t, seen, "seen"), r.device(t, unseen, "unseen")
	r.exec(t, `UPDATE attendee_profiles SET phone_e164 = '+251911000001' WHERE id = $1`, unseenAtt)

	first := r.mustBook(t, seen, bookBody(tn, seenAtt, nextTue(t, "09:00"), nil))
	second := r.mustBook(t, unseen, bookBody(tn, unseenAtt, nextTue(t, "10:00"), nil))
	third := r.mustBook(t, none, bookBody(tn, noneAtt, nextTue(t, "11:00"), nil))
	walkIn := r.mustDeskBook(t, desk, tn, deskBody(tn, nextTue(t, "09:00").AddDate(0, 0, 7), map[string]any{"attendee": map[string]any{"display_name": "Walk-in"}}))
	r.dispatch(t)
	r.sendPushes(t)

	if n := r.reminders(t); n != 0 {
		t.Fatalf("%d reminders were due a week early", n)
	}
	r.clock.Set(nextTue(t, "09:00").Add(-24 * time.Hour))
	if n := r.reminders(t); n != 1 {
		t.Fatalf("due reminders = %d, want 1", n)
	}
	r.work(t)
	msg := r.push.last(t, seenPhone)
	if msg.Title != "Appointment tomorrow at 9:00 AM EDT" || !msg.options.High || msg.options.TTL != 24*time.Hour {
		t.Errorf("reminder = %+v", msg)
	}
	// The push opens the booking without a sign-in; the inbox does not carry
	// the link, and the link works.
	token, ok := strings.CutPrefix(msg.DeepLink, "/m/")
	if !ok {
		t.Fatalf("deep link = %s", msg.DeepLink)
	}
	r.must(t, anonymous, http.MethodGet, managePath(token, ""), nil, nil)
	if in := r.inbox(t, seen, ""); in.Items[0].DeepLink != "/bookings/"+first.ID {
		t.Errorf("inbox link = %s", in.Items[0].DeepLink)
	}
	r.must(t, anonymous, http.MethodPost, "/v1/push-receipts", map[string]any{"receipt_token": msg.ReceiptToken}, nil)

	r.clock.Set(nextTue(t, "11:00").Add(-24 * time.Hour))
	if n := r.reminders(t); n != 2 {
		t.Fatalf("due reminders = %d, want 2", n)
	}
	r.work(t) // the reminders
	r.work(t) // what the desk hears about them
	expectTitles(t, "unseen", r.push.to(unseenPhone), "Booking confirmed", "Appointment tomorrow at 10:00 AM EDT")
	// Nobody can see it without a device, so the desk knows at once.
	r.expectInbox(t, "desk", desk, "new_booking", "new_booking", "new_booking", "reminder_undelivered")

	check := func(want int) {
		t.Helper()
		n, err := worker.CheckReceipts(context.Background(), r.workerPool)
		if err != nil || n != want {
			t.Fatalf("receipt check = %d, %v; want %d", n, err, want)
		}
	}
	r.clock.Advance(29 * time.Minute)
	check(0)
	r.clock.Advance(time.Minute)
	check(1)
	check(0)
	r.work(t)
	r.expectInbox(t, "desk", desk, "new_booking", "new_booking", "new_booking", "reminder_undelivered", "reminder_undelivered")
	r.expectInbox(t, "staff", staff, "new_booking", "new_booking", "new_booking", "new_booking")

	type failures struct {
		Items []struct {
			BookingID string  `json:"booking_id"`
			FirstName string  `json:"customer_first_name"`
			Phone     *string `json:"customer_phone_e164"`
			Type      string  `json:"type"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	list := func(query string) failures {
		t.Helper()
		var out failures
		r.must(t, desk, http.MethodGet, "/v1/providers/"+tn.providerID+"/notification-failures"+query, nil, &out)
		return out
	}
	got := list("")
	if len(got.Items) != 2 || got.NextCursor != nil {
		t.Fatalf("failures = %+v", got)
	}
	byBooking := map[string]string{}
	for _, f := range got.Items {
		byBooking[f.BookingID] = f.FirstName + " " + f.Type
	}
	if byBooking[second.ID] != "Dawit reminder_24h" || byBooking[third.ID] != "Marta reminder_24h" {
		t.Errorf("failures = %v", byBooking)
	}
	page := list("?limit=1")
	if len(page.Items) != 1 || page.NextCursor == nil {
		t.Fatalf("first page = %+v", page)
	}
	if rest := list("?limit=1&cursor=" + *page.NextCursor); len(rest.Items) != 1 || rest.Items[0].BookingID == page.Items[0].BookingID || rest.NextCursor != nil {
		t.Errorf("second page = %+v", rest)
	}
	status, env := r.do(t, desk, http.MethodGet, "/v1/providers/"+tn.providerID+"/notification-failures?cursor=nonsense", nil)
	expectError(t, "bad cursor", status, env, http.StatusBadRequest, "VALIDATION_FAILED")

	// The calendar carries the same two facts.
	var cal struct {
		Items []struct {
			ID          string `json:"id"`
			Undelivered bool   `json:"reminder_undelivered"`
			Unreachable bool   `json:"customer_unreachable"`
		} `json:"items"`
	}
	day := nextTue(t, "09:00").Format(time.DateOnly)
	r.must(t, desk, http.MethodGet, "/v1/providers/"+tn.providerID+"/calendar?from="+day+"&to="+nextTue(t, "09:00").AddDate(0, 0, 7).Format(time.DateOnly), nil, &cal)
	flags := map[string]string{}
	for _, it := range cal.Items {
		flags[it.ID] = fmt.Sprint(it.Undelivered, it.Unreachable)
	}
	for bookingID, want := range map[string]string{first.ID: "false false", second.ID: "true false", third.ID: "true true", walkIn.Booking.ID: "false false"} {
		if flags[bookingID] != want {
			t.Errorf("flags of %s = %s, want %s", bookingID, flags[bookingID], want)
		}
	}

	// A receipt that comes late still counts.
	r.must(t, anonymous, http.MethodPost, "/v1/push-receipts", map[string]any{"receipt_token": r.push.last(t, unseenPhone).ReceiptToken}, nil)
	if got := list(""); len(got.Items) != 1 || got.Items[0].BookingID != third.ID {
		t.Errorf("failures after a late receipt = %+v", got)
	}

	// A cancelled booking gets no 2 hour reminder.
	r.mustWrite(t, tn.owner, deskPath(tn, second.ID, "cancel"), map[string]any{"expected_version": 1, "reason": "Closed"})
	r.clock.Set(nextTue(t, "08:00"))
	r.reminders(t)
	if n := r.count(t, `SELECT count(*) FROM reminders WHERE booking_id = $1 AND kind = 'h2' AND status = 'cancelled'`, second.ID); n != 1 {
		t.Error("the reminder of a cancelled booking was not cancelled")
	}
}

// AC-033: messages about sensitive services name nothing.
func TestNotifications_SensitiveServicesAreDiscreet(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "discreet")
	r.exec(t, `UPDATE services SET sensitive = true WHERE id = $1`, tn.serviceID)
	c, att := r.newCustomer(t, "Selam")
	phone := r.device(t, c, "phone")
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	msg := r.push.last(t, phone)
	for _, secret := range []string{"Haircut", "Business", "Hana", "Selam"} {
		if strings.Contains(msg.Title+msg.Body, secret) {
			t.Errorf("push names %q: %q %q", secret, msg.Title, msg.Body)
		}
	}
}

type actionJSON struct {
	BookingID string `json:"booking_id"`
	Status    string `json:"status"`
}

// AC-059, S12-T09 and S12-AC5: answering a request from its notification.
func TestNotificationAction_AnswersTheRequestOnce(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "actions")
	r.approvalMode(t, tn)
	desk, membership := r.addMember(t, tn, "receptionist")
	c, att := r.newCustomer(t, "Selam")
	ownerPhone, deskPhone := r.device(t, tn.owner, "owner"), r.device(t, desk, "desk")

	hours := []string{"09:00", "10:00", "11:00"}
	request := func() (string, string, string) {
		t.Helper()
		b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, hours[0]), nil))
		hours = hours[1:]
		r.work(t)
		path := func(phone string) string {
			msg := r.push.last(t, phone)
			if len(msg.Actions) != 2 || msg.Actions[0].Action != "approve" || msg.Actions[1].Action != "decline" || !msg.options.High {
				t.Fatalf("request push = %+v", msg)
			}
			p, ok := strings.CutPrefix(msg.Actions[0].URL, "https://api.schedora.test")
			if !ok || strings.Contains(p, b.ID) {
				t.Fatalf("action URL = %s", msg.Actions[0].URL)
			}
			return p
		}
		return b.ID, path(ownerPhone), path(deskPhone)
	}
	act := func(path, action string) (int, envelope) {
		t.Helper()
		return r.do(t, anonymous, http.MethodPost, path, map[string]any{"action": action})
	}
	session := func(checked time.Time) {
		r.exec(t, `DELETE FROM sessions WHERE user_id = $1`, tn.owner.userID)
		r.exec(t, `INSERT INTO sessions (id, user_id, refresh_token_hash, device_label, ip_prefix, mfa_verified_at, created_at, last_used_at, expires_at)
			VALUES ($1, $2, $3, 'Phone', '10.0.0.0/24', $4, $4, $4, $5)`, id.NewUUID(), tn.owner.userID, []byte(id.NewUUID()), checked, r.clock.Now().Add(24*time.Hour))
	}

	bookingID, ownerPath, deskAction := request()
	status, env := act(ownerPath, "approve")
	expectError(t, "owner without a check", status, env, http.StatusUnauthorized, "MFA_REQUIRED")
	session(r.clock.Now().Add(-12*time.Hour - time.Second))
	status, env = act(ownerPath, "approve")
	expectError(t, "owner with an old check", status, env, http.StatusUnauthorized, "MFA_REQUIRED")
	status, env = act(deskAction, "reschedule")
	expectError(t, "unknown action", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = act("/v1/notification-actions/unknown", "approve")
	expectError(t, "unknown token", status, env, http.StatusNotFound, "NOT_FOUND")

	status, env = act(deskAction, "approve")
	var out actionJSON
	if status != http.StatusOK || json.Unmarshal(env.Data, &out) != nil || out.BookingID != bookingID || out.Status != "confirmed" {
		t.Fatalf("approve = %d %s %+v", status, env.Data, env.Error)
	}
	r.expectMove(t, bookingID, "approved", "receptionist", "booking.approved", "pending", "confirmed", 2)
	status, env = act(deskAction, "decline")
	expectError(t, "second use", status, env, http.StatusGone, "ACTION_LINK_EXPIRED")
	session(r.clock.Now().Add(-11 * time.Hour))
	status, env = act(ownerPath, "approve")
	expectError(t, "answered by someone else", status, env, http.StatusConflict, "INVALID_TRANSITION")

	bookingID, ownerPath, _ = request()
	if status, env = act(ownerPath, "decline"); status != http.StatusOK {
		t.Fatalf("decline = %d %+v", status, env.Error)
	}
	if got := r.scan1(t, `SELECT reason FROM booking_history WHERE booking_id = $1 AND action = 'declined'`, bookingID); got != "Declined from notification" {
		t.Errorf("reason = %q", got)
	}

	_, ownerPath, deskAction = request()
	r.must(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/members/"+membership, nil, nil)
	status, env = act(deskAction, "approve")
	expectError(t, "removed member", status, env, http.StatusNotFound, "NOT_FOUND")
	r.clock.Advance(15 * time.Minute)
	status, env = act(ownerPath, "approve")
	expectError(t, "after 15 minutes", status, env, http.StatusGone, "ACTION_LINK_EXPIRED")
}

// S12-T08: the inbox belongs to one person.
func TestInbox_PagesUnreadAndReading(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "inbox")
	r.exec(t, `UPDATE providers SET max_future_bookings_per_customer = 9 WHERE id = $1`, tn.providerID)
	c, att := r.newCustomer(t, "Selam")
	other, _ := r.newCustomer(t, "Other")
	for _, at := range []string{"09:00", "10:00", "11:00"} {
		r.mustBook(t, c, bookBody(tn, att, nextTue(t, at), nil))
		r.dispatch(t)
		r.clock.Advance(time.Minute)
	}
	first := r.inbox(t, c, "?limit=2")
	if len(first.Items) != 2 || first.NextCursor == nil || first.UnreadCount != 3 {
		t.Fatalf("first page = %+v", first)
	}
	rest := r.inbox(t, c, "?limit=2&cursor="+*first.NextCursor)
	if len(rest.Items) != 1 || rest.NextCursor != nil || rest.Items[0].ID == first.Items[1].ID {
		t.Fatalf("second page = %+v", rest)
	}
	read := "/v1/me/notifications/" + first.Items[0].ID + "/read"
	status, env := r.do(t, other, http.MethodPost, read, nil)
	expectError(t, "somebody else's", status, env, http.StatusNotFound, "NOT_FOUND")
	r.must(t, c, http.MethodPost, read, nil, nil)
	r.must(t, c, http.MethodPost, read, nil, nil)
	if in := r.inbox(t, c, "?unread_only=true"); len(in.Items) != 2 || in.UnreadCount != 2 {
		t.Errorf("unread = %+v", in)
	}
	var all struct {
		Updated int `json:"updated"`
	}
	r.must(t, c, http.MethodPost, "/v1/me/notifications/read-all", nil, &all)
	if in := r.inbox(t, c, ""); all.Updated != 2 || in.UnreadCount != 0 || len(in.Items) != 3 {
		t.Errorf("read all = %+v, inbox %+v", all, in)
	}
	if in := r.inbox(t, other, ""); len(in.Items) != 0 || in.UnreadCount != 0 {
		t.Errorf("other's inbox = %+v", in)
	}
	for _, q := range []string{"?cursor=x", "?limit=0", "?limit=51"} {
		status, env := r.do(t, c, http.MethodGet, "/v1/me/notifications"+q, nil)
		expectError(t, q, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	for _, rt := range [][2]string{
		{http.MethodGet, "/v1/me/notifications"}, {http.MethodPost, read}, {http.MethodPost, "/v1/me/notifications/read-all"},
		{http.MethodPost, "/v1/me/push-subscriptions"}, {http.MethodDelete, "/v1/me/push-subscriptions/psb_x"},
	} {
		status, env := r.do(t, anonymous, rt[0], rt[1], map[string]any{})
		expectError(t, "anonymous "+rt[1], status, env, http.StatusUnauthorized, "UNAUTHENTICATED")
	}
}

func TestPushSubscriptions_BelongToWhoeverIsSignedIn(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "devices")
	c, att := r.newCustomer(t, "Selam")
	next, _ := r.newCustomer(t, "Next")
	const path = "/v1/me/push-subscriptions"

	var key struct {
		Key string `json:"key"`
	}
	r.must(t, anonymous, http.MethodGet, "/v1/push/vapid-public-key", nil, &key)
	if key.Key != "test-key" {
		t.Errorf("key = %q", key.Key)
	}
	good := subscription(t, "https://push.localhost/send/a")
	for field, change := range map[string]map[string]any{
		"endpoint": {"endpoint": "https://169.254.169.254/latest"},
		"keys":     {"keys": map[string]any{"p256dh": "AAAA", "auth": "AAAA"}},
		"platform": {"platform": "fridge"},
	} {
		body := map[string]any{"endpoint": good["endpoint"], "keys": good["keys"], "platform": good["platform"]}
		for k, v := range change {
			body[k] = v
		}
		status, env := r.do(t, c, http.MethodPost, path, body)
		expectError(t, field, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
		if fieldsOf(t, env)[field] == nil {
			t.Errorf("%s: fields = %v", field, fieldsOf(t, env))
		}
	}

	var saved, again idOnly
	r.must(t, c, http.MethodPost, path, good, &saved)
	status, env := r.do(t, c, http.MethodPost, path, good)
	if _ = json.Unmarshal(env.Data, &again); status != http.StatusOK || again != saved {
		t.Errorf("same browser again = %d %+v", status, again)
	}

	// Another account signs in on the browser: what was on its way to the
	// first one is not shown to the second.
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.dispatch(t)
	r.must(t, next, http.MethodPost, path, good, &again)
	r.sendPushes(t)
	if again != saved || len(r.push.to("https://push.localhost/send/a")) != 0 {
		t.Errorf("a push for the previous account was shown to the next one")
	}
	status, env = r.do(t, c, http.MethodDelete, path+"/"+saved.ID, nil)
	expectError(t, "a browser that moved away", status, env, http.StatusNotFound, "NOT_FOUND")
	r.must(t, next, http.MethodDelete, path+"/"+saved.ID, nil, nil)
	status, env = r.do(t, next, http.MethodDelete, path+"/"+saved.ID, nil)
	expectError(t, "twice", status, env, http.StatusNotFound, "NOT_FOUND")

	for i := range 12 {
		r.clock.Advance(time.Second)
		r.device(t, c, fmt.Sprintf("many-%02d", i))
	}
	if got := r.scan1(t, `SELECT count(*) || ' ' || min(endpoint) FROM push_subscriptions WHERE user_id = $1 AND deleted_at IS NULL`, c.userID); got != "10 https://push.localhost/send/many-02" {
		t.Errorf("devices = %s", got)
	}
}

// A lost phone that is signed out from another device gets nothing any more,
// neither what is on its way nor what comes later.
func TestPushSubscriptions_EndWithTheirSession(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "lost-phone")
	r.exec(t, `UPDATE providers SET max_future_bookings_per_customer = 9 WHERE id = $1`, tn.providerID)
	c, att := r.newCustomer(t, "Selam")
	signIn := func(name string) (caller, string) {
		on := caller{userID: c.userID, session: id.NewUUID()}
		r.exec(t, `INSERT INTO sessions (id, user_id, refresh_token_hash, device_label, ip_prefix, created_at, last_used_at, expires_at)
			VALUES ($1, $2, $3, $4, '10.0.0.0/24', $5, $5, $6)`, on.session, c.userID, []byte(on.session), name, r.clock.Now(), r.clock.Now().Add(24*time.Hour))
		return on, r.device(t, on, name)
	}
	lost, lostPhone := signIn("lost")
	_, kept := signIn("kept")
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.dispatch(t)
	r.exec(t, `UPDATE sessions SET revoked_at = $2 WHERE id = $1`, lost.session, r.clock.Now())
	r.sendPushes(t)
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "11:00"), nil))
	r.work(t)
	expectTitles(t, "lost phone", r.push.to(lostPhone))
	expectTitles(t, "other phone", r.push.to(kept), "Booking confirmed", "Booking confirmed")
}

// S12-T01: rows stay with the people they belong to, whatever the query asks.
func TestNotificationsRLS(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn, rival := r.bookableTenant(t, "rls-a"), r.bookableTenant(t, "rls-b")
	c, att := r.newCustomer(t, "Selam")
	r.device(t, c, "phone")
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	count := func(scope repository.Scope, table string) (n int, err error) {
		err = r.db.InTx(context.Background(), scope, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&n)
		})
		return n, err
	}
	customer := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.userID}
	owner := repository.Scope{Kind: repository.ScopeProvider, UserID: tn.owner.userID, ProviderID: tn.providerID}
	other := repository.Scope{Kind: repository.ScopeProvider, UserID: rival.owner.userID, ProviderID: rival.providerID}
	staff := owner
	staff.StaffID = tn.staffID
	for _, tc := range []struct {
		who   string
		scope repository.Scope
		table string
		want  int
	}{
		{"customer", customer, "notifications", 1},
		{"business", owner, "notifications", 1}, // the customer's message, for the failed list
		{"another business", other, "notifications", 0},
		{"staff", staff, "notifications", 0},
		{"public", repository.Scope{Kind: repository.ScopePublic}, "notifications", 0},
		{"customer", customer, "push_subscriptions", 1},
		{"business", owner, "push_subscriptions", 0},
	} {
		if n, err := count(tc.scope, tc.table); err != nil || n != tc.want {
			t.Errorf("%s reads %d %s (%v), want %d", tc.who, n, tc.table, err, tc.want)
		}
	}
	for _, table := range []string{"push_deliveries", "push_attempts"} {
		if _, err := count(customer, table); err == nil {
			t.Errorf("the API role reads %s", table)
		}
	}
}

func TestNotificationRateLimits_NameRealRoutes(t *testing.T) {
	t.Parallel()
	for route := range deliveryhttp.NotificationRateLimits() {
		if !strings.HasPrefix(route, "POST /v1/") {
			t.Errorf("unexpected route %s", route)
		}
	}
}

// AC-067, S12-T03: several workers at once tell everybody exactly once.
func TestConcurrencyNotifications_WorkersSendOnce(t *testing.T) {
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "workers")
	const n = 6
	phones := make([]string, n)
	for i := range n {
		c, att := r.newCustomer(t, fmt.Sprintf("Customer %d", i))
		phones[i] = r.device(t, c, fmt.Sprintf("phone-%d", i))
		r.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00").AddDate(0, 0, 7*i), nil))
	}
	run := func(fn func(d *worker.OutboxDispatcher, s *worker.PushSender) error) {
		t.Helper()
		var wg sync.WaitGroup
		errs := make([]error, 4)
		for i := range errs {
			d, s := r.newWorker(t)
			wg.Go(func() { errs[i] = fn(d, s) })
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	run(func(d *worker.OutboxDispatcher, _ *worker.PushSender) error {
		_, err := d.RunOnce(context.Background())
		return err
	})
	r.dispatch(t)
	run(func(_ *worker.OutboxDispatcher, s *worker.PushSender) error {
		_, err := s.RunOnce(context.Background())
		return err
	})
	for _, phone := range phones {
		expectTitles(t, phone, r.push.to(phone), "Booking confirmed")
	}
	if got := r.count(t, `SELECT count(*) FROM notifications`); got != 2*n {
		t.Errorf("notifications = %d, want %d", got, 2*n)
	}

	r.clock.Set(nextTue(t, "09:00").Add(-24 * time.Hour))
	run(func(*worker.OutboxDispatcher, *worker.PushSender) error {
		_, err := worker.SendReminders(context.Background(), r.workerPool)
		return err
	})
	if got := r.count(t, `SELECT count(*) FROM outbox_events WHERE event_type = 'reminder.h24'`); got != 1 {
		t.Errorf("reminder events = %d, want 1", got)
	}
}

// One token and one booking: five taps on either button give one answer.
func TestConcurrencyNotificationAction_OneAnswer(t *testing.T) {
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "taps")
	r.approvalMode(t, tn)
	desk, _ := r.addMember(t, tn, "receptionist")
	phone := r.device(t, desk, "desk")
	c, att := r.newCustomer(t, "Selam")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.work(t)
	url := strings.TrimPrefix(r.push.last(t, phone).Actions[0].URL, "https://api.schedora.test")
	got := tallyOK(fire(10, func(i int) (int, envelope) {
		return r.do(t, anonymous, http.MethodPost, url, map[string]any{"action": []string{"approve", "decline"}[i%2]})
	}))
	if got["ok"] != 1 || got["410 ACTION_LINK_EXPIRED"] != 9 {
		t.Errorf("answers = %v, want one success and nine expired links", got)
	}
	if n := r.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action IN ('approved', 'declined')`, b.ID); n != 1 {
		t.Errorf("answers in the history = %d, want 1", n)
	}
}

// Two accounts on one browser, and a receipt against the sender's own record.
func TestConcurrencyPush_ReceiptWhileRecording(t *testing.T) {
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "receipt-race")
	c, att := r.newCustomer(t, "Selam")
	for i := range 8 {
		r.device(t, c, fmt.Sprintf("d-%d", i))
	}
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.dispatch(t)
	signer := pushSigner(t)
	rows, err := r.ownerPool.Query(context.Background(), `SELECT id FROM push_deliveries`)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) != 8 {
		t.Fatalf("deliveries = %v, %v", ids, err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := r.sender.RunOnce(context.Background()); err != nil {
			t.Error(err)
		}
	})
	for _, deliveryID := range ids {
		wg.Go(func() {
			token := signer.Receipt(deliveryID, r.clock.Now().Add(time.Hour))
			if status, _ := r.do(t, anonymous, http.MethodPost, "/v1/push-receipts", map[string]any{"receipt_token": token}); status != http.StatusAccepted {
				t.Errorf("receipt = %d", status)
			}
		})
	}
	wg.Wait()
	if n := r.count(t, `SELECT count(*) FROM push_deliveries WHERE status = 'displayed'`); n != 8 {
		t.Errorf("displayed = %d, want 8", n)
	}
	if got := r.scan1(t, `SELECT delivery_status FROM notifications WHERE recipient_user_id = $1`, c.userID); got != "displayed" {
		t.Errorf("notification = %s, want displayed", got)
	}
}
