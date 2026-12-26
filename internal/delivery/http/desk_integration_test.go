package http_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
)

type deskBookingJSON struct {
	Booking struct {
		lifecycleJSON
		Attendee struct {
			ID string `json:"id"`
		} `json:"attendee"`
	} `json:"booking"`
	DuplicateWarning bool `json:"duplicate_warning"`
}

type calendarJSON struct {
	TimeZone string   `json:"time_zone"`
	Staff    []idOnly `json:"staff"`
	Items    []struct {
		ID       string `json:"id"`
		StaffID  string `json:"staff_id"`
		Status   string `json:"status"`
		Attendee struct {
			DisplayName string  `json:"display_name"`
			PhoneE164   *string `json:"phone_e164"`
		} `json:"attendee"`
		CreatedByRole  string  `json:"created_by_role"`
		OverrideReason *string `json:"override_reason"`
	} `json:"items"`
	TimeOff []struct {
		Reason *string `json:"reason"`
	} `json:"time_off"`
	Working []struct {
		StaffID string `json:"staff_id"`
		During  struct {
			Start time.Time `json:"start"`
			End   time.Time `json:"end"`
		} `json:"during"`
	} `json:"working"`
}

func deskBody(tn tenant, start time.Time, change map[string]any) map[string]any {
	body := map[string]any{
		"service_id": tn.serviceID, "start": start.Format(time.RFC3339),
		"attendee": map[string]any{"display_name": "Abebe Kebede"},
	}
	for k, v := range change {
		body[k] = v
	}
	return body
}

func (h *providerHarness) deskBook(t *testing.T, c caller, tn tenant, body map[string]any) (int, envelope) {
	t.Helper()
	return h.write(t, c, "/v1/providers/"+tn.providerID+"/bookings", body)
}

func (h *providerHarness) mustDeskBook(t *testing.T, c caller, tn tenant, body map[string]any) deskBookingJSON {
	t.Helper()
	status, env := h.deskBook(t, c, tn, body)
	if status != http.StatusCreated {
		t.Fatalf("desk booking = %d %+v", status, env.Error)
	}
	var b deskBookingJSON
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func newWalkIn(name, phone string) map[string]any {
	a := map[string]any{"display_name": name}
	if phone != "" {
		a["phone_e164"] = phone
	}
	return map[string]any{"attendee": a}
}

func knownPerson(attendeeID string) map[string]any {
	return map[string]any{"attendee": map[string]any{"attendee_id": attendeeID}}
}

func calendarPath(tn tenant, query string) string {
	return "/v1/providers/" + tn.providerID + "/calendar?from=" + tuesday + "&to=" + tuesday + query
}

// S07-T03: approval, deposits, notice and caps are for customers.
func TestDeskBooking_IsConfirmedOnTheDesksTerms(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "desk")
	h.takeDeposits(t, &tn)
	h.approvalMode(t, tn)
	h.exec(t, `UPDATE providers SET min_notice_minutes = 2880, max_advance_days = 1 WHERE id = $1`, tn.providerID)
	receptionist, _ := h.addMember(t, tn, "receptionist")

	b := h.mustDeskBook(t, receptionist, tn, deskBody(tn, tue(t, "10:00"), map[string]any{"option_ids": []string{tn.optionID}})).Booking
	if b.Status != "confirmed" || b.PaymentStatus != "not_required" || b.ExpiresAt != nil || b.AwaitingApproval ||
		b.Snapshot.Total.AmountMinor != 60000 || b.Snapshot.Deposit.AmountMinor != 0 || b.Balance.AmountMinor != 60000 {
		t.Fatalf("desk booking = %+v", b)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings b JOIN attendee_profiles a ON a.id = b.attendee_id
		WHERE b.id = $1 AND b.created_by_role = 'receptionist' AND b.created_by_user_id = $2 AND b.overlap_key IS NULL
		  AND b.booking_account_id IS NULL AND b.override_reason IS NULL AND a.kind = 'walk_in' AND a.provider_id = b.provider_id`,
		b.ID, receptionist.userID); n != 1 {
		t.Error("the walk-in booking is not stored as one")
	}
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'created' AND actor_role = 'receptionist'`, b.ID); n != 1 {
		t.Errorf("history rows = %d", n)
	}
	if n := h.count(t, `SELECT count(*) FROM ledger_entries`); n != 0 {
		t.Errorf("ledger entries = %d without a deposit", n)
	}
	// Beyond the business's own maximum advance.
	h.mustDeskBook(t, tn.owner, tn, deskBody(tn, nextTue(t, "10:00"), nil))
}

func TestDeskBooking_RejectsBadRequests(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "deskbad")
	other := h.bookableTenant(t, "deskother")
	foreign := h.mustDeskBook(t, other.owner, other, deskBody(other, tue(t, "09:00"), nil))
	h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil))

	tests := []struct {
		name   string
		change map[string]any
		start  time.Time
		status int
		code   string
	}{
		{"no name", newWalkIn(" ", ""), tue(t, "11:00"), 400, "VALIDATION_FAILED"},
		{"bad phone", newWalkIn("Abebe", "12"), tue(t, "11:00"), 400, "VALIDATION_FAILED"},
		{"both a person and a name", map[string]any{"attendee": map[string]any{"attendee_id": "att_x", "display_name": "A"}}, tue(t, "11:00"), 400, "VALIDATION_FAILED"},
		{"no service", map[string]any{"service_id": ""}, tue(t, "11:00"), 400, "VALIDATION_FAILED"},
		{"long reason", map[string]any{"override_reason": strings.Repeat("a", 301)}, tue(t, "11:00"), 400, "VALIDATION_FAILED"},
		{"in the past", nil, tue(t, "10:00").AddDate(0, 0, -7), 400, "VALIDATION_FAILED"},
		{"years ahead", nil, tue(t, "10:00").AddDate(2, 0, 0), 400, "VALIDATION_FAILED"},
		{"another business's walk-in", knownPerson(foreign.Booking.Attendee.ID), tue(t, "11:00"), 404, "NOT_FOUND"},
		{"another business's service", map[string]any{"service_id": other.serviceID}, tue(t, "11:00"), 404, "NOT_FOUND"},
		{"taken", nil, tue(t, "10:15"), 409, "SLOT_UNAVAILABLE"},
		{"taken, with a reason", map[string]any{"override_reason": "Regular"}, tue(t, "10:15"), 409, "SLOT_UNAVAILABLE"},
		{"after hours", nil, tue(t, "18:00"), 422, "OUTSIDE_WORKING_HOURS"},
		{"after hours, blank reason", map[string]any{"override_reason": "  "}, tue(t, "18:00"), 422, "OUTSIDE_WORKING_HOURS"},
	}
	for _, tt := range tests {
		status, env := h.deskBook(t, tn.owner, tn, deskBody(tn, tt.start, tt.change))
		if status != tt.status || env.Error == nil || env.Error.Code != tt.code {
			t.Errorf("%s = %d %+v, want %d %s", tt.name, status, env.Error, tt.status, tt.code)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM attendee_profiles WHERE kind = 'walk_in' AND provider_id = $1`, tn.providerID); n != 1 {
		t.Errorf("refused bookings left %d walk-in profiles, want the 1 booked", n)
	}

	h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, tn.providerID)
	status, env := h.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, "11:00"), nil))
	expectError(t, "suspended business", status, env, 409, "PROVIDER_NOT_BOOKABLE")
}

// AC-076: a time outside working hours needs a reason, which is kept.
func TestDeskBooking_AfterHoursNeedsAReasonAndIsAudited(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "afterhours")
	b := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "18:00"), map[string]any{"override_reason": " Wedding party "})).Booking
	if got := h.scan1(t, `SELECT override_reason FROM bookings WHERE id = $1`, b.ID); got != "Wedding party" {
		t.Errorf("stored reason = %q", got)
	}
	if n := h.count(t, `SELECT count(*) FROM audit_log WHERE action = 'booking.after_hours' AND target_id = $1 AND actor_user_id = $2
		AND after ->> 'override_reason' = 'Wedding party'`, b.ID, tn.owner.userID); n != 1 {
		t.Errorf("audit rows = %d, want 1", n)
	}
	// The constraint has no exceptions.
	status, env := h.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, "18:30"), map[string]any{"override_reason": "Another"}))
	expectError(t, "after-hours overlap", status, env, 409, "SLOT_UNAVAILABLE")

	// The reason is a note between colleagues: once the walk-in is claimed, the
	// customer reads the booking's history.
	if n := h.count(t, `SELECT count(*) FROM booking_history WHERE after ? 'override_reason' OR reason IS NOT NULL`); n != 0 {
		t.Error("the after-hours reason is in the history a customer can read")
	}
	// A reason given for a time inside working hours is not an override.
	in := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), map[string]any{"override_reason": "Just in case"})).Booking
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE id = $1 AND override_reason IS NULL`, in.ID); n != 1 {
		t.Error("a normal booking was stored as an override")
	}
}

// AC-045 and the duplicate warning of TSP §3.2.
func TestDeskBooking_SharedPhoneWarnsButNeverConflicts(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "shared")
	other := h.bookableTenant(t, "shared-other")
	h.addStaff(t, tn, 1)
	first := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), newWalkIn("Mother", "212 555 01 44")))
	second := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), newWalkIn("Daughter", "+12125550144")))
	if first.DuplicateWarning || !second.DuplicateWarning {
		t.Fatalf("warnings = %v, %v; want false, true", first.DuplicateWarning, second.DuplicateWarning)
	}
	if first.Booking.Attendee.ID == second.Booking.Attendee.ID {
		t.Fatal("two people share one profile")
	}
	if b := h.mustDeskBook(t, other.owner, other, deskBody(other, tue(t, "10:00"), newWalkIn("Mother", "2125550144"))); b.DuplicateWarning {
		t.Error("the warning reveals another business's walk-in")
	}

	var found items[struct {
		ID          string  `json:"id"`
		DisplayName string  `json:"display_name"`
		PhoneE164   *string `json:"phone_e164"`
	}]
	search := "/v1/providers/" + tn.providerID + "/attendees?q="
	for query, want := range map[string]int{"2125550144": 2, "0144": 2, "daugh": 1, "nobody": 0, "%25": -1} {
		status, env := h.do(t, tn.owner, http.MethodGet, search+query, nil)
		if want < 0 {
			expectError(t, "one character", status, env, 400, "VALIDATION_FAILED")
			continue
		}
		if status != 200 {
			t.Fatalf("search %q = %d %+v", query, status, env.Error)
		}
		if err := json.Unmarshal(env.Data, &found); err != nil {
			t.Fatal(err)
		}
		if len(found.Items) != want {
			t.Errorf("search %q found %d, want %d", query, len(found.Items), want)
		}
	}
}

// Booking someone who has an account: the booking is theirs too, and their
// other appointments still count, without telling the desk where.
func TestDeskBooking_ForAKnownCustomer(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "known")
	other := h.bookableTenant(t, "known-other")
	c, att := h.newCustomer(t, "Selam")
	status, env := h.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), knownPerson(att)))
	expectError(t, "a customer never seen here", status, env, 404, "NOT_FOUND")

	h.mustBook(t, c, bookBody(tn, att, tue(t, "09:00"), nil))
	elsewhere := h.mustBook(t, c, bookBody(other, att, tue(t, "11:00"), nil))
	b := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), knownPerson(att)))
	var mine lifecycleJSON
	h.must(t, c, http.MethodGet, "/v1/bookings/"+b.Booking.ID, nil, &mine)
	if mine.Status != "confirmed" {
		t.Fatalf("the customer sees %+v", mine)
	}

	status, env = h.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, "11:00"), knownPerson(att)))
	expectError(t, "busy elsewhere", status, env, 409, "ATTENDEE_OVERLAP")
	if raw, _ := json.Marshal(env.Error); strings.Contains(string(raw), elsewhere.ID) {
		t.Errorf("the desk learns of a booking at another business: %s", raw)
	}

	// Once that request has lapsed it no longer holds the customer's time.
	h.exec(t, `UPDATE bookings SET status = 'pending', expires_at = $2 WHERE id = $1`, elsewhere.ID, h.clock.Now().Add(-time.Minute))
	h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "11:00"), knownPerson(att)))
	if got := h.scan1(t, `SELECT status FROM bookings WHERE id = $1`, elsewhere.ID); got != "expired" {
		t.Errorf("lapsed request elsewhere is %s, want expired", got)
	}
}

func TestDeskBooking_IdempotentRetryBooksOnce(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "deskretry")
	key, path, body := id.NewUUID(), "/v1/providers/"+tn.providerID+"/bookings", deskBody(tn, tue(t, "10:00"), nil)
	s1, first := h.doKey(t, tn.owner, http.MethodPost, path, key, body)
	s2, again := h.doKey(t, tn.owner, http.MethodPost, path, key, body)
	if s1 != 201 || s2 != 201 || string(first.Data) != string(again.Data) {
		t.Fatalf("retry = %d then %d", s1, s2)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings`); n != 1 {
		t.Fatalf("bookings = %d, want 1", n)
	}
	status, env := h.doKey(t, tn.owner, http.MethodPost, path, "", body)
	if status != 400 {
		t.Fatalf("no key = %d %+v", status, env.Error)
	}
}

// The limit is per business, and strangers cannot use it up.
func TestDeskBooking_RateLimitCountsMembersOnly(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "desklimit")
	outsider, _ := h.newCustomer(t, "Outsider")
	limiter := &subjectLimiter{}
	srv := httptest.NewServer(deliveryhttp.NewRouter(deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Logger: h.logger, Providers: h.providers, Bookings: h.bookings, Limiter: limiter,
		Idempotency: deliveryhttp.NewIdempotencyRunner(repository.NewIdempotencyStore(h.db), h.logger),
	}), deliveryhttp.RouterOptions{Logger: h.logger, Metrics: h.metrics, JWT: h.jwt, Clock: h.clock}))
	t.Cleanup(srv.Close)
	limited := *h
	limited.apiSrv = srv

	status, env := limited.deskBook(t, outsider, tn, deskBody(tn, tue(t, "10:00"), nil))
	expectError(t, "outsider", status, env, 404, "NOT_FOUND")
	if len(limiter.subjects) != 0 {
		t.Fatalf("an outsider was counted: %v", limiter.subjects)
	}
	status, env = limited.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil))
	expectError(t, "over the limit", status, env, 429, "RATE_LIMITED")
	if want := []string{"walk_in_create " + tn.providerID}; !reflect.DeepEqual(limiter.subjects, want) {
		t.Fatalf("counted %v, want %v", limiter.subjects, want)
	}
}

// S07-T02, AC-075: roles, contents and range of the calendar.
func TestCalendar_ShowsEachRoleItsOwn(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "calendar")
	staffIDs := h.addStaff(t, tn, 1)
	receptionist, _ := h.addMember(t, tn, "receptionist")
	staff, _ := h.addMember(t, tn, "staff")
	on := func(staffID, start string, who map[string]any) string {
		who["staff_id"] = staffID
		return h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, start), who)).Booking.ID
	}
	own := on(staffIDs[0], "10:00", newWalkIn("Abebe", "2125550144"))
	theirs := on(staffIDs[1], "10:00", newWalkIn("Sara", "2125550155"))
	cancelled := on(staffIDs[0], "09:00", newWalkIn("Gone", ""))
	h.exec(t, `UPDATE bookings SET status = 'cancelled' WHERE id = $1`, cancelled)
	lapsed := on(staffIDs[1], "09:00", newWalkIn("Lapsed", ""))
	h.exec(t, `UPDATE bookings SET status = 'pending', expires_at = $2 WHERE id = $1`, lapsed, h.clock.Now())
	h.addTimeOff(t, tn, staffIDs[0], "leave", tue(t, "11:00"), tue(t, "11:30"), "Dentist")

	ids := func(cal calendarJSON) string {
		out := []string{}
		for _, i := range cal.Items {
			out = append(out, i.ID)
		}
		return fmt.Sprint(out)
	}
	var cal calendarJSON
	h.must(t, receptionist, http.MethodGet, calendarPath(tn, ""), nil, &cal)
	if len(cal.Items) != 2 || len(cal.Staff) != 2 || cal.TimeZone != "America/New_York" {
		t.Fatalf("receptionist's calendar = %+v", cal)
	}
	if cal.Items[0].Attendee.PhoneE164 == nil || cal.Items[0].CreatedByRole != "owner" {
		t.Errorf("receptionist's item = %+v", cal.Items[0])
	}
	if len(cal.TimeOff) != 1 || cal.TimeOff[0].Reason != nil {
		t.Errorf("time off = %+v, want one without its reason", cal.TimeOff)
	}
	var hours []string
	for _, w := range cal.Working {
		if w.StaffID == staffIDs[0] {
			hours = append(hours, w.During.Start.In(newYork(t)).Format("15:04")+"-"+w.During.End.In(newYork(t)).Format("15:04"))
		}
	}
	if want := []string{"09:00-11:00", "11:30-12:00"}; !reflect.DeepEqual(hours, want) {
		t.Errorf("working = %v, want %v", hours, want)
	}
	h.must(t, receptionist, http.MethodGet, calendarPath(tn, "&staff_id="+staffIDs[1]), nil, &cal)
	if ids(cal) != fmt.Sprint([]string{theirs}) || len(cal.Staff) != 1 {
		t.Errorf("filtered calendar = %s", ids(cal))
	}
	h.must(t, staff, http.MethodGet, calendarPath(tn, ""), nil, &cal)
	if ids(cal) != fmt.Sprint([]string{own}) || cal.Items[0].Attendee.PhoneE164 != nil || len(cal.Staff) != 1 {
		t.Errorf("staff member's calendar = %+v", cal)
	}
	status, env := h.do(t, staff, http.MethodGet, calendarPath(tn, "&staff_id="+staffIDs[1]), nil)
	expectError(t, "a colleague's calendar", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodGet, calendarPath(tn, "&staff_id=stf_nobody"), nil)
	expectError(t, "unknown staff", status, env, 404, "NOT_FOUND")

	base := "/v1/providers/" + tn.providerID + "/calendar"
	for query, want := range map[string]int{
		"?from=2026-06-01&to=2026-07-01": 200, "?from=2026-06-01&to=2026-07-02": 400,
		"?from=2026-06-02&to=2026-06-01": 400, "?from=soon&to=2026-06-01": 400, "": 400,
	} {
		if status, env := h.do(t, tn.owner, http.MethodGet, base+query, nil); status != want {
			t.Errorf("calendar%s = %d %+v, want %d", query, status, env.Error, want)
		}
	}
}

func TestProviderBooking_ContactAndHistoryByRole(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "panel")
	staffIDs := h.addStaff(t, tn, 1)
	receptionist, _ := h.addMember(t, tn, "receptionist")
	staff, _ := h.addMember(t, tn, "staff")
	book := func(staffID string) string {
		change := newWalkIn("Abebe", "2125550144")
		change["staff_id"] = staffID
		return h.mustDeskBook(t, receptionist, tn, deskBody(tn, tue(t, "10:00"), change)).Booking.ID
	}
	own, theirs := book(staffIDs[0]), book(staffIDs[1])
	type panelJSON struct {
		Booking  lifecycleJSON `json:"booking"`
		Attendee struct {
			PhoneE164 *string `json:"phone_e164"`
		} `json:"attendee"`
		Claimable     bool   `json:"claimable"`
		HasAccount    *bool  `json:"has_account"`
		CreatedByRole string `json:"created_by_role"`
		History       []struct {
			Action string `json:"action"`
		} `json:"history"`
	}
	path := func(bookingID string) string { return "/v1/providers/" + tn.providerID + "/bookings/" + bookingID }
	var p panelJSON
	h.must(t, receptionist, http.MethodGet, path(own), nil, &p)
	if p.Booking.ID != own || p.Attendee.PhoneE164 == nil || *p.Attendee.PhoneE164 != "+12125550144" || !p.Claimable ||
		p.CreatedByRole != "receptionist" || len(p.History) != 1 || p.History[0].Action != "created" {
		t.Errorf("receptionist's view = %+v", p)
	}
	p = panelJSON{}
	h.must(t, staff, http.MethodGet, path(own), nil, &p)
	if p.Attendee.PhoneE164 != nil || p.Claimable || p.HasAccount == nil || *p.HasAccount {
		t.Errorf("staff member's view = %+v", p)
	}
	status, env := h.do(t, staff, http.MethodGet, path(theirs), nil)
	expectError(t, "a colleague's booking", status, env, 404, "NOT_FOUND")
}

type claimCodeJSON struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *providerHarness) claimCode(t *testing.T, tn tenant, attendeeID string) claimCodeJSON {
	t.Helper()
	var out claimCodeJSON
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/attendees/"+attendeeID+"/claim-codes", nil, &out)
	return out
}

func (h *providerHarness) claim(t *testing.T, c caller, code string) (int, envelope) {
	t.Helper()
	return h.do(t, c, http.MethodPost, "/v1/attendee-claims", map[string]any{"code": code})
}

// wrongCode is a valid code other than right.
func wrongCode(right string) string {
	if right == "000000" {
		return "000001"
	}
	return "000000"
}

// AC-077: the code hands over the profile with its bookings, once.
func TestAttendeeClaim_TakesOverTheWalkInsBookings(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claim")
	past := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "09:00"), nil)).Booking
	att := past.Attendee.ID
	h.exec(t, `UPDATE bookings SET status = 'completed', appointment_during = tstzrange($2, $3), staff_blocked_during = tstzrange($2, $3) WHERE id = $1`,
		past.ID, h.clock.Now().Add(-48*time.Hour), h.clock.Now().Add(-47*time.Hour))
	coming := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), knownPerson(att))).Booking
	c, _ := h.newCustomer(t, "Abebe")

	old := h.claimCode(t, tn, att)
	code := h.claimCode(t, tn, att)
	if len(code.Code) != 6 || !code.ExpiresAt.Equal(h.clock.Now().Add(10*time.Minute)) {
		t.Fatalf("code = %+v", code)
	}
	if n := h.count(t, `SELECT count(*) FROM claim_codes WHERE position($1::bytea IN code_hash) > 0`, []byte(code.Code)); n != 0 {
		t.Error("the code itself is stored")
	}
	if old.Code != code.Code {
		status, env := h.claim(t, c, old.Code)
		expectError(t, "replaced code", status, env, 404, "NOT_FOUND")
	}
	status, env := h.claim(t, c, "12345")
	expectError(t, "five digits", status, env, 400, "VALIDATION_FAILED")

	status, env = h.claim(t, c, code.Code)
	if status != 200 || !strings.Contains(string(env.Data), att) {
		t.Fatalf("claim = %d %s %+v", status, env.Data, env.Error)
	}
	for _, bookingID := range []string{past.ID, coming.ID} {
		h.must(t, c, http.MethodGet, "/v1/bookings/"+bookingID, nil, nil)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE attendee_id = $1 AND booking_account_id = $2
		AND (overlap_key IS NOT NULL) = (id = $3)`, att, c.userID, coming.ID); n != 2 {
		t.Errorf("claimed bookings in the right state = %d, want 2", n)
	}
	other, _ := h.newCustomer(t, "Other")
	status, env = h.claim(t, other, code.Code)
	expectError(t, "used code", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/attendees/"+att+"/claim-codes", nil)
	expectError(t, "code for a claimed profile", status, env, 404, "NOT_FOUND")

	// The customer can now book for the claimed profile, and later desk
	// bookings for it are theirs at once.
	h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	next := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, nextTue(t, "11:00"), knownPerson(att))).Booking
	h.must(t, c, http.MethodGet, "/v1/bookings/"+next.ID, nil, nil)
}

func TestAttendeeClaim_ExpiresAfterTenMinutes(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimttl")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil)).Booking.Attendee.ID
	c, _ := h.newCustomer(t, "Abebe")
	code := h.claimCode(t, tn, att)
	h.exec(t, `UPDATE claim_codes SET expires_at = $1`, h.clock.Now())
	status, env := h.claim(t, c, code.Code)
	expectError(t, "expired code", status, env, 404, "NOT_FOUND")
}

func TestAttendeeClaim_FiveMissesBlockTheAccountOnly(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimlock")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil)).Booking.Attendee.ID
	guesser, _ := h.newCustomer(t, "Guesser")
	c, _ := h.newCustomer(t, "Abebe")
	code := h.claimCode(t, tn, att).Code
	for range 5 {
		status, env := h.claim(t, guesser, wrongCode(code))
		expectError(t, "wrong code", status, env, 404, "NOT_FOUND")
	}
	status, env := h.claim(t, guesser, code)
	expectError(t, "right code after five misses", status, env, 404, "NOT_FOUND")
	if status, env = h.claim(t, c, code); status != 200 {
		t.Fatalf("someone else's misses blocked the customer: %d %+v", status, env.Error)
	}
}

func TestAttendeeClaim_RefusesAnOverlapWithTheCustomersOwn(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimoverlap")
	other := h.bookableTenant(t, "claimoverlap-b")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil)).Booking.Attendee.ID
	c, self := h.newCustomer(t, "Abebe")
	mine := h.mustBook(t, c, bookBody(other, self, tue(t, "10:15"), nil))
	code := h.claimCode(t, tn, att).Code
	status, env := h.claim(t, c, code)
	expectError(t, "overlapping claim", status, env, 409, "ATTENDEE_OVERLAP")
	if n := h.count(t, `SELECT count(*) FROM attendee_profiles WHERE claimed_by_user_id IS NOT NULL`); n != 0 {
		t.Error("the refused claim went through")
	}
	// The code survives, so it works once the customer has made room.
	h.mustWrite(t, c, cancelPath(mine.ID), cancelBody(mine.Version, true))
	if status, env = h.claim(t, c, code); status != 200 {
		t.Fatalf("claim after cancelling = %d %+v", status, env.Error)
	}
}

func (h *providerHarness) feed(t *testing.T, url string) (*http.Response, string) {
	t.Helper()
	resp, err := http.Get(strings.Replace(url, "https://api.schedora.test", h.apiSrv.URL, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(raw)
}

// S07-T07: the link opens one calendar and shows as little as possible.
func TestStaffFeed_OpensWithTheLatestKeyOnly(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "feed")
	staffIDs := h.addStaff(t, tn, 1)
	staff, membership := h.addMember(t, tn, "staff")
	on := func(staffID, start, name string) string {
		change := newWalkIn(name, "2125550144")
		change["staff_id"] = staffID
		return h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, start), change)).Booking.ID
	}
	shown := on(staffIDs[0], "09:00", "Abebe Kebede")
	secret := on(staffIDs[0], "10:00", "Sara Haile")
	h.exec(t, `UPDATE bookings SET snapshot = jsonb_set(snapshot, '{sensitive}', 'true') WHERE id = $1`, secret)
	cancelled := on(staffIDs[0], "11:00", "Gone Girma")
	h.exec(t, `UPDATE bookings SET status = 'cancelled' WHERE id = $1`, cancelled)
	colleague := on(staffIDs[1], "09:00", "Not Mine")

	link := func(c caller, staffID string) string {
		var out struct {
			FeedURL string `json:"feed_url"`
		}
		h.must(t, c, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff/"+staffID+"/ics-key", nil, &out)
		return out.FeedURL
	}
	old := link(tn.owner, staffIDs[0])
	current := link(staff, staffIDs[0])
	status, env := h.do(t, staff, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff/"+staffIDs[1]+"/ics-key", nil)
	expectError(t, "a colleague's link", status, env, 404, "NOT_FOUND")

	resp, body := h.feed(t, current)
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/calendar; charset=utf-8" || resp.Header.Get("Cache-Control") != "private, max-age=300" {
		t.Fatalf("feed = %d %v", resp.StatusCode, resp.Header)
	}
	for _, want := range []string{shown, "SUMMARY:Haircut\\, Abebe\r\n", secret, "SUMMARY:Appointment (private)\r\n"} {
		if !strings.Contains(body, want) {
			t.Errorf("feed lacks %q", want)
		}
	}
	for _, leak := range []string{"Kebede", "Sara", "911223344", cancelled, colleague} {
		if strings.Contains(body, leak) {
			t.Errorf("feed shows %q", leak)
		}
	}
	bad := map[string]string{
		"rotated key":       old,
		"no key":            strings.Split(current, "?")[0],
		"another's staff":   strings.Replace(current, staffIDs[0], staffIDs[1], 1),
		"key with a suffix": current + "x",
	}
	for name, url := range bad {
		if resp, _ := h.feed(t, url); resp.StatusCode != 404 {
			t.Errorf("%s = %d, want 404", name, resp.StatusCode)
		}
	}
	// A member leaves only once their upcoming bookings are settled.
	h.exec(t, `UPDATE bookings SET status = 'cancelled' WHERE staff_id = $1`, staffIDs[0])
	h.must(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/members/"+membership, nil, nil)
	if resp, _ := h.feed(t, current); resp.StatusCode != 404 {
		t.Errorf("feed of a removed member = %d, want 404", resp.StatusCode)
	}

	// An owner may hold a link to every calendar.
	second, membership := h.addMember(t, tn, "owner")
	second.mfa = true
	held := []string{link(second, staffIDs[0]), link(second, staffIDs[1])}
	h.must(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/members/"+membership, nil, nil)
	for _, url := range held {
		if resp, _ := h.feed(t, url); resp.StatusCode != 404 {
			t.Errorf("feed held by a removed owner = %d, want 404", resp.StatusCode)
		}
	}
}

// fire runs n requests at the same moment.
func fire(n int, do func(i int) (int, envelope)) []outcome {
	out := make([]outcome, n)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			status, env := do(i)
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

// S07-AC: two receptionists, an app customer and one slot.
func TestConcurrencyDesk_ReceptionistsAndCustomersOneSlot(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "deskrace")
	r1, _ := h.addMember(t, tn, "receptionist")
	r2, _ := h.addMember(t, tn, "receptionist")
	c, att := h.newCustomer(t, "Selam")
	got := tally(fire(21, func(i int) (int, envelope) {
		if i == 20 {
			return h.book(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
		}
		body := deskBody(tn, tue(t, "10:00"), nil)
		if i%4 == 0 {
			body["override_reason"] = "Squeeze in"
		}
		return h.deskBook(t, []caller{r1, r2}[i%2], tn, body)
	}))
	expectTally(t, got, map[string]int{"created": 1, "409 SLOT_UNAVAILABLE": 20})
	h.expectNoDoubleBooking(t)
}

func TestConcurrencyClaim_OneCodeOneOwner(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimrace")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil)).Booking.Attendee.ID
	code := h.claimCode(t, tn, att).Code
	customers := make([]caller, 10)
	for i := range customers {
		customers[i], _ = h.newCustomer(t, fmt.Sprintf("Customer %d", i))
	}
	won := 0
	for _, o := range fire(len(customers), func(i int) (int, envelope) { return h.claim(t, customers[i], code) }) {
		switch {
		case o.status == 200:
			won++
		case o.code != "NOT_FOUND":
			t.Errorf("loser got %d %s", o.status, o.code)
		}
	}
	if won != 1 {
		t.Fatalf("%d customers claimed one profile", won)
	}
}

// Guesses in parallel are all counted.
func TestConcurrencyClaim_ParallelMissesAreCounted(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimguess")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "10:00"), nil)).Booking.Attendee.ID
	code := h.claimCode(t, tn, att).Code
	c, _ := h.newCustomer(t, "Guesser")
	fire(20, func(int) (int, envelope) { return h.claim(t, c, wrongCode(code)) })
	if n := h.count(t, `SELECT count(*) FROM claim_misses WHERE user_id = $1`, c.userID); n != 5 {
		t.Fatalf("counted misses = %d, want 5 and then no more lookups", n)
	}
	status, env := h.claim(t, c, code)
	expectError(t, "right code after parallel misses", status, env, 404, "NOT_FOUND")
}

// A claim while the desk books for the same profile: whoever is second sees
// the other's work, so no booking is left without its account.
func TestConcurrencyClaim_WhileTheDeskBooks(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "claimdesk")
	att := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, tue(t, "09:00"), nil)).Booking.Attendee.ID
	code := h.claimCode(t, tn, att).Code
	c, _ := h.newCustomer(t, "Abebe")
	for i, o := range fire(3, func(i int) (int, envelope) {
		if i == 0 {
			return h.claim(t, c, code)
		}
		return h.deskBook(t, tn.owner, tn, deskBody(tn, tue(t, []string{"", "10:00", "11:00"}[i]), knownPerson(att)))
	}) {
		if o.status >= 300 {
			t.Errorf("request %d = %d %s", i, o.status, o.code)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE attendee_id = $1 AND booking_account_id = $2 AND overlap_key = $1`, att, c.userID); n != 3 {
		t.Fatalf("bookings on the account = %d, want 3", n)
	}
}
