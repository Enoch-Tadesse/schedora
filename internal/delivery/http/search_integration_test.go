package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	deliveryhttp "github.com/schedora/schedora/internal/delivery/http"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/worker"
)

// Meskel Square; one hundredth of a degree of latitude is 1.1 km.
const (
	searchLat = 9.0108
	searchLng = 38.7613
	kmLat     = 1 / 110.6
)

type cardJSON struct {
	ID         string  `json:"id"`
	Slug       string  `json:"slug"`
	DistanceKm float64 `json:"distance_km"`
	Location   struct {
		Lat float64 `json:"lat"`
		Lng float64 `json:"lng"`
	} `json:"location"`
	Rating    *float64 `json:"rating_average"`
	PriceFrom struct {
		Amount int64 `json:"amount_minor"`
	} `json:"price_from"`
	EarliestSlot *struct {
		Start     time.Time `json:"start"`
		ServiceID string    `json:"service_id"`
		StaffID   string    `json:"staff_id"`
	} `json:"earliest_slot"`
	Band  *string `json:"reliability_band"`
	Photo *string `json:"photo_url"`
}

type searchJSON struct {
	Items        []cardJSON `json:"items"`
	NextCursor   *string    `json:"next_cursor"`
	Alternatives *struct {
		Providers []cardJSON `json:"providers"`
	} `json:"alternatives"`
}

func slugs(cards []cardJSON) string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.Slug
	}
	return strings.Join(out, " ")
}

func searchPath(filters string) string {
	return fmt.Sprintf("/v1/search/providers?lat=%v&lng=%v%s", searchLat, searchLng, filters)
}

func (h *providerHarness) search(t *testing.T, filters string) searchJSON {
	t.Helper()
	var out searchJSON
	h.must(t, anonymous, http.MethodGet, searchPath(filters), nil, &out)
	return out
}

// place puts a bookable business north of the search point, with its next open
// slots computed.
func (r *notifyRig) place(t *testing.T, slug string, km float64) tenant {
	t.Helper()
	tn := r.bookableTenant(t, slug)
	r.exec(t, `UPDATE providers SET location = ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography WHERE id = $3`, searchLng, searchLat+km*kmLat, tn.providerID)
	return tn
}

// PRD AC-001, S15-T01: band, then earliest slot, reliability, rating and ID.
func TestSearch_RanksByBandSlotReliabilityAndRating(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	far := r.place(t, "far", 8)
	middle := r.place(t, "middle", 3)
	later := r.place(t, "near-later", 0.5)
	weak := r.place(t, "near-weak", 0.4)
	poor := r.place(t, "near-poor", 1.5)
	good := r.place(t, "near-good", 1.9)
	r.exec(t, `UPDATE schedule_rules SET start_local = '11:00' WHERE staff_id = $1`, later.staffID)
	r.exec(t, `UPDATE providers SET reliability_score = 60 WHERE id = $1`, weak.providerID)
	r.exec(t, `UPDATE providers SET review_count = 2, rating_sum = 6, reliability_score = 80 WHERE id = $1`, poor.providerID)
	r.exec(t, `UPDATE providers SET review_count = 2, rating_sum = 9, reliability_score = 80 WHERE id = $1`, good.providerID)
	r.exec(t, `DELETE FROM next_open_slots`)
	_ = far
	_ = middle
	r.exec(t, `DELETE FROM outbox_events`)
	r.search(t, "&radius_km=10") // asks for the missing slots
	r.work(t)

	want := "near-good near-poor near-weak near-later middle far"
	got := r.search(t, "&radius_km=10")
	if slugs(got.Items) != want || got.NextCursor != nil {
		t.Fatalf("order = %s, want %s", slugs(got.Items), want)
	}
	first := got.Items[0]
	if first.DistanceKm != 1.9 || *first.Rating != 4.5 || *first.Band != "usually_reliable" || first.PriceFrom.Amount != 50000 {
		t.Errorf("card = %+v", first)
	}
	if math.Abs(first.Location.Lat-(searchLat+1.9*kmLat)) > 1e-6 || math.Abs(first.Location.Lng-searchLng) > 1e-6 {
		t.Errorf("location = %+v", first.Location)
	}
	if first.EarliestSlot == nil || !first.EarliestSlot.Start.Equal(tue(t, "09:00")) || first.EarliestSlot.ServiceID != good.serviceID || first.EarliestSlot.StaffID != good.staffID {
		t.Errorf("earliest slot = %+v", first.EarliestSlot)
	}
	if got.Items[2].Band != nil || got.Items[2].Rating != nil || *got.Items[3].Band != "reliable" {
		t.Errorf("bands = %+v, %+v", got.Items[2], got.Items[3])
	}

	// The same order comes in pages, even when time passes in between.
	var paged []cardJSON
	cursor := ""
	for range 10 {
		page := r.search(t, "&radius_km=10&limit=2&cursor="+url.QueryEscape(cursor))
		paged = append(paged, page.Items...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
		r.clock.Advance(time.Hour)
	}
	if slugs(paged) != want {
		t.Errorf("pages = %s, want %s", slugs(paged), want)
	}
	if got := r.search(t, ""); slugs(got.Items) != "near-good near-poor near-weak near-later middle" {
		t.Errorf("within the default 5 km = %s", slugs(got.Items))
	}
}

// S15-AC3: who cannot be booked is not found.
func TestSearch_LeavesOutWhoCannotBeBooked(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	r.place(t, "open", 1)
	for slug, change := range map[string]string{
		"suspended":  `UPDATE providers SET status = 'suspended' WHERE id = $1`,
		"applied":    `UPDATE providers SET status = 'applied' WHERE id = $1`,
		"no-staff":   `DELETE FROM staff_services WHERE provider_id = $1`,
		"left":       `UPDATE staff SET deleted_at = now() WHERE provider_id = $1`,
		"no-service": `UPDATE services SET deleted_at = now() WHERE provider_id = $1`,
		"no-policy":  `UPDATE providers SET default_policy_version_id = NULL WHERE id = $1`,
	} {
		r.exec(t, change, r.place(t, slug, 1).providerID)
	}
	if got := slugs(r.search(t, "").Items); got != "open" {
		t.Errorf("found %s, want open", got)
	}
}

// The filters choose among services; price and slot are those of the matches.
func TestSearch_Filters(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	salon := r.place(t, "salon", 1)
	clinic := r.place(t, "clinic", 1.1)
	r.exec(t, `UPDATE providers SET name = 'Selam Beauty', category = 'salon', review_count = 1, rating_sum = 4 WHERE id = $1`, salon.providerID)
	r.exec(t, `UPDATE providers SET name = 'Tena 100% Clinic', category = 'clinic' WHERE id = $1`, clinic.providerID)
	var svc idOnly
	r.must(t, salon.owner, http.MethodPost, "/v1/providers/"+salon.providerID+"/services", map[string]any{"name": "Bridal makeup", "duration_minutes": 60, "price_minor": 200000}, &svc)
	r.apply(t, salon.owner, salon, change("set_service_eligibility", salon.staffID, map[string]any{"service_ids": []string{salon.serviceID, svc.ID}}))
	r.work(t)
	for filters, want := range map[string]string{
		"":                             "salon clinic",
		"&category=clinic":             "clinic",
		"&q=selam":                     "salon",
		"&q=Selm+Beuty":                "salon",
		"&q=" + url.QueryEscape("0%"):  "clinic",
		"&q=" + url.QueryEscape("__"):  "",
		"&service_q=makeup":            "salon",
		"&service_q=haircut":           "salon clinic",
		"&rating_min=4":                "salon",
		"&rating_min=4.5":              "",
		"&price_max_minor=50000":       "salon clinic",
		"&price_max_minor=49999":       "",
		"&service_q=makeup&q=clinic":   "",
		"&category=salon&service_q=ma": "salon",
	} {
		if got := slugs(r.search(t, filters).Items); got != want {
			t.Errorf("%s: found %q, want %q", filters, got, want)
		}
	}
	if got := r.search(t, "&service_q=makeup").Items[0]; got.PriceFrom.Amount != 200000 || got.EarliestSlot == nil || got.EarliestSlot.ServiceID != svc.ID {
		t.Errorf("card of the matching service = %+v", got)
	}

	for filters, field := range map[string]string{
		"&radius_km=0.5": "radius_km", "&radius_km=51": "radius_km", "&radius_km=NaN": "radius_km", "&category=bakery": "category",
		"&q=a": "q", "&service_q=" + strings.Repeat("x", 81): "service_q", "&price_max_minor=0": "price_max_minor", "&rating_min=0": "rating_min",
		"&rating_min=6": "rating_min", "&cursor=nonsense": "cursor", "&limit=51": "limit",
	} {
		status, env := r.do(t, anonymous, http.MethodGet, searchPath(filters), nil)
		expectError(t, filters, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
		if fieldsOf(t, env)[field] == nil {
			t.Errorf("%s: fields = %v", filters, fieldsOf(t, env))
		}
	}
	status, env := r.do(t, anonymous, http.MethodGet, "/v1/search/providers?lat=91&lng=NaN", nil)
	expectError(t, "off the map", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = r.do(t, anonymous, http.MethodGet, "/v1/search/providers?lat=9", nil)
	expectError(t, "half a place", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
}

// S15-T02: an empty page offers the nearest within twice the distance.
func TestSearch_OffersAlternatives(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	for i, km := range []float64{6, 7, 8, 9, 11} {
		r.place(t, fmt.Sprintf("alt-%d", i), km)
	}
	got := r.search(t, "&radius_km=5")
	if len(got.Items) != 0 || got.Alternatives == nil || slugs(got.Alternatives.Providers) == "" || len(got.Alternatives.Providers) != 3 {
		t.Fatalf("result = %+v", got)
	}
	if strings.Contains(slugs(got.Alternatives.Providers), "alt-4") {
		t.Error("an alternative is further than twice the distance")
	}
	if got := r.search(t, "&radius_km=10"); got.Alternatives != nil {
		t.Error("alternatives next to results")
	}
	if got := r.search(t, "&radius_km=1&category=tutor"); got.Alternatives == nil || got.Alternatives.Providers == nil || len(got.Alternatives.Providers) != 0 {
		t.Errorf("nothing at all = %+v", got.Alternatives)
	}
}

// S15-T03: a slot inside the minimum notice is not offered, and one refresh is
// asked for, however often people search.
func TestSearch_StaleSlotsAreRefreshedOnce(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.place(t, "stale", 1)
	r.exec(t, `UPDATE providers SET min_notice_minutes = 60 WHERE id = $1`, tn.providerID)
	r.work(t)
	refreshes := func() int {
		return r.count(t, `SELECT count(*) FROM outbox_events WHERE event_type = 'next_open_slots.refresh' AND status = 'pending'`)
	}
	slot := func() string {
		got := r.search(t, "").Items[0].EarliestSlot
		if got == nil {
			return "none"
		}
		return got.Start.In(newYork(t)).Format("Mon 15:04")
	}
	if got := slot(); got != "Tue 09:00" || refreshes() != 0 {
		t.Fatalf("slot = %s, %d refreshes", got, refreshes())
	}
	r.clock.Set(tue(t, "08:00"))
	if got := slot(); got != "Tue 09:00" {
		t.Errorf("exactly at the notice = %s", got)
	}
	r.clock.Set(tue(t, "08:01"))
	for range 3 {
		if got := slot(); got != "none" {
			t.Errorf("inside the notice = %s", got)
		}
	}
	if n := refreshes(); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	r.work(t)
	if got := slot(); got != "Tue 09:15" || refreshes() != 0 {
		t.Errorf("after the refresh = %s, %d refreshes", got, refreshes())
	}

	// Nobody works: the slot is known to be none and is not asked for again.
	r.exec(t, `DELETE FROM schedule_rules WHERE staff_id = $1`, tn.staffID)
	r.exec(t, `DELETE FROM next_open_slots`)
	slot()
	r.work(t)
	if got := slot(); got != "none" || refreshes() != 0 {
		t.Errorf("without hours = %s, %d refreshes", got, refreshes())
	}
}

func TestSearch_LaterPagesOfferNoTimeThatHasPassed(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	r.place(t, "first", 1)
	r.place(t, "second", 1)
	r.exec(t, `UPDATE providers SET min_notice_minutes = 60`)
	r.work(t)
	r.clock.Set(tue(t, "07:50"))
	page := r.search(t, "&limit=1")
	if page.Items[0].EarliestSlot == nil || page.NextCursor == nil {
		t.Fatalf("first page = %+v", page)
	}
	r.clock.Set(tue(t, "08:10"))
	next := r.search(t, "&limit=1&cursor="+url.QueryEscape(*page.NextCursor))
	if len(next.Items) != 1 || next.Items[0].ID == page.Items[0].ID || next.Items[0].EarliestSlot != nil {
		t.Errorf("second page = %+v, want the other business without a time", next.Items)
	}
	if n := r.count(t, `SELECT count(*) FROM outbox_events WHERE event_type = 'next_open_slots.refresh' AND status = 'pending'`); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
}

// S15-T04, S15-AC5: 100 minus the weights of 90 days, after each event and
// every night.
func TestReliabilityScore_FollowsTheEventsOf90Days(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.place(t, "score", 1)
	quiet := r.place(t, "quiet", 1)
	c, att := r.newCustomer(t, "Selam")
	b := r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	r.mustWrite(t, tn.owner, deskPath(tn, b.ID, "cancel"), reasoned(1, "Closed that day"))
	r.work(t)
	score := func() string {
		return r.scan1(t, `SELECT reliability_score::float8::text FROM providers WHERE id = $1`, tn.providerID)
	}
	if got := score(); got != "97" {
		t.Errorf("after a cancellation = %s, want 97", got)
	}

	event := func(weight int, at time.Time) string {
		eventID := id.New(id.ReliabilityEvent)
		r.exec(t, `INSERT INTO reliability_events (id, provider_id, booking_id, kind, weight, created_at) VALUES ($1, $2, $3, 'provider_no_show', $4, $5)`,
			eventID, tn.providerID, r.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil)).ID, weight, at)
		r.exec(t, `UPDATE bookings SET status = 'cancelled', payment_status = 'not_required' WHERE status = 'confirmed'`)
		return eventID
	}
	nightly := func(at time.Time, want int) {
		t.Helper()
		n, err := worker.RecomputeReliability(context.Background(), r.workerDB(t, at))
		if err != nil || n != want {
			t.Fatalf("nightly job = %d, %v, want %d", n, err, want)
		}
	}
	now := r.clock.Now()
	r.exec(t, `UPDATE reliability_events SET voided_at = now()`)
	event(10, now.Add(-90*24*time.Hour+time.Hour))
	nightly(now, 1)
	if got := score(); got != "90" {
		t.Errorf("after a missed appointment = %s, want 90", got)
	}
	nightly(now, 0)
	nightly(now.Add(2*time.Hour), 1)
	if got := score(); got != "100" {
		t.Errorf("90 days later = %s, want 100", got)
	}
	for range 11 {
		event(10, now)
	}
	nightly(now, 1)
	if got := score(); got != "0" {
		t.Errorf("after many events = %s, want 0", got)
	}
	if got := r.scan1(t, `SELECT reliability_score::float8::text FROM providers WHERE id = $1`, quiet.providerID); got != "100" {
		t.Errorf("another business = %s", got)
	}
}

func (h *providerHarness) get(t *testing.T, path string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(h.apiSrv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

// S15-T05: a photo is public while a business shows it, and nothing else is.
func TestProviderPhoto_IsPublicOnlyWhileShown(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "photo")
	other := h.bookableTenant(t, "photo-other")
	h.exec(t, `UPDATE providers SET location = ST_SetSRID(ST_MakePoint($1, $2), 4326)::geography`, searchLng, searchLat)
	path := "/v1/providers/" + tn.providerID + "/photo"
	photo := h.mustUpload(t, tn.owner, "provider_photo")
	media := "/media/" + photo
	missing := func(what, path string) {
		t.Helper()
		if resp, _ := h.get(t, path); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", what, resp.StatusCode)
		}
	}
	missing("before it is shown", media)

	var p struct {
		Photo *string `json:"photo_url"`
	}
	h.must(t, tn.owner, http.MethodPut, path, map[string]any{"attachment_id": photo}, &p)
	if p.Photo == nil || *p.Photo != media {
		t.Fatalf("photo_url = %v", p.Photo)
	}
	resp, body := h.get(t, media)
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, pngFile(t)) || resp.Header.Get("Content-Type") != "image/png" ||
		resp.Header.Get("Cache-Control") != "public, max-age=86400" || resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("photo = %d %v, %d bytes", resp.StatusCode, resp.Header, len(body))
	}
	h.must(t, anonymous, http.MethodGet, "/v1/public/providers/photo", nil, &p)
	if p.Photo == nil {
		t.Error("the business page has no photo")
	}
	for filters, want := range map[string]bool{"": true, "&low_bandwidth=true": false} {
		for _, c := range h.search(t, filters).Items {
			if c.Slug == "photo" && (c.Photo != nil) != want {
				t.Errorf("search%s: photo = %v", filters, c.Photo)
			}
		}
	}

	receptionist, _ := h.addMember(t, tn, "receptionist")
	status, env := h.do(t, receptionist, http.MethodPut, path, map[string]any{"attachment_id": nil})
	expectError(t, "a receptionist", status, env, http.StatusNotFound, "NOT_FOUND")
	evidence := h.mustUpload(t, tn.owner, "evidence")
	for what, id := range map[string]string{
		"evidence": evidence, "someone else's": h.mustUpload(t, other.owner, "provider_photo"), "unknown": id.New(id.Attachment),
	} {
		status, env := h.do(t, tn.owner, http.MethodPut, path, map[string]any{"attachment_id": id})
		expectError(t, what, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	}
	missing("evidence", "/media/"+evidence)

	h.must(t, tn.owner, http.MethodPut, path, map[string]any{"attachment_id": nil}, &p)
	if p.Photo != nil {
		t.Errorf("photo_url = %s after removal", *p.Photo)
	}
	missing("after removal", media)
}

func TestQRCode_IsAPictureOfTheRequestedSize(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	h.bookableTenant(t, "qr-shop")
	hidden := h.bookableTenant(t, "qr-hidden")
	h.exec(t, `UPDATE providers SET status = 'suspended' WHERE id = $1`, hidden.providerID)
	for query, size := range map[string]int{"": 512, "?size=128": 128, "?size=1024": 1024} {
		resp, body := h.get(t, "/qr/qr-shop.png"+query)
		img, err := png.Decode(bytes.NewReader(body))
		if resp.StatusCode != http.StatusOK || err != nil || img.Bounds().Dx() != size {
			t.Fatalf("code%s = %d, %v", query, resp.StatusCode, err)
		}
		// Scanners need four modules of white around the code; a corner
		// pattern is seven modules wide.
		dark := func(x, y int) bool { r, _, _, _ := img.At(x, y).RGBA(); return r < 0x8000 }
		border := 0
		for border < size && !dark(border, border) {
			border++
		}
		run := 0
		for dark(border+run, border) {
			run++
		}
		if module := run / 7; module == 0 || border < 4*module || dark(size-border, size/2) {
			t.Errorf("code%s has a border of %d px and modules of %d px", query, border, module)
		}
	}
	for path, want := range map[string]int{
		"/qr/qr-shop.png?size=127": 400, "/qr/qr-shop.png?size=1025": 400, "/qr/qr-shop": 404, "/qr/nobody.png": 404,
	} {
		if resp, _ := h.get(t, path); resp.StatusCode != want {
			t.Errorf("%s = %d, want %d", path, resp.StatusCode, want)
		}
	}
}

func TestCategories_AreListed(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	var out items[struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	}]
	h.must(t, anonymous, http.MethodGet, "/v1/categories", nil, &out)
	if len(out.Items) != 6 || out.Items[0].Key != "salon" || out.Items[0].Label != "Salon" {
		t.Errorf("categories = %+v", out.Items)
	}
	for _, c := range out.Items {
		if c.Label == "" {
			t.Errorf("%s has no label", c.Key)
		}
	}
}

func TestSearchRateLimits_CoverThePublicRoutes(t *testing.T) {
	t.Parallel()
	for route, capacity := range map[string]int{"GET /v1/search/providers": 60, "GET /qr/{file}": 60, "GET /media/{attachment_id}": 600} {
		limit, ok := deliveryhttp.SearchRateLimits()[route]
		if !ok || limit.Limit.Capacity != capacity || limit.Limit.Window != time.Minute {
			b, _ := json.Marshal(limit.Limit)
			t.Errorf("limit of %s = %s", route, b)
		}
	}
}
