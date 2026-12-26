package http_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
)

type moneyJSON struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}

type quoteJSON struct {
	PolicyVersionID   string     `json:"policy_version_id"`
	Total             moneyJSON  `json:"total"`
	Deposit           moneyJSON  `json:"deposit"`
	Balance           moneyJSON  `json:"balance"`
	DepositDeadlineAt *time.Time `json:"deposit_deadline_at"`
	ExpiresAt         *time.Time `json:"expires_at"`
	Cancellation      struct {
		CutoffAt        time.Time `json:"cutoff_at"`
		LateConsequence string    `json:"late_consequence"`
	} `json:"cancellation"`
}

type bookingJSON struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Status  string `json:"status"`
	Staff   struct {
		ID string `json:"id"`
	} `json:"staff"`
	Appointment struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	} `json:"appointment"`
	Snapshot struct {
		Total           moneyJSON `json:"total"`
		Deposit         moneyJSON `json:"deposit"`
		DurationMinutes int       `json:"duration_minutes"`
	} `json:"snapshot"`
	PaymentStatus string     `json:"payment_status"`
	Balance       moneyJSON  `json:"balance"`
	ExpiresAt     *time.Time `json:"expires_at"`
}

// newCustomer returns a signed-in customer and their self attendee.
func (h *providerHarness) newCustomer(t *testing.T, name string) (caller, string) {
	t.Helper()
	c := caller{userID: h.newUser(t, name, false)}
	return c, h.scan1(t, `SELECT id FROM attendee_profiles WHERE owner_user_id = $1`, c.userID)
}

func (h *providerHarness) scan1(t *testing.T, sql string, args ...any) string {
	t.Helper()
	var out string
	if err := h.ownerPool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("scan %q: %v", sql, err)
	}
	return out
}

func (h *providerHarness) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var out int
	if err := h.ownerPool.QueryRow(context.Background(), sql, args...).Scan(&out); err != nil {
		t.Fatalf("count %q: %v", sql, err)
	}
	return out
}

// tue returns a local New York time on Tuesday 2026-06-02.
func tue(t *testing.T, hhmm string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04", tuesday+" "+hhmm, newYork(t))
	if err != nil {
		t.Fatal(err)
	}
	return at.UTC()
}

// bookBody is a booking request for the tenant's default service and policy.
func bookBody(tn tenant, attendeeID string, start time.Time, change map[string]any) map[string]any {
	body := map[string]any{
		"provider_id": tn.providerID, "service_id": tn.serviceID, "option_ids": []string{},
		"start": start.Format(time.RFC3339), "attendee_id": attendeeID,
		"policy_version_id": tn.policyID, "accepted_total_minor": 50000,
	}
	for k, v := range change {
		body[k] = v
	}
	return body
}

func (h *providerHarness) book(t *testing.T, c caller, body map[string]any) (int, envelope) {
	t.Helper()
	return h.doKey(t, c, http.MethodPost, "/v1/bookings", id.NewUUID(), body)
}

func (h *providerHarness) mustBook(t *testing.T, c caller, body map[string]any) bookingJSON {
	t.Helper()
	status, env := h.book(t, c, body)
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/bookings = %d %+v", status, env.Error)
	}
	var b bookingJSON
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// setPolicy adds a policy version and makes it the default.
func (h *providerHarness) setPolicy(t *testing.T, tn *tenant, consequence, depositType string, depositValue int) {
	t.Helper()
	base := "/v1/providers/" + tn.providerID
	var pol idOnly
	h.must(t, tn.owner, http.MethodPost, base+"/policies", map[string]any{
		"cancellation_cutoff_hours": 24, "late_cancel_consequence": consequence,
		"reschedule_limit": 2, "deposit_type": depositType, "deposit_value": depositValue,
	}, &pol)
	tn.policyID = pol.ID
	h.must(t, tn.owner, http.MethodPut, base+"/default-policy", map[string]any{"policy_version_id": pol.ID}, nil)
}

func (h *providerHarness) takeDeposits(t *testing.T, tn *tenant) {
	t.Helper()
	h.exec(t, `UPDATE providers SET payment_instructions = 'Zelle 212 555 0123' WHERE id = $1`, tn.providerID)
	h.setPolicy(t, tn, "deposit_forfeited", "percent", 3000)
}

func TestBookingCreate_InstantServiceIsConfirmedWithEverythingRecorded(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "instant")
	c, att := h.newCustomer(t, "Selam")
	start := tue(t, "10:00")

	req := map[string]any{
		"provider_id": tn.providerID, "service_id": tn.serviceID, "option_ids": []string{tn.optionID},
		"start": start.Format(time.RFC3339), "attendee_id": att,
	}
	var q quoteJSON
	h.must(t, c, http.MethodPost, "/v1/quotes", req, &q)
	if q.PolicyVersionID != tn.policyID || q.Total.AmountMinor != 60000 || q.Deposit.AmountMinor != 0 ||
		q.Balance.AmountMinor != 60000 || q.ExpiresAt != nil || q.DepositDeadlineAt != nil ||
		q.Cancellation.LateConsequence != "strike" || !q.Cancellation.CutoffAt.Equal(start.Add(-24*time.Hour)) {
		t.Fatalf("quote = %+v", q)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings`); n != 0 {
		t.Fatalf("a quote created %d bookings", n)
	}

	b := h.mustBook(t, c, bookBody(tn, att, start, map[string]any{
		"option_ids": []string{tn.optionID}, "accepted_total_minor": q.Total.AmountMinor,
	}))
	if b.Status != "confirmed" || b.Version != 1 || b.Staff.ID != tn.staffID || b.PaymentStatus != "not_required" ||
		b.ExpiresAt != nil || !b.Appointment.Start.Equal(start) || !b.Appointment.End.Equal(start.Add(time.Hour)) ||
		b.Snapshot.DurationMinutes != 60 || b.Snapshot.Total.AmountMinor != 60000 {
		t.Fatalf("booking = %+v", b)
	}
	if got := h.scan1(t, `SELECT policy_version_id FROM bookings WHERE id = $1`, b.ID); got != q.PolicyVersionID {
		t.Fatalf("stored policy = %s, want the quoted %s", got, q.PolicyVersionID)
	}
	for what, sql := range map[string]string{
		"history":       `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'created' AND actor_role = 'customer'`,
		"live token":    `SELECT count(*) FROM manage_tokens WHERE booking_id = $1 AND consumed_at IS NULL`,
		"booking event": `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = 'booking.created' AND aggregate_version = 1`,
		// Booked 19 hours ahead: too late for the 24 hour reminder.
		"skipped h24":  `SELECT count(*) FROM reminders WHERE booking_id = $1 AND kind = 'h24' AND status = 'skipped'`,
		"scheduled h2": `SELECT count(*) FROM reminders WHERE booking_id = $1 AND kind = 'h2' AND status = 'scheduled'`,
	} {
		if n := h.count(t, sql, b.ID); n != 1 {
			t.Errorf("%s rows = %d, want 1", what, n)
		}
	}
	if n := h.count(t, `SELECT count(*) FROM ledger_entries`); n != 0 {
		t.Errorf("ledger entries = %d without a deposit", n)
	}

	// The slot leaves availability at once, straight from PostgreSQL.
	av := h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1"))
	if got, want := localTimes(t, av.Days[0].Slots), []string{"09:00", "09:15", "11:00", "11:15"}; !reflect.DeepEqual(got, want) {
		t.Errorf("slots after booking = %v, want %v", got, want)
	}
}

func TestBookingCreate_ApprovalAndDepositStartPending(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		approval        bool
		deposit         bool
		response, depWn int
		start           string
		wantHold        time.Duration // from now
	}{
		{"approval", true, false, 120, 60, "10:00", 2 * time.Hour},
		{"deposit", false, true, 120, 60, "10:00", time.Hour},
		{"both take the shorter window", true, true, 120, 60, "10:00", time.Hour},
		// 09:00 local is 18 h away; minus the 60 minute cutoff leaves 17 h.
		{"capped by the approval cutoff", true, false, 1440, 60, "09:00", 17 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t)
			tn := h.bookableTenant(t, "pending")
			if tt.deposit {
				h.takeDeposits(t, &tn)
			}
			mode := "instant"
			if tt.approval {
				mode = "approval"
			}
			h.exec(t, `UPDATE providers SET booking_mode = $2, response_window_minutes = $3, deposit_window_minutes = $4 WHERE id = $1`,
				tn.providerID, mode, tt.response, tt.depWn)
			c, att := h.newCustomer(t, "Selam")

			b := h.mustBook(t, c, bookBody(tn, att, tue(t, tt.start), nil))
			want := h.clock.Now().Add(tt.wantHold)
			if b.Status != "pending" || b.ExpiresAt == nil || !b.ExpiresAt.Equal(want) {
				t.Fatalf("status %s expires %v, want pending until %v", b.Status, b.ExpiresAt, want)
			}
			owed := h.count(t, `SELECT coalesce(sum(amount_minor), 0) FROM ledger_entries WHERE booking_id = $1 AND entry_type = 'owed'`, b.ID)
			if tt.deposit && (b.PaymentStatus != "awaiting" || owed != 15000 || b.Snapshot.Deposit.AmountMinor != 15000 || b.Balance.AmountMinor != 35000) {
				t.Errorf("deposit booking = %+v, owed %d", b, owed)
			}
			if !tt.deposit && (b.PaymentStatus != "not_required" || owed != 0) {
				t.Errorf("payment = %s, owed %d", b.PaymentStatus, owed)
			}
		})
	}
}

// Every rejection of POST /v1/bookings, checked on the quote too where the
// quote runs the same rule (TSP §4.5, §4.6).
func TestBookingCreate_Rejections(t *testing.T) {
	t.Parallel()
	const bookingOnly = true
	tests := []struct {
		name        string
		arrange     func(h *providerHarness, tn *tenant, c caller, att string)
		start       string
		change      func(h *providerHarness, tn tenant) map[string]any
		status      int
		code        string
		bookingOnly bool
	}{
		{name: "unknown provider", change: func(*providerHarness, tenant) map[string]any {
			return map[string]any{"provider_id": id.New(id.Provider)}
		}, status: 404, code: "NOT_FOUND"},
		{name: "unverified provider", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.exec(t, `UPDATE providers SET status = 'applied' WHERE id = $1`, tn.providerID)
		}, status: 404, code: "NOT_FOUND"},
		{name: "suspended provider", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, tn.providerID)
		}, status: 409, code: "PROVIDER_NOT_BOOKABLE"},
		{name: "service of another provider", change: func(h *providerHarness, _ tenant) map[string]any {
			return map[string]any{"service_id": h.bookableTenant(t, "other").serviceID}
		}, status: 404, code: "NOT_FOUND"},
		{name: "staff of another provider", change: func(h *providerHarness, _ tenant) map[string]any {
			return map[string]any{"staff_id": h.bookableTenant(t, "other").staffID}
		}, status: 404, code: "NOT_FOUND"},
		{name: "someone else's attendee", change: func(h *providerHarness, _ tenant) map[string]any {
			_, other := h.newCustomer(t, "Stranger")
			return map[string]any{"attendee_id": other}
		}, status: 404, code: "NOT_FOUND"},
		{name: "option of another service", change: func(h *providerHarness, _ tenant) map[string]any {
			return map[string]any{"option_ids": []string{h.bookableTenant(t, "other").optionID}}
		}, status: 400, code: "VALIDATION_FAILED"},
		{name: "start with seconds", change: func(*providerHarness, tenant) map[string]any {
			return map[string]any{"start": "2026-06-02T07:00:30Z"}
		}, status: 400, code: "VALIDATION_FAILED"},
		{name: "staff who does not do the service", change: func(h *providerHarness, tn tenant) map[string]any {
			var s idOnly
			h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff", map[string]any{"display_name": "Dawit"}, &s)
			return map[string]any{"staff_id": s.ID}
		}, status: 422, code: "STAFF_NOT_ELIGIBLE"},
		{name: "deposit without payment instructions", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.setPolicy(t, tn, "none", "fixed", 10000)
			h.exec(t, `UPDATE providers SET payment_instructions = NULL WHERE id = $1`, tn.providerID)
		}, status: 422, code: "SERVICE_NOT_BOOKABLE"},
		{name: "changed policy", change: func(h *providerHarness, tn tenant) map[string]any {
			h.setPolicy(t, &tn, "none", "none", 0)
			return nil
		}, status: 409, code: "POLICY_CHANGED", bookingOnly: bookingOnly},
		{name: "changed price", change: func(*providerHarness, tenant) map[string]any {
			return map[string]any{"accepted_total_minor": 49999}
		}, status: 409, code: "PRICE_CHANGED", bookingOnly: bookingOnly},
		{name: "account under review", arrange: func(h *providerHarness, _ *tenant, c caller, _ string) {
			h.exec(t, `UPDATE users SET account_status = 'under_review' WHERE id = $1`, c.userID)
		}, status: 422, code: "ACCOUNT_UNDER_REVIEW"},
		{name: "three active strikes", arrange: func(h *providerHarness, _ *tenant, c caller, _ string) {
			h.addStrikes(t, c, 3, "active", h.clock.Now().Add(time.Hour))
		}, status: 422, code: "DEPOSIT_REQUIRED"},
		{name: "phone not verified", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.exec(t, `UPDATE providers SET require_verified_phone = true WHERE id = $1`, tn.providerID)
		}, status: 422, code: "VERIFIED_PHONE_REQUIRED"},
		{name: "outside working hours", start: "12:30", status: 422, code: "OUTSIDE_WORKING_HOURS"},
		{name: "running past the end of the shift", start: "11:30", status: 422, code: "OUTSIDE_WORKING_HOURS"},
		{name: "during a manual block", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.addTimeOff(t, *tn, tn.staffID, "manual_block", tue(t, "10:30"), tue(t, "11:00"), "Errand")
		}, status: 422, code: "OUTSIDE_WORKING_HOURS"},
		{name: "too little notice", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.exec(t, `UPDATE providers SET min_notice_minutes = 1441 WHERE id = $1`, tn.providerID)
		}, status: 422, code: "NOTICE_TOO_SHORT"},
		{name: "no time left to approve", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			h.exec(t, `UPDATE providers SET booking_mode = 'approval', approval_cutoff_minutes = 720 WHERE id = $1`, tn.providerID)
			h.clock.Set(tue(t, "10:00").Add(-12 * time.Hour))
		}, status: 422, code: "NOTICE_TOO_SHORT"},
		{name: "too far ahead", change: func(*providerHarness, tenant) map[string]any {
			return map[string]any{"start": tue(t, "10:00").AddDate(0, 0, 63).Format(time.RFC3339)}
		}, status: 422, code: "BEYOND_MAX_ADVANCE"},
		{name: "slot taken", arrange: func(h *providerHarness, tn *tenant, _ caller, _ string) {
			other, otherAtt := h.newCustomer(t, "First")
			h.mustBook(t, other, bookBody(*tn, otherAtt, tue(t, "10:30"), nil))
		}, status: 409, code: "SLOT_UNAVAILABLE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newProviderHarness(t)
			tn := h.bookableTenant(t, "rejects")
			c, att := h.newCustomer(t, "Selam")
			if tt.arrange != nil {
				tt.arrange(h, &tn, c, att)
			}
			start := "10:00"
			if tt.start != "" {
				start = tt.start
			}
			body := bookBody(tn, att, tue(t, start), nil)
			if tt.change != nil {
				for k, v := range tt.change(h, tn) {
					body[k] = v
				}
			}
			before := h.count(t, `SELECT count(*) FROM bookings`)
			if !tt.bookingOnly {
				status, env := h.do(t, c, http.MethodPost, "/v1/quotes", body)
				expectError(t, "quote", status, env, tt.status, tt.code)
			}
			status, env := h.book(t, c, body)
			expectError(t, "booking", status, env, tt.status, tt.code)
			if after := h.count(t, `SELECT count(*) FROM bookings`); after != before {
				t.Errorf("a rejected request changed the booking count from %d to %d", before, after)
			}
		})
	}
}

func (h *providerHarness) addStrikes(t *testing.T, c caller, n int, status string, expires time.Time) {
	t.Helper()
	for range n {
		h.exec(t, `INSERT INTO strikes (id, user_id, carried_over, status, activates_at, expires_at, created_at, updated_at)
			VALUES ($1, $2, true, $3, $4, $5, $4, $4)`, id.New(id.Strike), c.userID, status, h.clock.Now().Add(-time.Hour), expires)
	}
}

func TestBookingCreate_ExpiredStrikesAndDepositsLiftTheDepositRule(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "strikes")
	lapsed, lapsedAtt := h.newCustomer(t, "Lapsed")
	h.addStrikes(t, lapsed, 3, "active", h.clock.Now()) // past expires_at, not yet swept
	h.addStrikes(t, lapsed, 2, "pending", h.clock.Now().Add(time.Hour))
	h.mustBook(t, lapsed, bookBody(tn, lapsedAtt, tue(t, "09:00"), nil))

	struck, struckAtt := h.newCustomer(t, "Struck")
	h.addStrikes(t, struck, 3, "active", h.clock.Now().Add(time.Hour))
	h.exec(t, `UPDATE providers SET require_verified_phone = true WHERE id = $1`, tn.providerID)
	h.takeDeposits(t, &tn)
	if b := h.mustBook(t, struck, bookBody(tn, struckAtt, tue(t, "10:00"), nil)); b.Status != "pending" {
		t.Errorf("deposit booking = %s, want pending", b.Status)
	}
}

func TestBookingCreate_Idempotency(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "idem")
	c, att := h.newCustomer(t, "Selam")
	body := bookBody(tn, att, tue(t, "10:00"), nil)

	status, env := h.do(t, c, http.MethodPost, "/v1/bookings", body)
	expectError(t, "no key", status, env, 400, "IDEMPOTENCY_KEY_REQUIRED")

	const key = "tap-0001"
	first, firstEnv := h.doKey(t, c, http.MethodPost, "/v1/bookings", key, body)
	again, againEnv := h.doKey(t, c, http.MethodPost, "/v1/bookings", key, body)
	if first != 201 || again != 201 || string(firstEnv.Data) != string(againEnv.Data) {
		t.Fatalf("replay = %d then %d, same body %v", first, again, string(firstEnv.Data) == string(againEnv.Data))
	}
	if n := h.count(t, `SELECT count(*) FROM bookings`); n != 1 {
		t.Fatalf("bookings = %d, want 1", n)
	}
	status, env = h.doKey(t, c, http.MethodPost, "/v1/bookings", key, bookBody(tn, att, tue(t, "11:00"), nil))
	expectError(t, "same key, other body", status, env, 422, "IDEMPOTENCY_KEY_REUSED")

	// AC-012: a stored rejection stays a rejection after the slot frees.
	late, lateAtt := h.newCustomer(t, "Late")
	lateBody := bookBody(tn, lateAtt, tue(t, "10:00"), nil)
	status, env = h.doKey(t, late, http.MethodPost, "/v1/bookings", key, lateBody)
	expectError(t, "taken", status, env, 409, "SLOT_UNAVAILABLE")
	h.exec(t, `UPDATE bookings SET status = 'cancelled'`)
	status, env = h.doKey(t, late, http.MethodPost, "/v1/bookings", key, lateBody)
	expectError(t, "taken, retried after it freed", status, env, 409, "SLOT_UNAVAILABLE")
	if status, _ = h.book(t, late, lateBody); status != 201 {
		t.Fatalf("a new tap on the freed slot = %d, want 201", status)
	}
}

// AC-016: the cleanup buffer blocks the staff member; the range is half-open.
func TestBookingCreate_RejectsOverlapIncludingBuffer(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "buffer")
	h.exec(t, `UPDATE services SET duration_minutes = 30, buffer_after_minutes = 10 WHERE id = $1`, tn.serviceID)
	a, attA := h.newCustomer(t, "A")
	b, attB := h.newCustomer(t, "B")
	h.mustBook(t, a, bookBody(tn, attA, tue(t, "10:00"), nil))
	status, env := h.book(t, b, bookBody(tn, attB, tue(t, "10:30"), nil))
	expectError(t, "inside the buffer", status, env, 409, "SLOT_UNAVAILABLE")
	h.mustBook(t, b, bookBody(tn, attB, tue(t, "10:40"), nil))
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE NOT staff_blocked_during @> appointment_during`); n != 0 {
		t.Errorf("%d bookings outside their blocked range", n)
	}
}

func TestBookingCreate_AttendeeOverlapLinksTheOtherBooking(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	one, two := h.bookableTenant(t, "one"), h.bookableTenant(t, "two")
	c, att := h.newCustomer(t, "Selam")
	first := h.mustBook(t, c, bookBody(one, att, tue(t, "10:00"), nil))

	body := bookBody(two, att, tue(t, "10:30"), nil)
	qs, qe := h.do(t, c, http.MethodPost, "/v1/quotes", body)
	expectError(t, "quote", qs, qe, 409, "ATTENDEE_OVERLAP")
	bs, be := h.book(t, c, body)
	expectError(t, "booking", bs, be, 409, "ATTENDEE_OVERLAP")
	for _, env := range []envelope{qe, be} {
		if got := errDetails(env)["booking_id"]; got != first.ID {
			t.Errorf("details.booking_id = %v, want %s", got, first.ID)
		}
	}
	h.mustBook(t, c, bookBody(two, att, tue(t, "10:45"), nil)) // back to back
}

// AC-049 / S06-AC2: a hold nobody swept does not block, and is expired with
// its history, money and events.
func TestBookingCreate_LazilyExpiresOverdueHolds(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "lazy")
	other := h.bookableTenant(t, "lazy-other")
	h.takeDeposits(t, &tn)
	h.takeDeposits(t, &other)
	a, attA := h.newCustomer(t, "A")
	b, attB := h.newCustomer(t, "B")
	onStaff := h.mustBook(t, a, bookBody(tn, attA, tue(t, "10:00"), nil))
	ownElsewhere := h.mustBook(t, b, bookBody(other, attB, tue(t, "10:15"), nil))

	// One second before the deadline both still block.
	h.clock.Set(onStaff.ExpiresAt.Add(-time.Second))
	status, env := h.book(t, b, bookBody(tn, attB, tue(t, "10:00"), nil))
	expectError(t, "before the deadline", status, env, 409, "SLOT_UNAVAILABLE")

	h.clock.Set(*onStaff.ExpiresAt)
	var read bookingJSON
	h.must(t, a, http.MethodGet, "/v1/bookings/"+onStaff.ID, nil, &read)
	if read.Status != "expired" || read.PaymentStatus != "released" {
		t.Errorf("unswept hold reads %s/%s, want expired/released", read.Status, read.PaymentStatus)
	}
	h.mustBook(t, b, bookBody(tn, attB, tue(t, "10:00"), nil))

	for _, old := range []bookingJSON{onStaff, ownElsewhere} {
		if got := h.scan1(t, `SELECT status || '/' || payment_status || '/' || version FROM bookings WHERE id = $1`, old.ID); got != "expired/released/2" {
			t.Errorf("old hold = %s, want expired/released/2", got)
		}
		for what, sql := range map[string]string{
			"history":  `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'lazy_expired' AND actor_role = 'system'`,
			"event":    `SELECT count(*) FROM outbox_events WHERE aggregate_id = $1 AND event_type = 'booking.expired' AND aggregate_version = 2`,
			"released": `SELECT count(*) FROM ledger_entries WHERE booking_id = $1 AND entry_type = 'released' AND amount_minor = 15000`,
		} {
			if n := h.count(t, sql, old.ID); n != 1 {
				t.Errorf("%s rows = %d, want 1", what, n)
			}
		}
	}
}

// FR-010: any-staff requests go to whoever has the fewest bookings that day,
// counting everyone's bookings and not only the caller's.
func TestBookingCreate_AnyStaffPrefersTheLeastBookedThatDay(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "ranking")
	staff := h.addStaff(t, tn, 1)
	slices.Sort(staff)
	first, firstAtt := h.newCustomer(t, "First")
	if b := h.mustBook(t, first, bookBody(tn, firstAtt, tue(t, "09:00"), nil)); b.Staff.ID != staff[0] {
		t.Fatalf("with equal counts staff = %s, want the lowest ID %s", b.Staff.ID, staff[0])
	}
	second, secondAtt := h.newCustomer(t, "Second")
	if b := h.mustBook(t, second, bookBody(tn, secondAtt, tue(t, "11:00"), nil)); b.Staff.ID != staff[1] {
		t.Errorf("staff = %s, want the less booked %s", b.Staff.ID, staff[1])
	}
	third, thirdAtt := h.newCustomer(t, "Third")
	if b := h.mustBook(t, third, bookBody(tn, thirdAtt, tue(t, "11:00").AddDate(0, 0, 1), nil)); b.Staff.ID != staff[0] {
		t.Errorf("another day's staff = %s, want %s", b.Staff.ID, staff[0])
	}
}

// AC-008: later changes to the service do not reach the booking.
func TestBooking_SnapshotSurvivesServiceChanges(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "snapshot")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	_, before := h.do(t, c, http.MethodGet, "/v1/bookings/"+b.ID, nil)
	h.exec(t, `UPDATE services SET name = 'Renamed', price_minor = 1, duration_minutes = 5, deleted_at = now() WHERE id = $1`, tn.serviceID)
	h.setPolicy(t, &tn, "none", "none", 0)
	h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, tn.providerID)
	status, after := h.do(t, c, http.MethodGet, "/v1/bookings/"+b.ID, nil)
	if status != 200 || string(before.Data) != string(after.Data) {
		t.Fatalf("booking changed (%d):\n%s\n%s", status, before.Data, after.Data)
	}
}

func TestBookingCreate_CapsCountOnlyLiveCustomerBookings(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	c, att := h.newCustomer(t, "Selam")
	tn := h.bookableTenant(t, "cap")
	h.mustBook(t, c, bookBody(tn, att, tue(t, "09:00"), nil))
	h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	status, env := h.book(t, c, bookBody(tn, att, tue(t, "11:00"), nil))
	expectError(t, "third at one provider", status, env, 422, "BOOKING_CAP_REACHED")
	if d := errDetails(env); d["cap"] != "provider" || d["limit"] != float64(2) {
		t.Errorf("details = %v", d)
	}
	// Bookings the business made for the customer do not count.
	h.exec(t, `UPDATE bookings SET created_by_role = 'receptionist'`)
	h.mustBook(t, c, bookBody(tn, att, tue(t, "11:00"), nil))

	// Four on one local day, over several providers.
	h.exec(t, `UPDATE bookings SET status = 'cancelled'`)
	for i, at := range []string{"09:00", "09:45", "10:30"} {
		h.mustBook(t, c, bookBody(h.bookableTenant(t, fmt.Sprintf("day-%d", i)), att, tue(t, at), nil))
	}
	last := h.bookableTenant(t, "day-last")
	h.addRule(t, last, last.staffID, 1, "13:00", "18:00")
	h.addRule(t, last, last.staffID, 2, "09:00", "12:00")
	h.mustBook(t, c, bookBody(last, att, tue(t, "13:00"), nil))
	fifth := h.bookableTenant(t, "day-fifth")
	h.addRule(t, fifth, fifth.staffID, 1, "13:00", "18:00")
	status, env = h.book(t, c, bookBody(fifth, att, tue(t, "15:00"), nil))
	expectError(t, "fifth on one day", status, env, 422, "BOOKING_CAP_REACHED")
	if d := errDetails(env); d["cap"] != "day" || d["limit"] != float64(4) {
		t.Errorf("details = %v", d)
	}
	h.mustBook(t, c, bookBody(last, att, tue(t, "09:00").AddDate(0, 0, 1), nil)) // the next day is free
}

func TestBookings_ListScopesPaginationAndHistory(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	c, att := h.newCustomer(t, "Selam")
	var ids []string
	for i, at := range []string{"09:00", "10:00", "11:00"} {
		ids = append(ids, h.mustBook(t, c, bookBody(h.bookableTenant(t, fmt.Sprintf("list-%d", i)), att, tue(t, at), nil)).ID)
	}
	type page struct {
		Items      []bookingJSON `json:"items"`
		NextCursor *string       `json:"next_cursor"`
	}
	list := func(query string) ([]string, *string) {
		var p page
		h.must(t, c, http.MethodGet, "/v1/bookings?"+query, nil, &p)
		out := []string{}
		for _, b := range p.Items {
			out = append(out, b.ID)
		}
		return out, p.NextCursor
	}
	got, next := list("scope=upcoming&limit=2")
	if !slices.Equal(got, ids[:2]) || next == nil {
		t.Fatalf("first page = %v, next %v", got, next)
	}
	if got, end := list("scope=upcoming&limit=2&cursor=" + *next); !slices.Equal(got, ids[2:]) || end != nil {
		t.Fatalf("second page = %v, next %v", got, end)
	}
	status, env := h.do(t, c, http.MethodGet, "/v1/bookings?scope=past&cursor="+*next, nil)
	expectError(t, "cursor of the other scope", status, env, 400, "VALIDATION_FAILED")
	status, env = h.do(t, c, http.MethodGet, "/v1/bookings?scope=all", nil)
	expectError(t, "unknown scope", status, env, 400, "VALIDATION_FAILED")

	// Cancelled now and ended later both move to past, latest first.
	h.exec(t, `UPDATE bookings SET status = 'cancelled' WHERE id = $1`, ids[2])
	h.clock.Set(tue(t, "09:45"))
	if got, _ := list("scope=upcoming"); !slices.Equal(got, ids[1:2]) {
		t.Errorf("upcoming = %v, want %v", got, ids[1:2])
	}
	if got, _ := list("scope=past"); !slices.Equal(got, []string{ids[2], ids[0]}) {
		t.Errorf("past = %v", got)
	}

	var hist struct {
		Items []struct {
			Action           string         `json:"action"`
			ActorDisplayName string         `json:"actor_display_name"`
			After            map[string]any `json:"after"`
		} `json:"items"`
	}
	h.must(t, c, http.MethodGet, "/v1/bookings/"+ids[0]+"/history", nil, &hist)
	if len(hist.Items) != 1 || hist.Items[0].Action != "created" || hist.Items[0].ActorDisplayName != "Selam" || hist.Items[0].After["status"] != "confirmed" {
		t.Errorf("history = %+v", hist.Items)
	}
}

func TestBookings_AreHiddenFromEveryoneElse(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "hidden")
	c, att := h.newCustomer(t, "Selam")
	b := h.mustBook(t, c, bookBody(tn, att, tue(t, "10:00"), nil))
	stranger, _ := h.newCustomer(t, "Stranger")
	for _, path := range []string{"/v1/bookings/" + b.ID, "/v1/bookings/" + b.ID + "/history"} {
		// The business reads bookings through its own routes, not this one.
		for _, who := range []caller{stranger, tn.owner} {
			status, env := h.do(t, who, http.MethodGet, path, nil)
			expectError(t, path, status, env, 404, "NOT_FOUND")
		}
		status, env := h.do(t, anonymous, http.MethodGet, path, nil)
		expectError(t, path, status, env, 401, "UNAUTHENTICATED")
	}
	for _, r := range [][2]string{{"GET", "/v1/bookings?scope=upcoming"}, {"GET", "/v1/me/attendees"}, {"POST", "/v1/quotes"}, {"POST", "/v1/bookings"}} {
		status, env := h.doKey(t, anonymous, r[0], r[1], "tap-0001", map[string]any{})
		expectError(t, r[1], status, env, 401, "UNAUTHENTICATED")
	}

	// RLS alone gives the same answer, whatever a query forgets.
	otherStaff := id.New(id.Staff)
	for _, tt := range []struct {
		name  string
		scope repository.Scope
		want  int
	}{
		{"customer", repository.Scope{Kind: repository.ScopeCustomer, UserID: c.userID}, 1},
		{"stranger", repository.Scope{Kind: repository.ScopeCustomer, UserID: stranger.userID}, 0},
		{"public", repository.Scope{Kind: repository.ScopePublic}, 0},
		{"business", repository.Scope{Kind: repository.ScopeProvider, UserID: tn.owner.userID, ProviderID: tn.providerID}, 1},
		{"own calendar", repository.Scope{Kind: repository.ScopeProvider, UserID: c.userID, ProviderID: tn.providerID, StaffID: tn.staffID}, 1},
		{"another calendar", repository.Scope{Kind: repository.ScopeProvider, UserID: c.userID, ProviderID: tn.providerID, StaffID: otherStaff}, 0},
		{"another business", repository.Scope{Kind: repository.ScopeProvider, UserID: c.userID, ProviderID: id.New(id.Provider)}, 0},
	} {
		for _, table := range []string{"bookings", "booking_history", "reminders", "manage_tokens"} {
			err := h.db.InTx(context.Background(), tt.scope, func(ctx context.Context, tx pgx.Tx) error {
				var n int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n); err != nil {
					return err
				}
				if (n > 0) != (tt.want > 0) {
					t.Errorf("%s sees %d rows of %s", tt.name, n, table)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, sql := range []string{`DELETE FROM bookings`, `UPDATE booking_history SET action = 'x'`, `DELETE FROM ledger_entries`} {
		err := h.db.InTx(context.Background(), repository.Scope{Kind: repository.ScopeAdmin, UserID: c.userID}, func(ctx context.Context, tx pgx.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		})
		if err == nil {
			t.Errorf("%q was allowed", sql)
		}
	}
}

func TestPublicProviderPage(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "page-one")
	var unbookable idOnly // no eligible staff
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/services", map[string]any{
		"name": "Shave", "duration_minutes": 20, "price_minor": 20000,
	}, &unbookable)

	type pageJSON struct {
		Slug              string `json:"slug"`
		AcceptingBookings bool   `json:"accepting_bookings"`
		Services          []struct {
			ID               string            `json:"id"`
			Options          []json.RawMessage `json:"options"`
			EligibleStaffIDs []string          `json:"eligible_staff_ids"`
		} `json:"services"`
		Staff []idOnly `json:"staff"`
	}
	check := func(accepting bool) {
		t.Helper()
		var p pageJSON
		h.must(t, anonymous, http.MethodGet, "/v1/public/providers/page-one", nil, &p)
		if p.AcceptingBookings != accepting || len(p.Staff) != 1 || len(p.Services) != 1 || p.Services[0].ID != tn.serviceID ||
			len(p.Services[0].Options) != 1 || !slices.Equal(p.Services[0].EligibleStaffIDs, []string{tn.staffID}) {
			t.Fatalf("page = %+v", p)
		}
	}
	check(true)
	h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, tn.providerID)
	check(false)
	status, env := h.do(t, anonymous, http.MethodGet, availabilityPath(tn, "&from_date="+tuesday), nil)
	expectError(t, "availability of a suspended business", status, env, 404, "NOT_FOUND")

	var reviews items[json.RawMessage]
	h.must(t, anonymous, http.MethodGet, "/v1/public/providers/page-one/reviews", nil, &reviews)
	if reviews.Items == nil || len(reviews.Items) != 0 {
		t.Errorf("reviews = %v, want an empty list", reviews.Items)
	}
	h.exec(t, `UPDATE providers SET status = 'applied' WHERE id = $1`, tn.providerID)
	for _, slug := range []string{"page-one", "nobody-here", "Bad%20Slug", strings.Repeat("a", 60)} {
		for _, suffix := range []string{"", "/reviews"} {
			status, env := h.do(t, anonymous, http.MethodGet, "/v1/public/providers/"+slug+suffix, nil)
			expectError(t, slug+suffix, status, env, 404, "NOT_FOUND")
		}
	}
}
