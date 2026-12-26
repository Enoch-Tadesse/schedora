package http_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/schedora/schedora/internal/platform/id"
)

// atOnce runs different requests at the same moment.
func atOnce(calls []func() (int, envelope)) []outcome {
	return fire(len(calls), func(i int) (int, envelope) { return calls[i]() })
}

// S13-AC3: a booking and a schedule change race for one calendar. Whatever
// happens first, no booking ends outside working time.
func TestConcurrencyScheduleChange_AgainstBookings(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-change")
	const rounds = 100
	h.exec(t, `UPDATE providers SET max_future_bookings_per_customer = 200, max_advance_days = 365 WHERE id = $1`, tn.providerID)
	c, att := h.newCustomer(t, "Selam")
	booked := 0
	for i := range rounds {
		// Every round has a Tuesday morning hour of its own.
		start := nextTue(t, []string{"09:00", "10:00", "11:00"}[i%3]).AddDate(0, 0, 7*(i/3))
		local := start.In(newYork(t))
		var ch map[string]any
		if i%2 == 0 {
			ch = timeOff(tn.staffID, "leave", local.Format("2006-01-02T15:04"), local.Format("2006-01-02T")+"12:00")
			if i%3 == 2 {
				ch = timeOff(tn.staffID, "leave", local.Format("2006-01-02T15:04"), local.Format("2006-01-02T")+"11:59")
			}
		} else {
			ch = timeOff("", "day_off", local.Format("2006-01-02T15:04"), local.Format("2006-01-02T")+local.Add(59*60e9).Format("15:04"))
		}
		p := h.mustPreview(t, tn.owner, tn, ch)
		got := tally(atOnce([]func() (int, envelope){
			func() (int, envelope) {
				return h.doKey(t, c, http.MethodPost, "/v1/bookings", id.NewUUID(), bookBody(tn, att, start, nil))
			},
			func() (int, envelope) { return h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, ch)) },
		}))
		if got["created"] == 1 {
			booked++
		}
		if len(p.Affected) == 0 && got["created"] == 1 && got["409 SCHEDULE_PREVIEW_STALE"] != 1 {
			t.Fatalf("round %d: outcomes = %v", i, got)
		}
	}
	bad := h.count(t, `SELECT count(*) FROM bookings b JOIN time_off t ON t.provider_id = b.provider_id
		AND (t.staff_id IS NULL OR t.staff_id = b.staff_id) AND t.during && b.staff_blocked_during AND t.deleted_at IS NULL
		WHERE b.status = 'confirmed'`)
	if bad != 0 {
		t.Fatalf("%d bookings lie in time off", bad)
	}
	t.Logf("%d of %d rounds went to the booking", booked, rounds)
}

// A provider-wide change waits for bookings on every calendar.
func TestConcurrencyScheduleChange_ProviderWideAgainstTwoCalendars(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-wide")
	all := h.addStaff(t, tn, 1)
	closed := timeOff("", "day_off", "2026-06-09T00:00", "2026-06-10T00:00")
	p := h.mustPreview(t, tn.owner, tn, closed)
	calls := []func() (int, envelope){}
	for i := range 6 {
		c, att := h.newCustomer(t, fmt.Sprintf("Customer %d", i))
		body := bookBody(tn, att, nextTue(t, []string{"09:00", "10:00", "11:00"}[i/2]), map[string]any{"staff_id": all[i%2]})
		calls = append(calls, func() (int, envelope) {
			return h.doKey(t, c, http.MethodPost, "/v1/bookings", id.NewUUID(), body)
		})
	}
	calls = append(calls, func() (int, envelope) {
		return h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, closed))
	})
	atOnce(calls)
	booked, off := h.count(t, `SELECT count(*) FROM bookings`), h.count(t, `SELECT count(*) FROM time_off`)
	if (booked > 0) == (off > 0) {
		t.Fatalf("%d bookings and %d days off", booked, off)
	}
}

// Eligibility is read again once the calendar is locked.
func TestConcurrencyScheduleChange_EligibilityAgainstBookings(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-service")
	c, att := h.newCustomer(t, "Selam")
	none := change("set_service_eligibility", tn.staffID, map[string]any{"service_ids": []string{}})
	for i := range 20 {
		p := h.mustPreview(t, tn.owner, tn, none)
		start := nextTue(t, "10:00")
		atOnce([]func() (int, envelope){
			func() (int, envelope) {
				return h.doKey(t, c, http.MethodPost, "/v1/bookings", id.NewUUID(), bookBody(tn, att, start, map[string]any{"staff_id": tn.staffID}))
			},
			func() (int, envelope) { return h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, none)) },
		})
		if n := h.count(t, `SELECT count(*) FROM bookings b WHERE b.status = 'confirmed' AND NOT EXISTS (
			SELECT 1 FROM staff_services s WHERE s.staff_id = b.staff_id AND s.service_id = b.service_id)`); n != 0 {
			t.Fatalf("round %d: a booking with someone who no longer performs the service", i)
		}
		h.exec(t, `UPDATE bookings SET status = 'cancelled', payment_status = 'not_required' WHERE status = 'confirmed'`)
		h.exec(t, `INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at)
			VALUES (gen_random_uuid(), $1, $2, $3, now()) ON CONFLICT DO NOTHING`, tn.providerID, tn.staffID, tn.serviceID)
	}
}

// An invitation accepted while its calendar is removed gives no access.
func TestConcurrencyScheduleChange_RemovalAgainstInvites(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "race-invite")
	staff := h.addStaff(t, tn, 20)[1:]
	for i, staffID := range staff {
		var inv struct {
			InviteURL string `json:"invite_url"`
		}
		h.must(t, tn.owner, http.MethodPost, "/v1/providers/"+tn.providerID+"/member-invites", map[string]any{"role": "staff", "staff_id": staffID}, &inv)
		token := inv.InviteURL[strings.LastIndex(inv.InviteURL, "/")+1:]
		joiner := caller{userID: h.newUser(t, "Joiner", false)}
		remove := change("remove_staff", staffID, nil)
		p := h.mustPreview(t, tn.owner, tn, remove)
		got := tally(atOnce([]func() (int, envelope){
			func() (int, envelope) {
				return h.do(t, joiner, http.MethodPost, "/v1/member-invites/"+token+"/accept", nil)
			},
			func() (int, envelope) {
				return h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, remove))
			},
		}))
		if n := h.count(t, `SELECT count(*) FROM memberships WHERE staff_id = $1 AND removed_at IS NULL`, staffID); n != 0 {
			t.Fatalf("round %d: a member of a removed calendar, outcomes %v", i, got)
		}
		if n := h.count(t, `SELECT count(*) FROM staff WHERE id = $1 AND deleted_at IS NOT NULL`, staffID); n != 1 {
			t.Fatalf("round %d: the calendar stayed, outcomes %v", i, got)
		}
	}
}
