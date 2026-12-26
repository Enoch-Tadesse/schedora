package http_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/availcache"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/testutil"
	"github.com/schedora/schedora/internal/usecase"
	"github.com/schedora/schedora/internal/worker"
)

// The harness clock is Monday 2026-06-01 19:00 UTC, 15:00 in New York.
// Tuesday 2026-06-02 (weekday 1) is the usual test date.
const tuesday = "2026-06-02"

type slotJSON struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	StaffIDs []string  `json:"staff_ids"`
}

type availabilityJSON struct {
	TimeZone string `json:"time_zone"`
	Days     []struct {
		LocalDate string     `json:"local_date"`
		Slots     []slotJSON `json:"slots"`
	} `json:"days"`
}

func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func (h *providerHarness) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := h.ownerPool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("exec %q: %v", sql, err)
	}
}

func (h *providerHarness) verify(t *testing.T, tn tenant) {
	t.Helper()
	h.exec(t, `UPDATE providers SET status = 'verified', verified_at = now() WHERE id = $1`, tn.providerID)
}

// addRule inserts a schedule rule; staffID "" is opening hours.
func (h *providerHarness) addRule(t *testing.T, tn tenant, staffID string, weekday int, start, end string) string {
	t.Helper()
	ruleID := id.New(id.ScheduleRule)
	var staff any
	if staffID != "" {
		staff = staffID
	}
	h.exec(t, `INSERT INTO schedule_rules (id, provider_id, staff_id, weekday, start_local, end_local, effective_from)
		VALUES ($1, $2, $3, $4, $5, $6, '2026-01-01')`, ruleID, tn.providerID, staff, weekday, start, end)
	return ruleID
}

func (h *providerHarness) addTimeOff(t *testing.T, tn tenant, staffID, kind string, from, to time.Time, reason string) string {
	t.Helper()
	toID := id.New(id.TimeOff)
	var staff any
	if staffID != "" {
		staff = staffID
	}
	h.exec(t, `INSERT INTO time_off (id, provider_id, staff_id, kind, during, reason, created_by_user_id)
		VALUES ($1, $2, $3, $4, tstzrange($5, $6, '[)'), $7, $8)`,
		toID, tn.providerID, staff, kind, from, to, reason, tn.owner.userID)
	return toID
}

// bookableTenant is a verified tenant open 08:00 to 20:00 every day whose
// staff member works Tuesdays 09:00 to 12:00.
func (h *providerHarness) bookableTenant(t *testing.T, slug string) tenant {
	t.Helper()
	tn := h.setupTenant(t, slug)
	h.verify(t, tn)
	for wd := range 7 {
		h.addRule(t, tn, "", wd, "08:00", "20:00")
	}
	h.addRule(t, tn, tn.staffID, 1, "09:00", "12:00")
	return tn
}

func availabilityPath(tn tenant, query string) string {
	return "/v1/providers/" + tn.providerID + "/availability?service_id=" + tn.serviceID + query
}

func (h *providerHarness) availability(t *testing.T, path string) availabilityJSON {
	t.Helper()
	var out availabilityJSON
	h.must(t, anonymous, http.MethodGet, path, nil, &out)
	return out
}

func localTimes(t *testing.T, slots []slotJSON) []string {
	t.Helper()
	loc := newYork(t)
	out := make([]string, len(slots))
	for i, s := range slots {
		out[i] = s.Start.In(loc).Format("15:04")
	}
	return out
}

// withServer returns a copy of h that sends requests to a router with the
// given cache and limiter.
func (h *providerHarness) withServer(t *testing.T, cache usecase.AvailabilityCache, limiter deliveryhttp.Limiter) *providerHarness {
	t.Helper()
	srv := deliveryhttp.NewServer(deliveryhttp.ServerDeps{
		Logger:    h.logger,
		Providers: h.providers,
		Availability: usecase.NewAvailabilityService(usecase.AvailabilityDeps{
			DB: h.db, Clock: h.clock, Logger: h.logger, Cache: cache,
		}),
	})
	opts := deliveryhttp.RouterOptions{Logger: h.logger, Metrics: h.metrics, JWT: h.jwt, Clock: h.clock}
	if limiter != nil {
		opts.Limiter = limiter
		opts.RouteLimits = deliveryhttp.AvailabilityRateLimits()
	}
	apiSrv := httptest.NewServer(deliveryhttp.NewRouter(srv, opts))
	t.Cleanup(apiSrv.Close)
	cp := *h
	cp.apiSrv = apiSrv
	return &cp
}

func TestAvailability_ReturnsSlotsForAnonymousCallers(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-basic")

	got := h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=2"))
	if got.TimeZone != "America/New_York" || len(got.Days) != 2 || got.Days[0].LocalDate != tuesday {
		t.Fatalf("availability = %+v", got)
	}
	want := []string{"09:00", "09:15", "09:30", "09:45", "10:00", "10:15", "10:30", "10:45", "11:00", "11:15"}
	if times := localTimes(t, got.Days[0].Slots); fmt.Sprint(times) != fmt.Sprint(want) {
		t.Fatalf("slots = %v, want %v", times, want)
	}
	first := got.Days[0].Slots[0]
	if !first.Start.Equal(time.Date(2026, 6, 2, 13, 0, 0, 0, time.UTC)) || first.End.Sub(first.Start) != 45*time.Minute {
		t.Fatalf("first slot = %+v", first)
	}
	if len(first.StaffIDs) != 1 || first.StaffIDs[0] != tn.staffID {
		t.Fatalf("staff_ids = %v", first.StaffIDs)
	}
	if len(got.Days[1].Slots) != 0 {
		t.Fatalf("Wednesday has no rule but %d slots", len(got.Days[1].Slots))
	}

	// The 15 minute option makes the appointment an hour long.
	withOption := h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1&option_ids="+tn.optionID))
	if n := len(withOption.Days[0].Slots); n != 9 {
		t.Fatalf("slots with option = %d, want 9", n)
	}
	if d := withOption.Days[0].Slots[0].End.Sub(withOption.Days[0].Slots[0].Start); d != time.Hour {
		t.Fatalf("appointment with option = %v", d)
	}
	byStaff := h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1&staff_id="+tn.staffID))
	if len(byStaff.Days[0].Slots) != 10 {
		t.Fatalf("slots for the chosen staff = %d", len(byStaff.Days[0].Slots))
	}
	// Default is 7 days.
	if def := h.availability(t, availabilityPath(tn, "&from_date="+tuesday)); len(def.Days) != 7 {
		t.Fatalf("default days = %d", len(def.Days))
	}
}

func TestAvailability_AppliesMinimumNoticeAndTimeOff(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-notice")
	loc := newYork(t)
	// Monday: now is 15:00 local and the notice is 2 hours.
	h.addRule(t, tn, tn.staffID, 0, "09:00", "20:00")
	got := h.availability(t, availabilityPath(tn, "&from_date=2026-06-01&days=2"))
	monday := localTimes(t, got.Days[0].Slots)
	if len(monday) == 0 || monday[0] != "17:00" || monday[len(monday)-1] != "19:15" {
		t.Fatalf("Monday slots = %v, want 17:00 to 19:15", monday)
	}

	h.addTimeOff(t, tn, tn.staffID, "manual_block",
		time.Date(2026, 6, 2, 10, 0, 0, 0, loc), time.Date(2026, 6, 2, 11, 0, 0, 0, loc), "Supplier visit")
	got = h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1"))
	want := []string{"09:00", "09:15", "11:00", "11:15"}
	if times := localTimes(t, got.Days[0].Slots); fmt.Sprint(times) != fmt.Sprint(want) {
		t.Fatalf("slots with time off = %v, want %v", times, want)
	}

	// A provider-wide holiday closure removes the whole day.
	holID := id.New(id.PublicHoliday)
	h.exec(t, `INSERT INTO public_holidays (id, name, local_date, tentative) VALUES ($1, 'Test Day', '2026-06-02', false)`, holID)
	h.exec(t, `INSERT INTO time_off (id, provider_id, kind, holiday_id, during, created_by_user_id)
		VALUES ($1, $2, 'holiday', $3, tstzrange($4, $5, '[)'), $6)`,
		id.New(id.TimeOff), tn.providerID, holID,
		time.Date(2026, 6, 2, 0, 0, 0, 0, loc), time.Date(2026, 6, 3, 0, 0, 0, 0, loc), tn.owner.userID)
	got = h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1"))
	if len(got.Days[0].Slots) != 0 {
		t.Fatalf("holiday closure left %d slots", len(got.Days[0].Slots))
	}
}

func TestAvailability_ApprovalModeHonoursTheCutoff(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-approval")
	h.addRule(t, tn, tn.staffID, 0, "09:00", "20:00")
	h.must(t, tn.owner, http.MethodPatch, "/v1/providers/"+tn.providerID, map[string]any{
		"booking_mode": "approval", "min_notice_minutes": 0, "approval_cutoff_minutes": 180,
	}, nil)
	got := h.availability(t, availabilityPath(tn, "&from_date=2026-06-01&days=1"))
	// now 15:00 + 3 hour cutoff: a slot needs a positive response window, so
	// the first one is 18:15.
	if times := localTimes(t, got.Days[0].Slots); len(times) == 0 || times[0] != "18:15" {
		t.Fatalf("approval slots = %v, want the first at 18:15", times)
	}
}

func TestAvailability_Errors(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-errors")
	other := h.bookableTenant(t, "avail-other")
	unverified := h.setupTenant(t, "avail-unverified")
	var second idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff", map[string]any{"display_name": "Dawit"}, &second)

	cases := []struct {
		name   string
		path   string
		status int
		code   string
	}{
		{"days above 14", availabilityPath(tn, "&from_date="+tuesday+"&days=15"), 400, "VALIDATION_FAILED"},
		{"days zero", availabilityPath(tn, "&from_date="+tuesday+"&days=0"), 400, "VALIDATION_FAILED"},
		{"days not a number", availabilityPath(tn, "&from_date="+tuesday+"&days=x"), 400, "VALIDATION_FAILED"},
		{"bad from_date", availabilityPath(tn, "&from_date=2026-13-01"), 400, "VALIDATION_FAILED"},
		{"missing from_date", availabilityPath(tn, ""), 400, "VALIDATION_FAILED"},
		{"option of another service", availabilityPath(tn, "&from_date="+tuesday+"&option_ids="+other.optionID), 400, "VALIDATION_FAILED"},
		{"staff without the service", availabilityPath(tn, "&from_date="+tuesday+"&staff_id="+second.ID), 400, "VALIDATION_FAILED"},
		{"staff of another business", availabilityPath(tn, "&from_date="+tuesday+"&staff_id="+other.staffID), 404, "NOT_FOUND"},
		{"service of another business", "/v1/providers/" + tn.providerID + "/availability?service_id=" + other.serviceID + "&from_date=" + tuesday, 404, "NOT_FOUND"},
		{"unverified provider", availabilityPath(unverified, "&from_date="+tuesday), 404, "NOT_FOUND"},
		{"unknown provider", "/v1/providers/prv_00000000000000000000/availability?service_id=" + tn.serviceID + "&from_date=" + tuesday, 404, "NOT_FOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, env := h.do(t, anonymous, http.MethodGet, tc.path, nil)
			expectError(t, tc.name, status, env, tc.status, tc.code)
		})
	}

	// A deleted service is gone from availability.
	h.must(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/services/"+tn.serviceID, nil, nil)
	status, env := h.do(t, anonymous, http.MethodGet, availabilityPath(tn, "&from_date="+tuesday), nil)
	expectError(t, "deleted service", status, env, 404, "NOT_FOUND")
}

func newTestCache(t *testing.T) (*availcache.Cache, *redis.Client) {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: testutil.RedisAddr(t)})
	t.Cleanup(func() { _ = rdb.Close() })
	return availcache.New(rdb, "t"+id.NewUUID()+":"), rdb
}

// S05-AC5: after a cache.bump event for a staff member, the next request
// misses the cache and recomputes. The event comes from a real catalog write
// and the real worker handler.
func TestAvailability_CacheHitUntilCacheBump(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-cache")
	cache, _ := newTestCache(t)
	api := h.withServer(t, cache, nil)
	path := availabilityPath(tn, "&from_date="+tuesday+"&days=1")

	if n := len(api.availability(t, path).Days[0].Slots); n != 10 {
		t.Fatalf("first read = %d slots", n)
	}
	// Written behind the API's back: no outbox event, so the cache still
	// answers with the old slots.
	loc := newYork(t)
	h.addTimeOff(t, tn, tn.staffID, "manual_block",
		time.Date(2026, 6, 2, 9, 0, 0, 0, loc), time.Date(2026, 6, 2, 11, 0, 0, 0, loc), "")
	if n := len(api.availability(t, path).Days[0].Slots); n != 10 {
		t.Fatalf("second read = %d slots, want 10 from the cache", n)
	}
	// Without the cache the change is visible at once.
	if n := len(h.availability(t, path).Days[0].Slots); n != 2 {
		t.Fatalf("postgresql read = %d slots, want 2", n)
	}

	// A service change emits cache.bump; the worker increments staffver.
	before, err := cache.Versions(context.Background(), []string{tn.staffID})
	if err != nil {
		t.Fatal(err)
	}
	h.must(t, tn.owner, http.MethodPatch, "/v1/providers/"+tn.providerID+"/services/"+tn.serviceID,
		map[string]any{"description": "Now with a hot towel"}, nil)
	workerDB := repository.NewDB(h.tdb.PoolAs(t, "schedora_worker"), h.clock, nil)
	d := worker.NewOutboxDispatcher(workerDB, h.logger, nil)
	worker.RegisterAvailabilityHandlers(d, cache, h.clock)
	if n, err := d.RunOnce(context.Background()); err != nil || n == 0 {
		t.Fatalf("dispatch = %d, %v", n, err)
	}
	var failed int
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT count(*) FROM outbox_events WHERE status <> 'processed'`).Scan(&failed); err != nil || failed != 0 {
		t.Fatalf("unprocessed outbox events = %d, %v", failed, err)
	}
	if v, err := cache.Versions(context.Background(), []string{tn.staffID}); err != nil || v[tn.staffID] <= before[tn.staffID] {
		t.Fatalf("staffver = %v, %v; want above %d", v, err, before[tn.staffID])
	}
	got := api.availability(t, path)
	if times := localTimes(t, got.Days[0].Slots); fmt.Sprint(times) != "[11:00 11:15]" {
		t.Fatalf("after cache.bump = %v, want the recomputed [11:00 11:15]", times)
	}
	// The refresh event also stored the next open slot.
	var slot time.Time
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT slot_start FROM next_open_slots WHERE provider_id = $1 AND service_id = $2`,
		tn.providerID, tn.serviceID).Scan(&slot); err != nil {
		t.Fatalf("next open slot: %v", err)
	}
	if !slot.Equal(time.Date(2026, 6, 2, 11, 0, 0, 0, loc)) {
		t.Fatalf("next open slot = %v, want Tuesday 11:00 local", slot.In(loc))
	}
}

// S05-AC4 / NFR-030: with Redis stopped, availability is computed from
// PostgreSQL and the stricter limit of 10 per minute per IP applies.
func TestAvailability_RedisDownFallsBackWithStricterLimit(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-redis-down")
	dead := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond, DialerRetries: 1, MaxRetries: -1,
	})
	t.Cleanup(func() { _ = dead.Close() })
	limiter := ratelimit.New(dead, h.clock, h.logger, h.metrics, "rl:")
	api := h.withServer(t, availcache.New(dead, ""), limiter)
	path := availabilityPath(tn, "&from_date="+tuesday+"&days=1")

	for i := range 10 {
		got := api.availability(t, path)
		if n := len(got.Days[0].Slots); n != 10 {
			t.Fatalf("request %d: %d slots, want 10 from postgresql", i+1, n)
		}
	}
	status, env := api.do(t, anonymous, http.MethodGet, path, nil)
	expectError(t, "11th request with redis down", status, env, http.StatusTooManyRequests, "RATE_LIMITED")
}

func TestAvailability_RedisUpAllowsTheNormalLimit(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "avail-redis-up")
	cache, rdb := newTestCache(t)
	limiter := ratelimit.New(rdb, h.clock, h.logger, h.metrics, "rl"+id.NewUUID()+":")
	api := h.withServer(t, cache, limiter)
	path := availabilityPath(tn, "&from_date="+tuesday+"&days=1")
	for i := range 15 {
		req, _ := http.NewRequest(http.MethodGet, api.apiSrv.URL+path, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("request %d = %d", i+1, resp.StatusCode)
		}
		if lim, _ := strconv.Atoi(resp.Header.Get("X-RateLimit-Limit")); lim != 120 {
			t.Fatalf("X-RateLimit-Limit = %q, want 120", resp.Header.Get("X-RateLimit-Limit"))
		}
	}
}

func TestSchedule_ReadRoutesFollowRoles(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "sched-read")
	loc := newYork(t)
	staffRule := h.addRule(t, tn, tn.staffID, 3, "20:00", "04:00")
	h.exec(t, `INSERT INTO schedule_breaks (id, provider_id, staff_id, rule_id, start_local, end_local)
		VALUES ($1, $2, $3, $4, '23:30', '00:30')`, id.New(id.ScheduleBreak), tn.providerID, tn.staffID, staffRule)
	h.addTimeOff(t, tn, tn.staffID, "leave",
		time.Date(2026, 6, 4, 0, 0, 0, 0, loc), time.Date(2026, 6, 5, 0, 0, 0, 0, loc), "Wedding")
	h.addTimeOff(t, tn, "", "manual_block",
		time.Date(2026, 6, 3, 8, 0, 0, 0, loc), time.Date(2026, 6, 3, 9, 0, 0, 0, loc), "Painting")
	var second idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/staff", map[string]any{"display_name": "Dawit"}, &second)
	receptionist, _ := h.addMember(t, tn, "receptionist")
	staff, _ := h.addMember(t, tn, "staff")

	type schedule struct {
		TimeZone string `json:"time_zone"`
		FromDate string `json:"from_date"`
		ToDate   string `json:"to_date"`
		Rules    []struct {
			ID         string  `json:"id"`
			Weekday    int     `json:"weekday"`
			StartLocal string  `json:"start_local"`
			EndLocal   string  `json:"end_local"`
			To         *string `json:"effective_to"`
		} `json:"rules"`
		Breaks []struct {
			RuleID     string `json:"rule_id"`
			StartLocal string `json:"start_local"`
			EndLocal   string `json:"end_local"`
		} `json:"breaks"`
		TimeOff []struct {
			Kind    string  `json:"kind"`
			StaffID *string `json:"staff_id"`
			Reason  *string `json:"reason"`
		} `json:"time_off"`
	}
	base := "/v1/providers/" + tn.providerID

	var prov schedule
	h.must(t, tn.owner, http.MethodGet, base+"/schedule", nil, &prov)
	if prov.FromDate != "2026-06-01" || prov.ToDate != "2026-06-28" || prov.TimeZone != "America/New_York" {
		t.Fatalf("default range = %s..%s %s", prov.FromDate, prov.ToDate, prov.TimeZone)
	}
	if len(prov.Rules) != 7 || len(prov.Breaks) != 0 || len(prov.TimeOff) != 1 || prov.TimeOff[0].StaffID != nil {
		t.Fatalf("provider schedule = %+v", prov)
	}
	if prov.TimeOff[0].Reason == nil || *prov.TimeOff[0].Reason != "Painting" {
		t.Fatalf("owner must see the reason: %+v", prov.TimeOff[0])
	}

	var own schedule
	h.must(t, staff, http.MethodGet, base+"/staff/"+tn.staffID+"/schedule?from_date=2026-06-01&to_date=2026-06-07", nil, &own)
	if len(own.Rules) != 2 || len(own.Breaks) != 1 || own.Breaks[0].StartLocal != "23:30" || own.Breaks[0].EndLocal != "00:30" {
		t.Fatalf("staff schedule = %+v", own)
	}
	if len(own.TimeOff) != 2 {
		t.Fatalf("staff schedule time off = %+v, want own and provider-wide", own.TimeOff)
	}
	for _, to := range own.TimeOff {
		if to.Reason != nil {
			t.Fatalf("staff role must not see reasons: %+v", to)
		}
	}
	var asReceptionist schedule
	h.must(t, receptionist, http.MethodGet, base+"/staff/"+tn.staffID+"/schedule", nil, &asReceptionist)
	if len(asReceptionist.Rules) != 2 {
		t.Fatalf("receptionist view = %+v", asReceptionist)
	}

	status, env := h.do(t, staff, http.MethodGet, base+"/staff/"+second.ID+"/schedule", nil)
	expectError(t, "staff reading another calendar", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodGet, base+"/staff/stf_00000000000000000000/schedule", nil)
	expectError(t, "unknown staff", status, env, 404, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodGet, base+"/schedule?from_date=2026-06-10&to_date=2026-06-01", nil)
	expectError(t, "to before from", status, env, 400, "VALIDATION_FAILED")
	status, env = h.do(t, tn.owner, http.MethodGet, base+"/schedule?from_date=2026-06-01&to_date=2026-09-01", nil)
	expectError(t, "range too long", status, env, 400, "VALIDATION_FAILED")
	status, env = h.do(t, tn.owner, http.MethodGet, base+"/schedule?from_date=tomorrow", nil)
	expectError(t, "bad from_date", status, env, 400, "VALIDATION_FAILED")

	// A rule that ended before the range is left out.
	h.exec(t, `UPDATE schedule_rules SET effective_to = '2026-05-31' WHERE id = $1`, staffRule)
	h.must(t, tn.owner, http.MethodGet, base+"/staff/"+tn.staffID+"/schedule", nil, &own)
	if len(own.Rules) != 1 || len(own.Breaks) != 0 {
		t.Fatalf("ended rule still listed: %+v", own)
	}
}

func TestPublicHolidays_ListsAYear(t *testing.T) {
	h := newProviderHarness(t)
	for _, r := range []struct {
		name, date string
		tentative  bool
	}{
		{"Ethiopian Christmas", "2026-01-07", false},
		{"Eid al-Fitr", "2026-03-20", true},
		{"Ethiopian Christmas", "2027-01-07", false},
	} {
		h.exec(t, `INSERT INTO public_holidays (id, name, local_date, tentative) VALUES ($1, $2, $3, $4)`,
			id.New(id.PublicHoliday), r.name, r.date, r.tentative)
	}
	var got items[struct {
		Name      string `json:"name"`
		LocalDate string `json:"local_date"`
		Tentative bool   `json:"tentative"`
	}]
	h.must(t, anonymous, http.MethodGet, "/v1/public-holidays?year=2026", nil, &got)
	if len(got.Items) != 2 || got.Items[0].LocalDate != "2026-01-07" || !got.Items[1].Tentative {
		t.Fatalf("holidays = %+v", got.Items)
	}
	for _, q := range []string{"year=1999", "year=abc", ""} {
		status, env := h.do(t, anonymous, http.MethodGet, "/v1/public-holidays?"+q, nil)
		expectError(t, q, status, env, 400, "VALIDATION_FAILED")
	}
}

// RLS hides every S05 table's rows from another tenant's provider scope, and
// public scope sees verified providers only.
func TestScheduleRLS_IsolatesEveryS05Table(t *testing.T) {
	h := newProviderHarness(t)
	a := h.bookableTenant(t, "rls5-a")
	b := h.bookableTenant(t, "rls5-b")
	unverified := h.setupTenant(t, "rls5-c")
	loc := newYork(t)
	for _, tn := range []tenant{a, b, unverified} {
		rule := h.addRule(t, tn, tn.staffID, 2, "09:00", "17:00")
		h.exec(t, `INSERT INTO schedule_breaks (id, provider_id, staff_id, rule_id, start_local, end_local)
			VALUES ($1, $2, $3, $4, '12:00', '13:00')`, id.New(id.ScheduleBreak), tn.providerID, tn.staffID, rule)
		h.addTimeOff(t, tn, tn.staffID, "day_off", time.Date(2026, 6, 9, 0, 0, 0, 0, loc), time.Date(2026, 6, 10, 0, 0, 0, 0, loc), "")
		h.exec(t, `INSERT INTO next_open_slots (provider_id, service_id, computed_at) VALUES ($1, $2, now())`, tn.providerID, tn.serviceID)
	}

	tables := []string{"schedule_rules", "schedule_breaks", "time_off", "next_open_slots"}
	ctx := context.Background()
	count := func(scope repository.Scope, table, providerID string) int {
		var n int
		err := h.db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
			return tx.QueryRow(ctx, fmt.Sprintf(`SELECT count(*) FROM %s WHERE provider_id = $1`, table), providerID).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	bScope := repository.Scope{Kind: repository.ScopeProvider, UserID: b.owner.userID, ProviderID: b.providerID}
	public := repository.Scope{Kind: repository.ScopePublic}
	for _, table := range tables {
		t.Run(table, func(t *testing.T) {
			if count(bScope, table, b.providerID) == 0 {
				t.Fatal("own rows = 0; the fixture or the policy is wrong")
			}
			if n := count(bScope, table, a.providerID); n != 0 {
				t.Fatalf("tenant b sees %d rows of tenant a", n)
			}
			if count(public, table, a.providerID) == 0 {
				t.Fatal("public scope does not see a verified provider")
			}
			if n := count(public, table, unverified.providerID); n != 0 {
				t.Fatalf("public scope sees %d rows of an unverified provider", n)
			}
		})
	}
	// Only admins write next_open_slots and public_holidays through the API role.
	err := h.db.InTx(ctx, bScope, func(ctx context.Context, tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE next_open_slots SET computed_at = now() WHERE provider_id = $1`, b.providerID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM next_open_slots WHERE provider_id = $1`, b.providerID)
		if err == nil && tag.RowsAffected() != 0 {
			return fmt.Errorf("provider scope deleted %d next_open_slots rows", tag.RowsAffected())
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestNextOpenSlotSweep_StoresTheEarliestSlot(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "sweep-a")
	idle := h.bookableTenant(t, "sweep-idle")
	h.exec(t, `DELETE FROM schedule_rules WHERE staff_id = $1`, idle.staffID)
	workerDB := repository.NewDB(h.tdb.PoolAs(t, "schedora_worker"), h.clock, nil)

	n, err := worker.NewNextOpenSlotSweep(workerDB, h.logger).RunOnce(context.Background())
	if err != nil || n != 2 {
		t.Fatalf("sweep = %d, %v", n, err)
	}
	read := func(tn tenant) (*time.Time, *string) {
		var slot *time.Time
		var staff *string
		if err := h.ownerPool.QueryRow(context.Background(),
			`SELECT slot_start, staff_id FROM next_open_slots WHERE provider_id = $1 AND service_id = $2`,
			tn.providerID, tn.serviceID).Scan(&slot, &staff); err != nil {
			t.Fatalf("read next open slot: %v", err)
		}
		return slot, staff
	}
	slot, staff := read(tn)
	if slot == nil || !slot.Equal(time.Date(2026, 6, 2, 13, 0, 0, 0, time.UTC)) || staff == nil || *staff != tn.staffID {
		t.Fatalf("next open slot = %v %v", slot, staff)
	}
	if slot, staff := read(idle); slot != nil || staff != nil {
		t.Fatalf("a staff member without hours has slot %v %v", slot, staff)
	}

	// Once the service is deleted, the next sweep drops its row.
	h.must(t, tn.owner, http.MethodDelete, "/v1/providers/"+tn.providerID+"/services/"+tn.serviceID, nil, nil)
	if _, err := worker.NewNextOpenSlotSweep(workerDB, h.logger).RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT count(*) FROM next_open_slots WHERE service_id = $1`, tn.serviceID).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows of a deleted service = %d, %v", left, err)
	}
}

func TestCatalogWrites_EmitAvailabilityEvents(t *testing.T) {
	h := newProviderHarness(t)
	tn := h.setupTenant(t, "events")
	var types []string
	rows, err := h.ownerPool.Query(context.Background(),
		`SELECT event_type, payload->>'provider_id' FROM outbox_events ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var typ, pid string
		if err := rows.Scan(&typ, &pid); err != nil {
			t.Fatal(err)
		}
		if pid != tn.providerID {
			t.Fatalf("%s for provider %q", typ, pid)
		}
		types = append(types, typ)
	}
	rows.Close()
	bumps, refreshes := 0, 0
	for _, typ := range types {
		switch typ {
		case usecase.EventCacheBump:
			bumps++
		case usecase.EventNextOpenSlotsRefresh:
			refreshes++
		}
	}
	// Setup creates a service and an option (no staff yet: refresh only),
	// sets eligibility (bump and refresh) and the default policy (refresh).
	if bumps != 1 || refreshes != 4 {
		t.Fatalf("events = %v", types)
	}
	var staff []string
	if err := h.ownerPool.QueryRow(context.Background(),
		`SELECT array(SELECT jsonb_array_elements_text(payload->'staff_ids')) FROM outbox_events
		 WHERE event_type = 'cache.bump' ORDER BY created_at DESC, id DESC LIMIT 1`).Scan(&staff); err != nil {
		t.Fatal(err)
	}
	if len(staff) != 1 || staff[0] != tn.staffID {
		t.Fatalf("cache.bump staff = %v", staff)
	}
}
