package http_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/id"
)

type visitJSON struct {
	bookingJSON
	Service struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		AddedIDs []string `json:"added_ids"`
	} `json:"service"`
}

// addService adds a service that nobody does yet.
func (h *providerHarness) addService(t *testing.T, tn tenant, name string, minutes, price int) string {
	t.Helper()
	var svc idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/services", map[string]any{
		"name": name, "duration_minutes": minutes, "price_minor": price,
	}, &svc)
	return svc.ID
}

// performs makes a staff member do exactly these services.
func (h *providerHarness) performs(t *testing.T, tn tenant, staffID string, serviceIDs ...string) {
	t.Helper()
	h.apply(t, tn.owner, tn, change("set_service_eligibility", staffID, map[string]any{"service_ids": serviceIDs}))
}

// withBeardTrim is a bookable tenant whose staff member does a 45 minute
// haircut and a 30 minute beard trim.
func (h *providerHarness) withBeardTrim(t *testing.T, slug string) (tn tenant, beard string) {
	t.Helper()
	tn = h.bookableTenant(t, slug)
	beard = h.addService(t, tn, "Beard trim", 30, 20000)
	h.performs(t, tn, tn.staffID, tn.serviceID, beard)
	return tn, beard
}

func both(beard string) map[string]any {
	return map[string]any{"added_service_ids": []string{beard}, "accepted_total_minor": 70000}
}

func (h *providerHarness) mustVisit(t *testing.T, c caller, body map[string]any) visitJSON {
	t.Helper()
	status, env := h.book(t, c, body)
	if status != http.StatusCreated {
		t.Fatalf("POST /v1/bookings = %d %+v", status, env.Error)
	}
	var b visitJSON
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBookingServices_OneVisitTakesTheirTimeAndPriceTogether(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "visit")
	c, att := h.newCustomer(t, "Selam")
	start := tue(t, "09:00")

	// 75 minutes end by noon only when they start by 10:45.
	path := availabilityPath(tn, "&from_date="+tuesday+"&days=1&added_service_ids="+beard)
	offered := localTimes(t, h.availability(t, path).Days[0].Slots)
	if offered[0] != "09:00" || offered[len(offered)-1] != "10:45" {
		t.Fatalf("offered = %v, want 09:00 to 10:45", offered)
	}

	var q quoteJSON
	h.must(t, c, http.MethodPost, "/v1/quotes", map[string]any{
		"provider_id": tn.providerID, "service_id": tn.serviceID, "added_service_ids": []string{beard},
		"option_ids": []string{tn.optionID}, "start": start.Format(time.RFC3339), "attendee_id": att,
	}, &q)
	if q.Total.AmountMinor != 80000 {
		t.Fatalf("quoted total = %d, want 80000", q.Total.AmountMinor)
	}

	b := h.mustVisit(t, c, bookBody(tn, att, start, both(beard)))
	if b.Service.ID != tn.serviceID || !slices.Equal(b.Service.AddedIDs, []string{beard}) || b.Service.Name != "Haircut + Beard trim" ||
		b.Snapshot.DurationMinutes != 75 || b.Snapshot.Total.AmountMinor != 70000 || !b.Appointment.End.Equal(start.Add(75*time.Minute)) {
		t.Fatalf("booking = %+v", b)
	}
	// The whole visit is off the calendar.
	left := localTimes(t, h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1")).Days[0].Slots)
	if want := []string{"10:15", "10:30", "10:45", "11:00", "11:15"}; !reflect.DeepEqual(left, want) {
		t.Errorf("slots left = %v, want %v", left, want)
	}
}

func TestBookingServices_OnlyStaffWhoDoThemAll(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "allofthem")
	all := h.addStaff(t, tn, 1) // the second does haircuts only
	h.performs(t, tn, all[0], tn.serviceID, beard)
	c, att := h.newCustomer(t, "Selam")

	for _, slot := range h.availability(t, availabilityPath(tn, "&from_date="+tuesday+"&days=1&added_service_ids="+beard)).Days[0].Slots {
		if !slices.Equal(slot.StaffIDs, []string{all[0]}) {
			t.Fatalf("slot %v offers %v, want only %s", slot.Start, slot.StaffIDs, all[0])
		}
	}
	body := bookBody(tn, att, tue(t, "09:00"), both(beard))
	body["staff_id"] = all[1]
	status, env := h.book(t, c, body)
	expectError(t, "staff who does one of the two", status, env, 422, "STAFF_NOT_ELIGIBLE")

	delete(body, "staff_id")
	if b := h.mustVisit(t, c, body); b.Staff.ID != all[0] {
		t.Errorf("any staff chose %s, want %s", b.Staff.ID, all[0])
	}
}

func TestBookingServices_Rejections(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "refused")
	stranger := h.bookableTenant(t, "stranger")
	c, att := h.newCustomer(t, "Selam")
	strict := h.addService(t, tn, "Colour", 30, 20000)
	var pol idOnly
	h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/policies", map[string]any{
		"cancellation_cutoff_hours": 48, "late_cancel_consequence": "strike", "reschedule_limit": 0, "deposit_type": "none", "deposit_value": 0,
	}, &pol)
	h.exec(t, `UPDATE services SET policy_version_id = $2 WHERE id = $1`, strict, pol.ID)
	h.performs(t, tn, tn.staffID, tn.serviceID, beard, strict)

	six := []string{}
	for range 5 {
		six = append(six, id.New(id.Service))
	}
	for _, tt := range []struct {
		name   string
		added  []string
		status int
		code   string
	}{
		{"a service of another business", []string{stranger.serviceID}, 404, "NOT_FOUND"},
		{"an unknown service", []string{id.New(id.Service)}, 404, "NOT_FOUND"},
		{"another policy", []string{strict}, 400, "VALIDATION_FAILED"},
		{"six services", six, 400, "VALIDATION_FAILED"},
	} {
		body := bookBody(tn, att, tue(t, "09:00"), map[string]any{"added_service_ids": tt.added})
		status, env := h.book(t, c, body)
		expectError(t, tt.name, status, env, tt.status, tt.code)
		status, env = h.do(t, c, http.MethodPost, "/v1/quotes", map[string]any{
			"provider_id": tn.providerID, "service_id": tn.serviceID, "added_service_ids": tt.added,
			"start": tue(t, "09:00").Format(time.RFC3339), "attendee_id": att,
		})
		expectError(t, tt.name+", quoted", status, env, tt.status, tt.code)
	}
	if n := h.count(t, `SELECT count(*) FROM bookings`); n != 0 {
		t.Errorf("%d bookings were created", n)
	}

	// Naming the first service again changes nothing.
	b := h.mustVisit(t, c, bookBody(tn, att, tue(t, "09:00"), map[string]any{"added_service_ids": []string{tn.serviceID}}))
	if len(b.Service.AddedIDs) != 0 || b.Snapshot.DurationMinutes != 45 {
		t.Errorf("booking = %+v", b)
	}
}

func TestBookingServices_TheDeskBooksAndMovesTheWholeVisit(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "deskvisit")
	all := h.addStaff(t, tn, 1)
	h.performs(t, tn, all[0], tn.serviceID, beard)
	start := nextTue(t, "09:00")
	b := h.mustDeskBook(t, tn.owner, tn, deskBody(tn, start, map[string]any{"added_service_ids": []string{beard}})).Booking
	if !b.Appointment.End.Equal(start.Add(75 * time.Minute)) {
		t.Fatalf("desk booking = %+v", b)
	}

	to := nextTue(t, "10:00")
	path := "/v1/providers/" + tn.providerID + "/bookings/" + b.ID + "/reschedule"
	status, env := h.write(t, tn.owner, path, moveBody(1, to, map[string]any{"staff_id": all[1], "reason": "Running late"}))
	expectError(t, "move to staff who does one of the two", status, env, 422, "STAFF_NOT_ELIGIBLE")
	if got := h.mustMove(t, tn.owner, path, moveBody(1, to, map[string]any{"reason": "Running late"})); !got.Appointment.End.Equal(to.Add(75 * time.Minute)) {
		t.Errorf("moved to %+v", got.Appointment)
	}
}

func TestBookingServices_LosingOneServiceAffectsTheVisit(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "losing")
	all := h.addStaff(t, tn, 2)
	h.performs(t, tn, all[0], tn.serviceID, beard)
	h.performs(t, tn, all[1], tn.serviceID, beard) // all[2] does haircuts only
	c, att := h.newCustomer(t, "Selam")
	body := bookBody(tn, att, tue(t, "10:00"), both(beard))
	body["staff_id"] = all[0]
	h.mustVisit(t, c, body)

	p := h.mustPreview(t, tn.owner, tn, change("set_service_eligibility", all[0], map[string]any{"service_ids": []string{tn.serviceID}}))
	if p.reasons() != "Selam not_eligible" {
		t.Fatalf("affected = %q", p.reasons())
	}
	if got := p.Affected[0].Candidates; len(got) != 1 || got[0].StaffID != all[1] {
		t.Errorf("replacements = %+v, want only %s", got, all[1])
	}
}

// Visits of different lengths collide wherever they overlap, not only when they
// start together.
func TestConcurrencyBooking_VisitsOfSeveralServicesOverOneCalendar(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, beard := h.withBeardTrim(t, "visits")
	attempts := make([]bookingAttempt, 30)
	for i := range attempts {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		// 09:30 to 10:45 with both, 10:00 to 10:45 with the haircut alone.
		body := bookBody(tn, att, tue(t, "10:00"), nil)
		if i%2 == 0 {
			body = bookBody(tn, att, tue(t, "09:30"), both(beard))
		}
		attempts[i] = bookingAttempt{who: c, body: body}
	}
	expectTally(t, tally(h.race(t, attempts)), map[string]int{"created": 1, "409 SLOT_UNAVAILABLE": 29})
	h.expectNoDoubleBooking(t)
}
