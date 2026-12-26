package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/jackc/pgx/v5"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
)

type movedJSON struct {
	lifecycleJSON
	Policy struct {
		ReschedulesLeft int        `json:"reschedules_left"`
		FreeCancelUntil *time.Time `json:"free_cancel_until"`
	} `json:"policy"`
}

func reschedulePath(bookingID string) string { return "/v1/bookings/" + bookingID + "/reschedule" }

func moveBody(version int, start time.Time, change map[string]any) map[string]any {
	body := map[string]any{"expected_version": version, "start": start.Format(time.RFC3339)}
	maps.Copy(body, change)
	return body
}

func (h *providerHarness) mustMove(t *testing.T, c caller, path string, body map[string]any) movedJSON {
	t.Helper()
	status, env := h.write(t, c, path, body)
	if status != http.StatusOK {
		t.Fatalf("POST %s = %d %+v", path, status, env.Error)
	}
	var b movedJSON
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// expectScheduled checks that exactly the reminders of start are planned.
func (h *providerHarness) expectScheduled(t *testing.T, bookingID string, start time.Time) {
	t.Helper()
	if n := h.count(t, `SELECT count(*) FROM reminders WHERE booking_id = $1 AND status = 'scheduled' AND appointment_start = $2`, bookingID, start); n != 2 {
		t.Errorf("reminders for %s = %d, want 2", start, n)
	}
	if n := h.count(t, `SELECT count(*) FROM reminders WHERE booking_id = $1 AND status = 'scheduled'`, bookingID); n != 2 {
		t.Errorf("scheduled reminders = %d, want 2", n)
	}
}

// link gives a booking's live manage token a known value.
func (h *providerHarness) link(t *testing.T, bookingID string) string {
	t.Helper()
	token, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		t.Fatal(err)
	}
	h.exec(t, `UPDATE manage_tokens SET token_hash = $2 WHERE booking_id = $1 AND consumed_at IS NULL`, bookingID, hash)
	return token
}

func managePath(token, action string) string {
	return strings.TrimSuffix("/v1/manage/"+token+"/"+action, "/")
}

// S09-T02, AC-023 and S09-AC5.
func TestReschedule_MovesTheBookingUntilTheLimit(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "move")
	c, att := h.newCustomer(t, "Selam")
	other, otherAtt := h.newCustomer(t, "Other")
	from, to := nextTue(t, "10:00"), nextTue(t, "11:00")
	b := h.mustBook(t, c, bookBody(tn, att, from, nil))
	old := h.link(t, b.ID)
	h.exec(t, `UPDATE bookings SET free_cancel_until = lower(appointment_during) WHERE id = $1`, b.ID)

	got := h.mustMove(t, c, reschedulePath(b.ID), moveBody(1, to, nil))
	if got.ID != b.ID || got.Version != 2 || got.Status != "confirmed" || !got.Appointment.Start.Equal(to) ||
		!got.Appointment.End.Equal(to.Add(45*time.Minute)) || got.Staff.ID != tn.staffID ||
		got.Policy.ReschedulesLeft != 1 || got.Policy.FreeCancelUntil != nil {
		t.Fatalf("moved booking = %+v", got)
	}
	h.expectScheduled(t, b.ID, to)
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'rescheduled' AND actor_role = 'customer'
		AND actor_user_id = $2 AND (before ->> 'start')::timestamptz = $3 AND (after ->> 'start')::timestamptz = $4`, b.ID, c.userID, from, to); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = 'booking.rescheduled' AND aggregate_version = 2`, b.ID); n != 1 {
		t.Errorf("events = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL AND expires_at = $2`, b.ID, to); n != 1 {
		t.Error("no live manage token for the new time")
	}
	status, env := h.do(t, anonymous, http.MethodGet, managePath(old, ""), nil)
	expectError(t, "old link", status, env, 410, "MANAGE_LINK_EXPIRED")

	// The old time is free again, and moving back revives its reminders.
	taken := h.mustBook(t, other, bookBody(tn, otherAtt, from, nil))
	h.mustWrite(t, other, cancelPath(taken.ID), cancelBody(1, false))
	h.mustMove(t, c, reschedulePath(b.ID), moveBody(2, from, nil))
	h.expectScheduled(t, b.ID, from)

	status, env = h.write(t, c, reschedulePath(b.ID), moveBody(3, to, nil))
	expectError(t, "third move", status, env, 422, "RESCHEDULE_LIMIT_REACHED")
	h.expectNoDoubleBooking(t)
}

func TestReschedule_RefusalsLeaveTheBookingAsItWas(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "refuse")
	second := h.setupTenant(t, "refuse-b")
	h.verify(t, second)
	for wd := range 7 {
		h.addRule(t, second, "", wd, "08:00", "20:00")
	}
	h.addRule(t, second, second.staffID, 1, "09:00", "12:00")
	c, att := h.newCustomer(t, "Selam")
	other, otherAtt := h.newCustomer(t, "Other")
	stranger, _ := h.newCustomer(t, "Stranger")
	from := nextTue(t, "10:00")
	b := h.mustBook(t, c, bookBody(tn, att, from, nil))
	h.mustBook(t, other, bookBody(tn, otherAtt, nextTue(t, "11:00"), nil))
	mine := h.mustBook(t, c, bookBody(second, att, nextTue(t, "09:00"), nil))
	var idle idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff", map[string]any{"display_name": "Idle"}, &idle)

	free := nextTue(t, "10:15")
	set := func(sql string) func() { return func() { h.exec(t, sql, tn.providerID) } }
	tests := []struct {
		name   string
		who    caller
		body   map[string]any
		before func()
		status int
		code   string
	}{
		{"stale version", c, moveBody(2, free, nil), nil, 409, "BOOKING_CHANGED"},
		{"taken", c, moveBody(1, nextTue(t, "11:15"), nil), nil, 409, "SLOT_UNAVAILABLE"},
		{"own booking elsewhere", c, moveBody(1, nextTue(t, "09:15"), nil), nil, 409, "ATTENDEE_OVERLAP"},
		{"runs past closing", c, moveBody(1, nextTue(t, "11:30"), nil), nil, 422, "OUTSIDE_WORKING_HOURS"},
		{"closed", c, moveBody(1, nextTue(t, "13:00"), nil), nil, 422, "OUTSIDE_WORKING_HOURS"},
		{"idle staff", c, moveBody(1, free, map[string]any{"staff_id": idle.ID}), nil, 422, "STAFF_NOT_ELIGIBLE"},
		{"unknown staff", c, moveBody(1, free, map[string]any{"staff_id": id.New(id.Staff)}), nil, 422, "STAFF_NOT_ELIGIBLE"},
		{"same time", c, moveBody(1, from, nil), nil, 400, "VALIDATION_FAILED"},
		{"seconds", c, moveBody(1, free.Add(time.Second), nil), nil, 400, "VALIDATION_FAILED"},
		{"a stranger", stranger, moveBody(1, free, nil), nil, 404, "NOT_FOUND"},
		{"the owner on the customer's route", tn.owner, moveBody(1, free, nil), nil, 404, "NOT_FOUND"},
		{"too soon", c, moveBody(1, free, nil), func() {
			h.clock.Set(from.Add(-48 * time.Hour))
			set(`UPDATE providers SET min_notice_minutes = 4320 WHERE id = $1`)()
		}, 422, "NOTICE_TOO_SHORT"},
		{"too far", c, moveBody(1, free, nil), set(`UPDATE providers SET min_notice_minutes = 0, max_advance_days = 1 WHERE id = $1`), 422, "BEYOND_MAX_ADVANCE"},
		{"after the cutoff", c, moveBody(1, free, nil), func() { h.clock.Set(from.Add(-24*time.Hour + time.Second)) }, 422, "RESCHEDULE_CUTOFF_PASSED"},
		{"started", c, moveBody(1, free, nil), func() { h.clock.Set(from) }, 409, "INVALID_TRANSITION"},
	}
	for _, tt := range tests {
		if tt.before != nil {
			tt.before()
		}
		status, env := h.write(t, tt.who, reschedulePath(b.ID), tt.body)
		expectError(t, tt.name, status, env, tt.status, tt.code)
		switch tt.code {
		case "BOOKING_CHANGED":
			current, _ := errDetails(env)["current"].(map[string]any)
			if current["id"] != b.ID || current["version"] != float64(1) {
				t.Errorf("%s: current = %v", tt.name, current)
			}
		case "ATTENDEE_OVERLAP":
			if errDetails(env)["booking_id"] != mine.ID {
				t.Errorf("%s: details = %v", tt.name, errDetails(env))
			}
		}
	}
	status, env := h.do(t, c, http.MethodPost, reschedulePath(b.ID), moveBody(1, free, nil))
	expectError(t, "without a key", status, env, 400, "IDEMPOTENCY_KEY_REQUIRED")
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND version = 1 AND reschedule_count = 0 AND lower(appointment_during) = $2`, b.ID, from); n != 1 {
		t.Error("a refused reschedule changed the booking")
	}
	if n := h.count(t, `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL`, b.ID); n != 1 {
		t.Error("a refused reschedule used up the manage link")
	}
}

func TestReschedule_RequestsAreFixed(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "fixed")
	h.approvalMode(t, tn)
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	status, env := h.write(t, c, reschedulePath(b.ID), moveBody(1, nextTue(t, "11:00"), nil))
	expectError(t, "customer", status, env, 409, "INVALID_TRANSITION")
	status, env = h.write(t, tn.owner, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "x"}))
	expectError(t, "business", status, env, 409, "INVALID_TRANSITION")
}

// S09-T03 and S09-AC2.
func TestRescheduleByBusiness_LetsTheCustomerCancelForFree(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "desk-move")
	staffIDs := h.addStaff(t, tn, 1)
	receptionist, _ := h.addMember(t, tn, "receptionist")
	staff, _ := h.addMember(t, tn, "staff")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), map[string]any{"staff_id": tn.staffID}))
	other := staffIDs[slices.IndexFunc(staffIDs, func(s string) bool { return s != tn.staffID })]
	old := h.link(t, b.ID)
	h.exec(t, `UPDATE bookings SET reschedule_count = 2 WHERE id = $1`, b.ID)
	path := deskPath(tn, b.ID, "reschedule")

	// Past the customer's cutoff and limit: neither binds the business.
	h.clock.Set(nextTue(t, "09:00"))
	to := nextTue(t, "11:00")
	for name, bad := range map[string]map[string]any{
		"no reason":    moveBody(1, to, nil),
		"blank reason": moveBody(1, to, map[string]any{"reason": "  "}),
		"over already": moveBody(1, nextTue(t, "08:00"), map[string]any{"reason": "x"}),
	} {
		status, env := h.write(t, receptionist, path, bad)
		expectError(t, name, status, env, 400, "VALIDATION_FAILED")
	}
	status, env := h.write(t, staff, path, moveBody(1, to, map[string]any{"reason": "x"}))
	expectError(t, "staff", status, env, 404, "NOT_FOUND")

	got := h.mustMove(t, receptionist, path, moveBody(1, to, map[string]any{"staff_id": other, "reason": "Hana is ill"}))
	if got.Version != 2 || got.Staff.ID != other || !got.Appointment.Start.Equal(to) || got.Policy.ReschedulesLeft != 0 ||
		got.Policy.FreeCancelUntil == nil || !got.Policy.FreeCancelUntil.Equal(to) {
		t.Fatalf("moved booking = %+v", got)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings b JOIN staff s ON s.id = b.staff_id
		WHERE b.id = $1 AND b.operational ->> 'staff_name' = s.display_name AND b.reschedule_count = 2`, b.ID); n != 1 {
		t.Error("operational data does not name the new staff member, or the limit was used")
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'rescheduled' AND actor_role = 'receptionist' AND reason = 'Hana is ill'`, b.ID); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	status, env = h.do(t, anonymous, http.MethodGet, managePath(old, ""), nil)
	expectError(t, "old link", status, env, 410, "MANAGE_LINK_EXPIRED")
	h.must(t, anonymous, http.MethodGet, managePath(h.link(t, b.ID), ""), nil, nil)

	// After hours needs a reason, which stays with the business.
	late := nextTue(t, "18:00")
	status, env = h.write(t, receptionist, path, moveBody(2, late, map[string]any{"reason": "x"}))
	expectError(t, "after hours", status, env, 422, "OUTSIDE_WORKING_HOURS")
	h.mustMove(t, receptionist, path, moveBody(2, late, map[string]any{"reason": "Power cut", "override_reason": "Owner agreed"}))
	if n := h.count(t, `SELECT count(*) FROM audit_log WHERE action = 'booking.after_hours' AND target_id = $1 AND after ->> 'override_reason' = 'Owner agreed'`, b.ID); n != 1 {
		t.Errorf("audit rows = %d", n)
	}
	var history items[json.RawMessage]
	h.must(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/history", nil, &history)
	if raw := fmt.Sprintf("%s", history.Items); strings.Contains(raw, "Owner agreed") || !strings.Contains(raw, "Power cut") {
		t.Errorf("customer's history = %s", raw)
	}
	// Back inside working hours the after-hours reason goes.
	h.mustMove(t, receptionist, path, moveBody(3, to, map[string]any{"reason": "x"}))
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND override_reason IS NULL`, b.ID); n != 1 {
		t.Error("the after-hours reason outlived the after-hours time")
	}
	if done := h.mustWrite(t, c, cancelPath(b.ID), cancelBody(4, false)); done.Status != "cancelled" {
		t.Fatalf("cancelled = %+v", done)
	}
	if n := h.count(t, `SELECT count(*) FROM strikes`); n != 0 {
		t.Error("a free cancellation cost a strike")
	}
}

type managedJSON struct {
	Version         int    `json:"version"`
	Status          string `json:"status"`
	ReschedulesLeft int    `json:"reschedules_left"`
	NewManageURL    string `json:"new_manage_url"`
	Appointment     struct {
		Start time.Time `json:"start"`
	} `json:"appointment"`
}

// AC-025, S09-AC3 and S09-AC4.
func TestManageLink_ShowsLittleAndIsUsedUpByAnAction(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "link")
	c, att := h.newCustomer(t, "Selam Tesfaye")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	token := h.link(t, b.ID)

	for range 2 {
		var view map[string]any
		h.must(t, anonymous, http.MethodGet, managePath(token, ""), nil, &view)
		want := []string{
			"appointment", "attendee_first_name", "cancellation_cutoff_at", "free_cancel_until", "landmark", "location",
			"provider_name", "reschedules_left", "service_name", "status", "time_zone", "version",
		}
		if got := slices.Sorted(maps.Keys(view)); !slices.Equal(got, want) {
			t.Fatalf("fields = %v", got)
		}
		raw, _ := json.Marshal(view)
		for _, leak := range []string{b.ID, tn.providerID, tn.staffID, att, "Tesfaye", "+1212"} {
			if strings.Contains(string(raw), leak) {
				t.Errorf("the view shows %q", leak)
			}
		}
		if view["attendee_first_name"] != "Selam" {
			t.Errorf("first name = %v", view["attendee_first_name"])
		}
	}
	var days availabilityJSON
	h.must(t, anonymous, http.MethodGet, managePath(token, "availability")+"?days=1&from_date="+nextTue(t, "00:00").Add(3*time.Hour).Format(time.DateOnly), nil, &days)
	if len(days.Days) != 1 || len(days.Days[0].Slots) == 0 {
		t.Fatalf("availability = %+v", days)
	}

	key := id.NewUUID()
	body := moveBody(1, nextTue(t, "11:00"), nil)
	move := func() managedJSON {
		status, env := h.doKey(t, anonymous, http.MethodPost, managePath(token, "reschedule"), key, body)
		if status != 200 {
			t.Fatalf("reschedule = %d %+v", status, env.Error)
		}
		var m managedJSON
		if err := json.Unmarshal(env.Data, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	moved := move()
	next, ok := strings.CutPrefix(moved.NewManageURL, "https://schedora.test/m/")
	if !ok || next == token || len(next) != len(token) || moved.Version != 2 || moved.ReschedulesLeft != 1 || !moved.Appointment.Start.Equal(nextTue(t, "11:00")) {
		t.Fatalf("moved = %+v", moved)
	}
	// A lost answer can be fetched again, though the link is used up and only
	// hashes are stored.
	if again := move(); again != moved {
		t.Fatalf("replay = %+v, want %+v", again, moved)
	}
	if n := h.count(t, `SELECT count(*) FROM idempotency_keys WHERE response_body::text LIKE '%/m/%' OR key = $1 AND actor_id NOT LIKE 'mlt:%'`, key); n != 0 {
		t.Error("a live link is stored with the idempotency key")
	}
	for _, action := range []string{"", "availability?from_date=2026-06-09", "cancellation-preview"} {
		status, env := h.do(t, anonymous, http.MethodGet, managePath(token, action), nil)
		expectError(t, "used link "+action, status, env, 410, "MANAGE_LINK_EXPIRED")
	}
	status, env := h.write(t, anonymous, managePath(token, "cancel"), cancelBody(2, true))
	expectError(t, "cancel by a used link", status, env, 410, "MANAGE_LINK_EXPIRED")
	status, env = h.write(t, anonymous, managePath(token, "reschedule"), moveBody(2, nextTue(t, "10:00"), nil))
	expectError(t, "reschedule by a used link", status, env, 410, "MANAGE_LINK_EXPIRED")
	status, env = h.do(t, anonymous, http.MethodGet, managePath(strings.Repeat("a", 43), ""), nil)
	expectError(t, "unknown link", status, env, 404, "NOT_FOUND")

	status, env = h.write(t, anonymous, managePath(next, "cancel"), cancelBody(1, false))
	expectError(t, "stale version", status, env, 409, "BOOKING_CHANGED")
	if current, _ := errDetails(env)["current"].(map[string]any); current["version"] != float64(2) || current["id"] != nil {
		t.Errorf("current = %v", current)
	}
	status, env = h.write(t, anonymous, managePath(next, "cancel"), cancelBody(2, false))
	var ended managedJSON
	if err := json.Unmarshal(env.Data, &ended); err != nil || status != 200 || ended.Status != "cancelled" {
		t.Fatalf("cancel = %d %s %+v", status, env.Data, env.Error)
	}
	status, env = h.do(t, anonymous, http.MethodGet, managePath(next, ""), nil)
	expectError(t, "link after the cancellation", status, env, 410, "MANAGE_LINK_EXPIRED")
	h.expectMove(t, b.ID, "cancelled", "manage_link", "booking.cancelled", "confirmed", "cancelled", 3)
}

func TestManageLink_LateCancellation(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "link-late")
	c, att := h.newCustomer(t, "Selam")
	account := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	walkIn := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, nextTue(t, "11:00"), nil)).Booking
	h.clock.Set(nextTue(t, "09:00"))
	for name, tt := range map[string]struct {
		id, want string
		strikes  int
	}{"account": {account.ID, "strike", 1}, "walk-in": {walkIn.ID, "none", 0}} {
		token := h.link(t, tt.id)
		var p previewJSON
		h.must(t, anonymous, http.MethodGet, managePath(token, "cancellation-preview"), nil, &p)
		if !p.Late || p.Consequence != tt.want {
			t.Errorf("%s: preview = %+v", name, p)
		}
		status, env := h.write(t, anonymous, managePath(token, "reschedule"), moveBody(1, nextTue(t, "11:00"), nil))
		expectError(t, name+" reschedule", status, env, 422, "RESCHEDULE_CUTOFF_PASSED")
		status, env = h.write(t, anonymous, managePath(token, "cancel"), cancelBody(1, false))
		expectError(t, name+" unacknowledged", status, env, 422, "CONSEQUENCE_NOT_ACKNOWLEDGED")
		if status, env = h.write(t, anonymous, managePath(token, "cancel"), cancelBody(1, true)); status != 200 {
			t.Fatalf("%s cancel = %d %+v", name, status, env.Error)
		}
		if n := h.count(t, `SELECT count(*) FROM strikes WHERE booking_id = $1 AND status = 'pending'`, tt.id); n != tt.strikes {
			t.Errorf("%s: strikes = %d", name, n)
		}
	}
}

func TestManageLink_EndsWhenTheAppointmentStarts(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "link-end")
	c, att := h.newCustomer(t, "Selam")
	start := nextTue(t, "10:00")
	token := h.link(t, h.mustBook(t, c, bookBody(tn, att, start, nil)).ID)
	h.clock.Set(start.Add(-time.Second))
	h.must(t, anonymous, http.MethodGet, managePath(token, ""), nil, nil)
	h.clock.Set(start)
	status, env := h.do(t, anonymous, http.MethodGet, managePath(token, ""), nil)
	expectError(t, "at the start", status, env, 410, "MANAGE_LINK_EXPIRED")
	status, env = h.write(t, anonymous, managePath(token, "cancel"), cancelBody(1, true))
	expectError(t, "cancel at the start", status, env, 410, "MANAGE_LINK_EXPIRED")
}

func TestManageLink_ScopeReachesOneBookingOnly(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "link-rls")
	c, att := h.newCustomer(t, "Selam")
	mine := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	other := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "11:00"), nil))
	err := h.db.InTx(context.Background(), repository.Scope{Kind: repository.ScopeToken, BookingID: mine.ID}, func(ctx context.Context, tx pgx.Tx) error {
		for _, table := range []string{"bookings", "manage_tokens", "booking_history", "reminders"} {
			column := map[bool]string{true: "id", false: "booking_id"}[table == "bookings"]
			var own, others int
			if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE `+column+` = $1), count(*) FILTER (WHERE `+column+` <> $1) FROM `+table, mine.ID).Scan(&own, &others); err != nil {
				return err
			}
			if own == 0 || others != 0 {
				t.Errorf("%s: own = %d, others = %d", table, own, others)
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE bookings SET updated_at = now() WHERE id = $1`, other.ID)
		if tag.RowsAffected() != 0 {
			t.Error("the link changed another booking")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBookingRateLimits_NameRealRoutes(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	spec, err := openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for route := range deliveryhttp.BookingRateLimits() {
		method, path, _ := strings.Cut(route, " ")
		if item := spec.Paths.Value(path); item == nil || item.GetOperation(method) == nil {
			t.Errorf("no route %s", route)
		}
	}
}

func tallyOK(outcomes []outcome) map[string]int {
	got := map[string]int{}
	for _, o := range outcomes {
		if o.status == http.StatusOK {
			got["ok"]++
			continue
		}
		got[fmt.Sprintf("%d %s", o.status, o.code)]++
	}
	return got
}

// AC-022.
func TestConcurrencyReschedule_TenMovesOfOneBooking(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "ten")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	out := fire(10, func(i int) (int, envelope) {
		return h.write(t, c, reschedulePath(b.ID), moveBody(1, nextTue(t, "10:00").Add(time.Duration(i)*5*time.Minute), nil))
	})
	expectTally(t, tallyOK(out), map[string]int{"ok": 1, "409 BOOKING_CHANGED": 9})
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND version = 2 AND reschedule_count = 1`, b.ID); n != 1 {
		t.Error("the booking moved more than once")
	}
	if n := h.count(t, `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL`, b.ID); n != 1 {
		t.Errorf("live links = %d", n)
	}
}

// AC-024.
func TestConcurrencyReschedule_TwoCustomersOneSlot(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "two")
	starts := []time.Time{nextTue(t, "09:00"), nextTue(t, "10:00")}
	who, ids := make([]caller, 2), make([]string, 2)
	for i := range who {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		who[i], ids[i] = c, h.mustBook(t, c, bookBody(tn, att, starts[i], nil)).ID
	}
	out := fire(2, func(i int) (int, envelope) {
		return h.write(t, who[i], reschedulePath(ids[i]), moveBody(1, nextTue(t, "11:00"), nil))
	})
	expectTally(t, tallyOK(out), map[string]int{"ok": 1, "409 SLOT_UNAVAILABLE": 1})
	for i, o := range out {
		want := map[bool]time.Time{true: nextTue(t, "11:00"), false: starts[i]}[o.status == 200]
		if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND lower(appointment_during) = $2`, ids[i], want); n != 1 {
			t.Errorf("customer %d is not at %s", i, want)
		}
	}
	h.expectNoDoubleBooking(t)
}

// Each wants the other's time: they wait for each other inside PostgreSQL,
// which has to end in two clean refusals.
func TestConcurrencyReschedule_SwappingTimes(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "swap")
	starts := []time.Time{nextTue(t, "09:00"), nextTue(t, "10:00")}
	who, ids := make([]caller, 2), make([]string, 2)
	for i := range who {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		who[i], ids[i] = c, h.mustBook(t, c, bookBody(tn, att, starts[i], nil)).ID
	}
	out := fire(2, func(i int) (int, envelope) {
		return h.write(t, who[i], reschedulePath(ids[i]), moveBody(1, starts[1-i], nil))
	})
	expectTally(t, tallyOK(out), map[string]int{"409 SLOT_UNAVAILABLE": 2})
	h.expectNoDoubleBooking(t)
}

func TestConcurrencyManageLink_OneActionCounts(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "link-race")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	token := h.link(t, b.ID)
	out := fire(6, func(i int) (int, envelope) {
		if i%2 == 0 {
			return h.write(t, anonymous, managePath(token, "cancel"), cancelBody(1, false))
		}
		return h.write(t, anonymous, managePath(token, "reschedule"), moveBody(1, nextTue(t, "11:00"), nil))
	})
	got := tallyOK(out)
	// Whoever loses to a cancellation may still see the booking end first.
	if got["ok"] != 1 || got["410 MANAGE_LINK_EXPIRED"]+got["409 INVALID_TRANSITION"] != 5 {
		t.Fatalf("outcomes = %v", got)
	}
}

// starts are the offered starts of one day.
func starts(t *testing.T, a availabilityJSON) []string {
	t.Helper()
	if len(a.Days) != 1 {
		t.Fatalf("days = %d, want 1", len(a.Days))
	}
	return localTimes(t, a.Days[0].Slots)
}

// The offered times follow what the move itself accepts: the terms the booking
// was made on, not those of a new booking.
func TestRescheduleAvailability_FollowsTheBookingsOwnTerms(t *testing.T) {
	t.Parallel()
	day := nextTue(t, "10:00").In(newYork(t)).Format(time.DateOnly)
	tests := []struct {
		name   string
		change func(h *providerHarness, tn tenant)
		want   []string
		not    []string
	}{
		{"its own time does not block it", nil, []string{"09:45", "10:15", "10:30"}, []string{"10:00"}},
		{"a removed option", func(h *providerHarness, tn tenant) {
			h.exec(t, `UPDATE service_options SET deleted_at = now() WHERE id = $1`, tn.optionID)
		}, []string{"10:30"}, nil},
		{"a removed service", func(h *providerHarness, tn tenant) {
			h.exec(t, `UPDATE services SET deleted_at = now() WHERE id = $1`, tn.serviceID)
		}, []string{"10:30"}, nil},
		{"staff who no longer do the service", func(h *providerHarness, tn tenant) {
			h.exec(t, `DELETE FROM staff_services WHERE service_id = $1`, tn.serviceID)
		}, []string{"10:30"}, nil},
		// The booking takes 45 minutes or more, so 11:30 does not fit before noon.
		{"a service made shorter", func(h *providerHarness, tn tenant) {
			h.exec(t, `UPDATE services SET duration_minutes = 15 WHERE id = $1`, tn.serviceID)
		}, []string{"10:30"}, []string{"11:30", "11:45"}},
		{"a suspended business", func(h *providerHarness, tn tenant) {
			h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, tn.providerID)
		}, []string{"10:30"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t)
			tn := h.bookableTenant(t, "salon")
			c, att := h.newCustomer(t, "Selam")
			b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), map[string]any{"option_ids": []string{tn.optionID}, "accepted_total_minor": 60000}))
			if tt.change != nil {
				tt.change(h, tn)
			}
			query := "availability?days=1&from_date=" + day
			var byLink availabilityJSON
			h.must(t, anonymous, http.MethodGet, managePath(h.link(t, b.ID), query), nil, &byLink)
			got := starts(t, byLink)
			for _, w := range tt.want {
				if !slices.Contains(got, w) {
					t.Errorf("%s is not offered in %v", w, got)
				}
			}
			for _, w := range tt.not {
				if slices.Contains(got, w) {
					t.Errorf("%s is offered in %v", w, got)
				}
			}
			var signedIn availabilityJSON
			h.must(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/"+query+"&staff_id="+tn.staffID, nil, &signedIn)
			if !slices.Equal(starts(t, signedIn), got) {
				t.Errorf("signed in: %v, by link: %v", starts(t, signedIn), got)
			}
			// Every offered time is one the move accepts.
			if status, env := h.write(t, c, reschedulePath(b.ID), moveBody(1, nextTue(t, "10:30"), nil)); status != 200 {
				t.Errorf("move to an offered time = %d %+v", status, env.Error)
			}
		})
	}
}

// A confirmed booking needs no second approval, so the approval cutoff does not
// hide times from its customer.
func TestRescheduleAvailability_IgnoresTheApprovalCutoff(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "salon")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	h.exec(t, `UPDATE providers SET booking_mode = 'approval', approval_cutoff_minutes = 720, min_notice_minutes = 60 WHERE id = $1`, tn.providerID)
	h.clock.Set(tue(t, "06:00"))
	var a availabilityJSON
	h.must(t, anonymous, http.MethodGet, managePath(h.link(t, b.ID), "availability?days=1&from_date="+tue(t, "10:00").In(newYork(t)).Format(time.DateOnly)), nil, &a)
	if got := starts(t, a); !slices.Contains(got, "10:00") {
		t.Errorf("10:00 today is not offered in %v", got)
	}
	h.mustMove(t, c, reschedulePath(b.ID), moveBody(1, tue(t, "10:00"), nil))
}

// Only the booking's own customer sees its times, and only while it can move.
func TestRescheduleAvailability_Refusals(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "salon")
	c, att := h.newCustomer(t, "Selam")
	other, _ := h.newCustomer(t, "Abel")
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	path := "/v1/bookings/" + b.ID + "/availability?from_date=2026-06-09"
	status, env := h.do(t, other, http.MethodGet, path, nil)
	expectError(t, "another customer", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodGet, path, nil)
	expectError(t, "the owner", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, anonymous, http.MethodGet, path, nil)
	expectError(t, "signed out", status, env, 401, "UNAUTHENTICATED")
	for name, query := range map[string]string{
		"no date": "?days=1", "a bad date": "?from_date=June", "no days": "?from_date=2026-06-09&days=0", "too many days": "?from_date=2026-06-09&days=15",
		"unknown staff": "?from_date=2026-06-09&staff_id=" + id.New(id.Staff),
	} {
		status, env = h.do(t, c, http.MethodGet, "/v1/bookings/"+b.ID+"/availability"+query, nil)
		expectError(t, name, status, env, 400, "VALIDATION_FAILED")
	}
	h.mustWrite(t, c, cancelPath(b.ID), cancelBody(1, false))
	status, env = h.do(t, c, http.MethodGet, path, nil)
	expectError(t, "a cancelled booking", status, env, 409, "INVALID_TRANSITION")
}
