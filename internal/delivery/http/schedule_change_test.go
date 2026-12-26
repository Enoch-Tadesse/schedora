package http_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/schedora/schedora/internal/platform/id"
)

type changePreviewJSON struct {
	PreviewHash string `json:"preview_hash"`
	TimeZone    string `json:"time_zone"`
	Affected    []struct {
		BookingID  string `json:"booking_id"`
		Version    int    `json:"version"`
		Status     string `json:"status"`
		Name       string `json:"attendee_first_name"`
		Reason     string `json:"reason"`
		Movable    bool   `json:"movable"`
		Candidates []struct {
			StaffID string `json:"staff_id"`
		} `json:"replacement_candidates"`
	} `json:"affected"`
}

func (p changePreviewJSON) reasons() string {
	out := []string{}
	for _, a := range p.Affected {
		out = append(out, a.Name+" "+a.Reason)
	}
	return strings.Join(out, ", ")
}

// change builds one schedule change; staffID empty means the business.
func change(typ, staffID string, fields map[string]any) map[string]any {
	c := map[string]any{"type": typ}
	if staffID != "" {
		c["staff_id"] = staffID
	}
	maps.Copy(c, fields)
	return c
}

func interval(weekday int, start, end string) map[string]any {
	return map[string]any{"weekday": weekday, "start_local": start, "end_local": end}
}

func timeOff(staffID, kind, start, end string) map[string]any {
	return change("add_time_off", staffID, map[string]any{"kind": kind, "local_start": start, "local_end": end})
}

func changesPath(tn tenant) string { return "/v1/providers/" + tn.providerID + "/schedule-changes" }

func (h *providerHarness) preview(t *testing.T, c caller, tn tenant, ch map[string]any, out *changePreviewJSON) (int, envelope) {
	t.Helper()
	status, env := h.do(t, c, http.MethodPost, changesPath(tn)+"/preview", map[string]any{"changes": []any{ch}})
	if status == http.StatusOK && out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			t.Fatal(err)
		}
	}
	return status, env
}

func (h *providerHarness) mustPreview(t *testing.T, c caller, tn tenant, ch map[string]any) changePreviewJSON {
	t.Helper()
	var out changePreviewJSON
	if status, env := h.preview(t, c, tn, ch, &out); status != http.StatusOK {
		t.Fatalf("preview of %v = %d %+v", ch, status, env.Error)
	}
	return out
}

func commitBody(hash string, ch map[string]any, resolutions ...map[string]any) map[string]any {
	if resolutions == nil {
		resolutions = []map[string]any{}
	}
	return map[string]any{"changes": []any{ch}, "preview_hash": hash, "resolutions": resolutions}
}

// apply previews and commits a change that affects nothing or is resolved.
func (h *providerHarness) apply(t *testing.T, c caller, tn tenant, ch map[string]any, resolutions ...map[string]any) {
	t.Helper()
	p := h.mustPreview(t, c, tn, ch)
	if status, env := h.write(t, c, changesPath(tn), commitBody(p.PreviewHash, ch, resolutions...)); status != http.StatusOK {
		t.Fatalf("commit of %v = %d %+v", ch, status, env.Error)
	}
}

// setEligible makes exactly these staff perform a service, among others.
func (h *providerHarness) setEligible(t *testing.T, tn tenant, serviceID string, staffIDs ...string) {
	t.Helper()
	for _, sid := range staffIDs {
		h.apply(t, tn.owner, tn, change("set_service_eligibility", sid, map[string]any{"service_ids": []string{serviceID}}))
	}
}

func resolution(bookingID, action string, version int, fields map[string]any) map[string]any {
	r := map[string]any{"booking_id": bookingID, "action": action, "expected_version": version}
	maps.Copy(r, fields)
	return r
}

func (h *providerHarness) schedule(t *testing.T, tn tenant, staffID, from string) string {
	t.Helper()
	var out struct {
		Rules []struct {
			ID      string  `json:"id"`
			Weekday int     `json:"weekday"`
			Start   string  `json:"start_local"`
			End     string  `json:"end_local"`
			From    string  `json:"effective_from"`
			To      *string `json:"effective_to"`
		} `json:"rules"`
		Breaks []struct {
			RuleID string `json:"rule_id"`
			Start  string `json:"start_local"`
			End    string `json:"end_local"`
		} `json:"breaks"`
	}
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/staff/"+staffID+"/schedule?from_date="+from, nil, &out)
	lines := []string{}
	for _, r := range out.Rules {
		line := fmt.Sprintf("%d %s-%s from %s", r.Weekday, r.Start, r.End, r.From)
		if r.To != nil {
			line += " to " + *r.To
		}
		for _, b := range out.Breaks {
			if b.RuleID == r.ID {
				line += " break " + b.Start + "-" + b.End
			}
		}
		lines = append(lines, line)
	}
	slices.Sort(lines)
	return strings.Join(lines, "; ")
}

// busyWeek is a tenant with two eligible staff, and two customers booked with
// the first on the next Tuesday at 9:00 and 11:00.
func (h *providerHarness) busyWeek(t *testing.T, slug string) (tn tenant, other string, c caller, first, second bookingJSON) {
	t.Helper()
	tn = h.bookableTenant(t, slug)
	h.clock.Advance(time.Second) // staff are listed in the order they joined
	other = h.addStaff(t, tn, 1)[1]
	c, att := h.newCustomer(t, "Selam Bekele")
	d, datt := h.newCustomer(t, "Dawit Alemu")
	first = h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), map[string]any{"staff_id": tn.staffID}))
	second = h.mustBook(t, d, bookBody(tn, datt, nextTue(t, "11:00"), map[string]any{"staff_id": tn.staffID}))
	return tn, other, c, first, second
}

// S13-T01, AC-054: new hours replace the pattern from a date on, breaks that
// still fit stay, and only bookings that lose their time are affected.
func TestScheduleChange_WeeklyHours(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, _, _, _, second := h.busyWeek(t, "weekly-hours")
	h.apply(t, tn.owner, tn, change("set_breaks", tn.staffID, map[string]any{
		"rule_id": h.scan1(t, `SELECT id FROM schedule_rules WHERE staff_id = $1 AND weekday = 1`, tn.staffID),
		"breaks":  []any{map[string]any{"start_local": "10:00", "end_local": "10:30"}},
	}))
	hours := func(from string, rules ...any) map[string]any {
		return change("set_weekly_hours", tn.staffID, map[string]any{"effective_from": from, "rules": rules})
	}

	early := hours("2026-06-09", interval(1, "09:00", "11:00"))
	p := h.mustPreview(t, tn.owner, tn, early)
	if p.reasons() != "Dawit outside_hours" || p.TimeZone != "Africa/Addis_Ababa" || !p.Affected[0].Movable || len(p.Affected[0].Candidates) != 1 {
		t.Fatalf("preview = %+v", p)
	}
	if got := h.schedule(t, tn, tn.staffID, "2026-06-01"); got != "1 09:00-12:00 from 2026-01-01 break 10:00-10:30; 2 09:00-12:00 from 2026-01-01" {
		t.Fatalf("a preview changed the schedule: %s", got)
	}
	// After the booking's day nobody is affected.
	if p := h.mustPreview(t, tn.owner, tn, hours("2026-06-10")); len(p.Affected) != 0 {
		t.Errorf("later hours affect %s", p.reasons())
	}
	status, env := h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, early))
	expectError(t, "unresolved", status, env, http.StatusUnprocessableEntity, "UNRESOLVED_BOOKINGS")
	if ids := fmt.Sprint(errDetails(env)["booking_ids"]); ids != "["+second.ID+"]" {
		t.Errorf("unresolved bookings = %s", ids)
	}
	h.apply(t, tn.owner, tn, early, resolution(second.ID, "cancel", 1, map[string]any{"reason": "We close earlier now"}))
	if got := h.schedule(t, tn, tn.staffID, "2026-06-01"); got != "1 09:00-11:00 from 2026-06-09 break 10:00-10:30; 1 09:00-12:00 from 2026-01-01 to 2026-06-08 break 10:00-10:30; 2 09:00-12:00 from 2026-01-01 to 2026-06-08" {
		t.Errorf("schedule = %s", got)
	}
	// Planning again from the same day replaces the plan.
	h.apply(t, tn.owner, tn, hours("2026-06-09", interval(1, "08:00", "11:00"), interval(4, "22:00", "02:00")))
	if got := h.schedule(t, tn, tn.staffID, "2026-06-09"); got != "1 08:00-11:00 from 2026-06-09 break 10:00-10:30; 4 22:00-02:00 from 2026-06-09" {
		t.Errorf("schedule = %s", got)
	}

	// Opening hours cut every calendar.
	p = h.mustPreview(t, tn.owner, tn, change("set_weekly_hours", "", map[string]any{"effective_from": "2026-06-02", "rules": []any{interval(1, "10:00", "20:00")}}))
	if p.reasons() != "Selam outside_hours" || len(p.Affected[0].Candidates) != 0 {
		t.Errorf("opening hours: %+v", p)
	}
}

// S13-T01, AC-055: what the server refuses.
func TestScheduleChange_Validation(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "change-rules")
	other := h.setupTenant(t, "change-other")
	rule := h.scan1(t, `SELECT id FROM schedule_rules WHERE staff_id = $1`, tn.staffID)
	day, holiday := id.New(id.PublicHoliday), id.New(id.TimeOff)
	h.exec(t, `INSERT INTO public_holidays (id, name, local_date, tentative) VALUES ($1, 'Test Day', '2026-06-09', false)`, day)
	h.exec(t, `INSERT INTO time_off (id, provider_id, kind, holiday_id, during, created_by_user_id)
		VALUES ($1, $2, 'holiday', $3, tstzrange($4, $5, '[)'), $6)`, holiday, tn.providerID, day, nextTue(t, "00:00"), nextTue(t, "23:00"), tn.owner.userID)
	weekly := func(from string, rules ...any) map[string]any {
		return change("set_weekly_hours", tn.staffID, map[string]any{"effective_from": from, "rules": rules})
	}
	breaks := func(ruleID string, b ...any) map[string]any {
		return change("set_breaks", tn.staffID, map[string]any{"rule_id": ruleID, "breaks": b})
	}
	pause := func(start, end string) map[string]any { return map[string]any{"start_local": start, "end_local": end} }
	for what, tc := range map[string]struct {
		change map[string]any
		field  string
	}{
		"unknown type":       {change("close_forever", "", nil), "changes[0].type"},
		"yesterday":          {weekly("2026-05-31"), "changes[0].effective_from"},
		"no date":            {weekly("soon"), "changes[0].effective_from"},
		"years ahead":        {weekly("2028-01-01"), "changes[0].effective_from"},
		"no length":          {weekly("2026-06-01", interval(1, "09:00", "09:00")), "changes[0].rules[0]"},
		"overlapping hours":  {weekly("2026-06-01", interval(1, "09:00", "12:00"), interval(1, "11:00", "13:00")), "changes[0].rules[1]"},
		"overnight overlap":  {weekly("2026-06-01", interval(6, "22:00", "03:00"), interval(0, "02:00", "05:00")), "changes[0].rules[1]"},
		"bad clock":          {weekly("2026-06-01", interval(1, "9am", "12:00")), "changes[0].rules[0]"},
		"break outside":      {breaks(rule, pause("08:30", "09:30")), "changes[0].breaks[0]"},
		"overlapping breaks": {breaks(rule, pause("10:00", "11:00"), pause("10:30", "11:30")), "changes[0].breaks[1]"},
		"another rule":       {breaks(id.New(id.ScheduleRule)), "changes[0].rule_id"},
		"no staff":           {change("remove_staff", "", nil), "changes[0].staff_id"},
		"foreign staff":      {timeOff(other.staffID, "leave", "2026-06-02T09:00", "2026-06-02T10:00"), "staff_id"},
		"ends before":        {timeOff(tn.staffID, "leave", "2026-06-02T09:00", "2026-06-02T09:00"), "changes[0].local_end"},
		"in the past":        {timeOff(tn.staffID, "leave", "2026-05-01T09:00", "2026-05-02T09:00"), "changes[0].local_end"},
		"longer than a year": {timeOff(tn.staffID, "leave", "2026-06-02T09:00", "2027-07-02T09:00"), "changes[0].local_end"},
		"holiday by hand":    {timeOff("", "holiday", "2026-06-02T09:00", "2026-06-02T10:00"), "changes[0].kind"},
		"remove a holiday":   {change("remove_time_off", "", map[string]any{"time_off_id": holiday}), "changes[0].time_off_id"},
		"foreign service":    {change("set_service_eligibility", tn.staffID, map[string]any{"service_ids": []string{other.serviceID}}), "changes[0].service_ids"},
	} {
		status, env := h.preview(t, tn.owner, tn, tc.change, nil)
		expectError(t, what, status, env, http.StatusBadRequest, "VALIDATION_FAILED")
		if fieldsOf(t, env)[tc.field] == nil {
			t.Errorf("%s: fields = %v, want %s", what, fieldsOf(t, env), tc.field)
		}
	}
	status, env := h.preview(t, tn.owner, tn, change("remove_time_off", "", map[string]any{"time_off_id": id.New(id.TimeOff)}), nil)
	expectError(t, "unknown time off", status, env, http.StatusNotFound, "NOT_FOUND")
	status, env = h.do(t, tn.owner, http.MethodPost, changesPath(tn)+"/preview", map[string]any{"changes": []any{}})
	expectError(t, "nothing to change", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = h.write(t, tn.owner, changesPath(tn), map[string]any{"changes": []any{weekly("2026-06-01")}, "resolutions": []any{}})
	expectError(t, "no hash", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
}

// AC-061, S13-T03: leave over two bookings, one reassigned and one cancelled.
func TestScheduleChange_LeaveWithResolutions(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn, other, c, first, second := r.busyWeek(t, "leave")
	phone := r.device(t, c, "phone")
	r.work(t)
	leave := timeOff(tn.staffID, "leave", "2026-06-09T08:00", "2026-06-10T00:00")
	p := r.mustPreview(t, tn.owner, tn, leave)
	if p.reasons() != "Selam time_off, Dawit time_off" || p.Affected[0].Candidates[0].StaffID != other {
		t.Fatalf("preview = %+v", p)
	}

	good := resolution(first.ID, "reassign", 1, map[string]any{"staff_id": other, "reason": "Hana is on leave"})
	gone := resolution(second.ID, "cancel", 1, map[string]any{"reason": "Nobody can take over"})
	for what, tc := range map[string]struct {
		second map[string]any
		status int
		code   string
	}{
		"stays with the absent": {resolution(second.ID, "reassign", 1, map[string]any{"staff_id": tn.staffID}), 422, "STAFF_NOT_ELIGIBLE"},
		"old version":           {resolution(second.ID, "reassign", 7, map[string]any{"staff_id": other}), 409, "BOOKING_CHANGED"},
		"taken time":            {resolution(second.ID, "reschedule", 1, map[string]any{"staff_id": other, "start": nextTue(t, "09:15")}), 409, "SLOT_UNAVAILABLE"},
		"into the leave":        {resolution(second.ID, "reschedule", 1, map[string]any{"start": nextTue(t, "10:00")}), 422, "OUTSIDE_WORKING_HOURS"},
		"no reason":             {resolution(second.ID, "cancel", 1, nil), 400, "VALIDATION_FAILED"},
		"no new time":           {resolution(second.ID, "reschedule", 1, nil), 400, "VALIDATION_FAILED"},
		"twice":                 {resolution(first.ID, "cancel", 1, map[string]any{"reason": "x"}), 400, "VALIDATION_FAILED"},
		"not affected":          {resolution(id.New(id.Booking), "cancel", 1, map[string]any{"reason": "x"}), 400, "VALIDATION_FAILED"},
	} {
		status, env := r.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, leave, good, tc.second))
		expectError(t, what, status, env, tc.status, tc.code)
		if tc.status != 400 && errDetails(env)["booking_id"] != second.ID {
			t.Errorf("%s: details = %v", what, errDetails(env))
		}
	}
	// A refusal changed nothing, not even the good half.
	if n := r.count(t, `SELECT count(*) FROM bookings WHERE version = 1 AND staff_id = $1`, tn.staffID); n != 2 {
		t.Fatalf("%d bookings are unchanged, want 2", n)
	}

	r.clock.Advance(time.Minute)
	key, body := id.NewUUID(), commitBody(p.PreviewHash, leave, good, gone)
	var out struct {
		Applied  bool           `json:"applied"`
		Versions map[string]int `json:"staff_versions"`
		Resolved []bookingJSON  `json:"resolved"`
	}
	for range 2 { // the second time is a retry with the same key
		status, env := r.doKey(t, tn.owner, http.MethodPost, changesPath(tn), key, body)
		if status != http.StatusOK || json.Unmarshal(env.Data, &out) != nil {
			t.Fatalf("commit = %d %+v", status, env.Error)
		}
	}
	if !out.Applied || len(out.Versions) != 1 || out.Versions[tn.staffID] == 0 || len(out.Resolved) != 2 {
		t.Errorf("applied = %+v", out)
	}
	if got := r.scan1(t, `SELECT string_agg(status || ' ' || version || ' ' || (staff_id = $1), ', ' ORDER BY appointment_during) FROM bookings`, other); got != "confirmed 2 true, cancelled 2 false" {
		t.Errorf("bookings = %s", got)
	}
	if got := r.scan1(t, `SELECT (free_cancel_until = lower(appointment_during)) || ' ' || (operational->>'staff_name') FROM bookings WHERE id = $1`, first.ID); got != "true Staff 0" {
		t.Errorf("reassigned booking = %s", got)
	}
	if n := r.count(t, `SELECT count(*) FROM reliability_events WHERE kind = 'provider_cancellation' AND booking_id = $1`, second.ID); n != 1 {
		t.Errorf("%d reliability events, want 1", n)
	}
	if n := r.count(t, `SELECT count(*) FROM time_off WHERE staff_id = $1 AND kind = 'leave'`, tn.staffID); n != 1 {
		t.Errorf("%d leaves, want 1", n)
	}
	if n := r.count(t, `SELECT count(*) FROM audit_log WHERE action = 'schedule.changed' AND after->>'type' = 'add_time_off'`); n != 1 {
		t.Errorf("%d audit rows, want 1", n)
	}
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed", "booking_changed")
	if msg := r.push.last(t, phone); !strings.Contains(msg.Body, "Staff 0") || !strings.HasPrefix(msg.DeepLink, "/m/") {
		t.Errorf("push = %+v", msg)
	}

	// Taking the leave away again affects nobody.
	r.apply(t, tn.owner, tn, change("remove_time_off", "", map[string]any{"time_off_id": r.scan1(t, `SELECT id FROM time_off WHERE kind = 'leave'`)}))
	if n := r.count(t, `SELECT count(*) FROM time_off WHERE deleted_at IS NULL`); n != 0 {
		t.Errorf("%d time off rows are left", n)
	}
}

// S13-AC2: what is previewed is what is applied.
func TestScheduleChange_StalePreview(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "stale")
	c, att := h.newCustomer(t, "Selam")
	leave := timeOff(tn.staffID, "leave", "2026-06-09T08:00", "2026-06-09T20:00")
	empty := h.mustPreview(t, tn.owner, tn, leave)
	b := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "10:00"), nil))
	status, env := h.write(t, tn.owner, changesPath(tn), commitBody(empty.PreviewHash, leave))
	expectError(t, "a booking since the preview", status, env, http.StatusConflict, "SCHEDULE_PREVIEW_STALE")
	if n := h.count(t, `SELECT count(*) FROM time_off`); n != 0 {
		t.Error("a stale commit wrote time off")
	}
	p := h.mustPreview(t, tn.owner, tn, leave)
	h.mustMove(t, tn.owner, deskPath(tn, b.ID, "reschedule"), moveBody(1, nextTue(t, "11:00"), map[string]any{"reason": "Late"}))
	status, env = h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, leave, resolution(b.ID, "cancel", 1, map[string]any{"reason": "Closed"})))
	expectError(t, "a booking that moved", status, env, http.StatusConflict, "SCHEDULE_PREVIEW_STALE")
}

// Requests can only be declined, and an appointment that has begun cancelled
// (TSP §4.13: an absence that starts now).
func TestScheduleChange_RequestsAndRunningAppointments(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "running")
	other := h.addStaff(t, tn, 1)[1]
	c, att := h.newCustomer(t, "Selam")
	d, datt := h.newCustomer(t, "Dawit")
	h.clock.Set(nextTue(t, "00:00").Add(-6 * time.Hour))
	running := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), map[string]any{"staff_id": tn.staffID}))
	h.clock.Set(nextTue(t, "08:30"))
	h.approvalMode(t, tn)
	h.exec(t, `UPDATE providers SET min_notice_minutes = 0, approval_cutoff_minutes = 15 WHERE id = $1`, tn.providerID)
	request := h.mustBook(t, d, bookBody(tn, datt, nextTue(t, "11:00"), map[string]any{"staff_id": tn.staffID}))
	h.clock.Set(nextTue(t, "09:20"))

	absent := timeOff(tn.staffID, "leave", "2026-06-09T09:20", "2026-06-10T00:00")
	p := h.mustPreview(t, tn.owner, tn, absent)
	if p.reasons() != "Selam time_off, Dawit time_off" || p.Affected[0].Movable || p.Affected[1].Movable || len(p.Affected[1].Candidates) != 0 {
		t.Fatalf("preview = %+v", p)
	}
	ends := func(id string) map[string]any {
		return resolution(id, "cancel", 1, map[string]any{"reason": "Hana went home"})
	}
	status, env := h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, absent, ends(running.ID),
		resolution(request.ID, "reassign", 1, map[string]any{"staff_id": other})))
	expectError(t, "moving a request", status, env, http.StatusBadRequest, "VALIDATION_FAILED")
	status, env = h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, absent, ends(request.ID),
		resolution(running.ID, "reassign", 1, map[string]any{"staff_id": other})))
	expectError(t, "moving a running appointment", status, env, http.StatusConflict, "INVALID_TRANSITION")
	h.apply(t, tn.owner, tn, absent, ends(running.ID), ends(request.ID))
	if got := h.scan1(t, `SELECT string_agg(status, ', ' ORDER BY appointment_during) FROM bookings`); got != "cancelled, declined" {
		t.Errorf("bookings = %s", got)
	}
	if n := h.count(t, `SELECT count(*) FROM reliability_events`); n != 1 {
		t.Errorf("%d reliability events, want 1", n)
	}
}

// S13-T04 and T05, AC-062: a service or a person leaves.
func TestScheduleChange_EligibilityAndRemoval(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, other, _, first, second := h.busyWeek(t, "leaver")
	h.exec(t, `UPDATE providers SET max_future_bookings_per_customer = 9 WHERE id = $1`, tn.providerID)
	staff, membership := h.addMember(t, tn, "staff")

	none := change("set_service_eligibility", tn.staffID, map[string]any{"service_ids": []string{}})
	p := h.mustPreview(t, tn.owner, tn, none)
	if p.reasons() != "Selam not_eligible, Dawit not_eligible" {
		t.Fatalf("preview = %+v", p)
	}
	status, env := h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, none,
		resolution(first.ID, "reassign", 1, map[string]any{"staff_id": other}),
		resolution(second.ID, "reschedule", 1, map[string]any{"start": nextTue(t, "10:00")})))
	expectError(t, "staying with someone who lost the service", status, env, http.StatusUnprocessableEntity, "STAFF_NOT_ELIGIBLE")

	// S13-T08: the membership cannot go while the calendar has bookings.
	member := "/v1/providers/" + tn.providerID + "/members/" + membership
	status, env = h.do(t, tn.owner, http.MethodDelete, member, nil)
	expectError(t, "member with bookings ahead", status, env, http.StatusConflict, "FUTURE_BOOKINGS_EXIST")

	leaver := change("remove_staff", tn.staffID, nil)
	if p := h.mustPreview(t, tn.owner, tn, leaver); p.reasons() != "Selam staff_removed, Dawit staff_removed" {
		t.Fatalf("preview = %+v", p)
	}
	h.apply(t, tn.owner, tn, leaver,
		resolution(first.ID, "reassign", 1, map[string]any{"staff_id": other}),
		resolution(second.ID, "reschedule", 1, map[string]any{"staff_id": other, "start": nextTue(t, "10:00"), "reason": "Hana left"}))
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE status = 'confirmed' AND staff_id = $1`, other); n != 2 {
		t.Errorf("%d bookings moved, want 2", n)
	}
	status, env = h.do(t, staff, http.MethodGet, "/v1/providers/"+tn.providerID+"/calendar?from=2026-06-09&to=2026-06-09", nil)
	expectError(t, "the one who left", status, env, http.StatusNotFound, "NOT_FOUND")
	var list struct {
		Items []idOnly `json:"items"`
	}
	h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/staff", nil, &list)
	if len(list.Items) != 1 || list.Items[0].ID != other {
		t.Errorf("staff = %+v", list.Items)
	}
}

// An owner who also served customers stays an owner without the calendar.
func TestScheduleChange_RemovingTheOwnersCalendarKeepsTheOwner(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "owner-calendar")
	h.exec(t, `UPDATE memberships SET staff_id = $1 WHERE provider_id = $2 AND role = 'owner'`, tn.staffID, tn.providerID)
	h.apply(t, tn.owner, tn, change("remove_staff", tn.staffID, nil))
	if got := h.scan1(t, `SELECT role || ' ' || coalesce(staff_id, 'none') FROM memberships WHERE provider_id = $1 AND removed_at IS NULL`, tn.providerID); got != "owner none" {
		t.Errorf("membership = %s", got)
	}
}

// S13-T06, S13-AC5: the desk blocks time and does nothing else.
func TestScheduleChange_ReceptionistOnlyBlocks(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "desk-blocks")
	desk, _ := h.addMember(t, tn, "receptionist")
	staff, _ := h.addMember(t, tn, "staff")
	leave := h.addTimeOff(t, tn, tn.staffID, "leave", nextTue(t, "09:00"), nextTue(t, "10:00"), "")
	block := timeOff(tn.staffID, "manual_block", "2026-06-02T10:00", "2026-06-02T11:00")
	for what, ch := range map[string]map[string]any{
		"hours":        change("set_weekly_hours", tn.staffID, map[string]any{"effective_from": "2026-06-02", "rules": []any{}}),
		"breaks":       change("set_breaks", tn.staffID, nil),
		"leave":        timeOff(tn.staffID, "leave", "2026-06-02T10:00", "2026-06-02T11:00"),
		"ending leave": change("remove_time_off", "", map[string]any{"time_off_id": leave}),
		"services":     change("set_service_eligibility", tn.staffID, nil),
		"removal":      change("remove_staff", tn.staffID, nil),
	} {
		status, env := h.preview(t, desk, tn, ch, nil)
		expectError(t, what, status, env, http.StatusNotFound, "NOT_FOUND")
		status, env = h.write(t, desk, changesPath(tn), commitBody("x", ch))
		expectError(t, what, status, env, http.StatusNotFound, "NOT_FOUND")
	}
	status, env := h.preview(t, staff, tn, block, nil)
	expectError(t, "staff role", status, env, http.StatusNotFound, "NOT_FOUND")
	h.apply(t, desk, tn, block)
	h.apply(t, desk, tn, change("remove_time_off", "", map[string]any{"time_off_id": h.scan1(t, `SELECT id FROM time_off WHERE kind = 'manual_block'`)}))
}

// S13-T09, S13-AC6, AC-019: customers learn that the business moves.
func TestProviderUpdate_MovesBookingsWithTheBusiness(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn, _, c, first, _ := r.busyWeek(t, "moving")
	r.work(t)
	path := "/v1/providers/" + tn.providerID
	r.must(t, tn.owner, http.MethodPatch, path, map[string]any{"name": "New name"}, nil)
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
	if got := r.scan1(t, `SELECT string_agg(version || ' ' || (operational->>'provider_name') || ' ' || (free_cancel_until IS NULL), ', ') FROM bookings`); got != "1 New name true, 1 New name true" {
		t.Errorf("after a new name: %s", got)
	}

	r.clock.Advance(time.Minute)
	r.must(t, tn.owner, http.MethodPatch, path, map[string]any{"landmark": "Behind the stadium", "location": map[string]any{"lat": 9.02, "lng": 38.77}}, nil)
	if got := r.scan1(t, `SELECT string_agg(version || ' ' || (operational->>'landmark') || ' ' || (operational->>'lat') || ' ' || (free_cancel_until = lower(appointment_during)), ', ') FROM bookings`); got != "2 Behind the stadium 9.02 true, 2 Behind the stadium 9.02 true" {
		t.Errorf("after a move: %s", got)
	}
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed", "booking_changed")
	if n := r.inbox(t, c, "").Items[0]; !strings.Contains(n.Body, "Behind the stadium") || !n.Urgent {
		t.Errorf("message = %+v", n)
	}
	if n := r.count(t, `SELECT count(*) FROM booking_history WHERE booking_id = $1 AND action = 'relocated' AND before->>'landmark' IS NOT NULL`, first.ID); n != 1 {
		t.Errorf("%d history rows, want 1", n)
	}
	// The same place again is no move.
	r.must(t, tn.owner, http.MethodPatch, path, map[string]any{"landmark": "Behind the stadium"}, nil)
	if n := r.count(t, `SELECT count(*) FROM bookings WHERE version = 2`); n != 2 {
		t.Errorf("%d bookings kept their version, want 2", n)
	}
}

// A correction of the directions reaches the bookings but is not a move.
func TestProviderUpdate_NewDirectionsAreNoMove(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn, _, c, _, _ := r.busyWeek(t, "directions")
	r.work(t)
	r.must(t, tn.owner, http.MethodPatch, "/v1/providers/"+tn.providerID, map[string]any{"landmark": "Behind the post office", "sub_city": "Bole"}, nil)
	r.work(t)
	r.expectInbox(t, "customer", c, "booking_confirmed")
	if n := r.count(t, `SELECT count(*) FROM bookings WHERE version = 1 AND free_cancel_until IS NULL
		AND operational->>'landmark' = 'Behind the post office' AND operational->>'sub_city' = 'Bole'`); n != 2 {
		t.Errorf("%d bookings only got the new directions, want 2", n)
	}
}

// The desk hears about a request even when the business moves before the worker
// gets to it, and a second move replaces the news of the first.
func TestProviderUpdate_MoveDoesNotHideARequest(t *testing.T) {
	t.Parallel()
	r := newNotifyRig(t)
	tn := r.bookableTenant(t, "moving-request")
	r.approvalMode(t, tn)
	c, att := r.newCustomer(t, "Selam")
	r.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	for _, lat := range []float64{9.02, 9.03} {
		r.must(t, tn.owner, http.MethodPatch, "/v1/providers/"+tn.providerID, map[string]any{"location": map[string]any{"lat": lat, "lng": 38.77}}, nil)
	}
	r.work(t)
	r.expectInbox(t, "owner", tn.owner, "approval_request")
	r.expectInbox(t, "customer", c, "booking_changed")
}

// A booking may move to time that another affected booking gives up in the same
// change, whichever comes first.
func TestScheduleChange_MovesIntoTimeThatIsGivenUp(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn := h.bookableTenant(t, "chain")
	c, att := h.newCustomer(t, "Selam")
	d, datt := h.newCustomer(t, "Dawit")
	first := h.mustBook(t, c, bookBody(tn, att, nextTue(t, "09:00"), nil))
	second := h.mustBook(t, d, bookBody(tn, datt, nextTue(t, "10:00"), nil))
	leave := timeOff(tn.staffID, "leave", "2026-06-09T09:00", "2026-06-09T10:15")
	to := func(b bookingJSON, at string) map[string]any {
		return resolution(b.ID, "reschedule", 1, map[string]any{"start": nextTue(t, at)})
	}
	p := h.mustPreview(t, tn.owner, tn, leave)
	status, env := h.write(t, tn.owner, changesPath(tn), commitBody(p.PreviewHash, leave, to(first, "10:15"), to(second, "10:30")))
	expectError(t, "two bookings at one time", status, env, http.StatusConflict, "SLOT_UNAVAILABLE")
	h.apply(t, tn.owner, tn, leave, to(first, "10:15"), to(second, "11:15"))
	if n := h.count(t, `SELECT count(*) FROM bookings WHERE status = 'confirmed' AND version = 2`); n != 2 {
		t.Errorf("%d bookings moved, want 2", n)
	}
}

// Who left stays on the days they worked, so that outcomes can be recorded.
func TestCalendar_ShowsRemovedStaffWithBookings(t *testing.T) {
	t.Parallel()
	h := newProviderHarness(t)
	tn, other, _, first, second := h.busyWeek(t, "left-today")
	h.clock.Set(nextTue(t, "10:30"))
	h.apply(t, tn.owner, tn, change("remove_staff", tn.staffID, nil), resolution(second.ID, "reassign", 1, map[string]any{"staff_id": other}))
	staffOn := func(date string) string {
		var out struct {
			Staff []idOnly `json:"staff"`
		}
		h.must(t, tn.owner, http.MethodGet, "/v1/providers/"+tn.providerID+"/calendar?from="+date+"&to="+date, nil, &out)
		ids := []string{}
		for _, s := range out.Staff {
			ids = append(ids, s.ID)
		}
		return strings.Join(ids, " ")
	}
	if got := staffOn("2026-06-09"); got != tn.staffID+" "+other {
		t.Errorf("staff on the last day = %s", got)
	}
	if got := staffOn("2026-06-10"); got != other {
		t.Errorf("staff on the next day = %s", got)
	}
	h.mustWrite(t, tn.owner, deskPath(tn, first.ID, "no-show"), reasoned(1, "Did not come"))
}
