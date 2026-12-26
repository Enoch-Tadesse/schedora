package usecase

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Schedule changes (TSP §4.13, §5.10, S13). Working time changes only here.
// A preview and a commit run the same code: the change is written, the
// calendars are read back, and what the bookings lost is worked out. A preview
// then rolls everything back, so the two can never disagree on the rules.

// Types of change.
const (
	ChangeWeeklyHours = "set_weekly_hours"
	ChangeBreaks      = "set_breaks"
	ChangeAddTimeOff  = "add_time_off"
	ChangeEndTimeOff  = "remove_time_off"
	ChangeEligibility = "set_service_eligibility"
	ChangeRemoveStaff = "remove_staff"
)

// Limits of one request.
const (
	maxScheduleChanges  = 50
	maxWeeklyIntervals  = 70
	maxBreaksPerRule    = 10
	maxTimeOffDays      = 366
	maxTimeOffReason    = 300
	maxHoursAheadInDays = 366
)

const kindManualBlock = "manual_block"

// LocalInterval is a pair of wall-clock times like 09:00.
type LocalInterval struct {
	Weekday    int    `json:"weekday"`
	StartLocal string `json:"start_local"`
	EndLocal   string `json:"end_local"`
}

// ScheduleChange is one TSP §4.13 Change; Type says which fields count.
type ScheduleChange struct {
	Type          string          `json:"type"`
	StaffID       string          `json:"staff_id"` // empty: the business
	EffectiveFrom string          `json:"effective_from"`
	Rules         []LocalInterval `json:"rules"`
	RuleID        string          `json:"rule_id"`
	Breaks        []LocalInterval `json:"breaks"`
	Kind          string          `json:"kind"`
	LocalStart    string          `json:"local_start"`
	LocalEnd      string          `json:"local_end"`
	Reason        string          `json:"reason"`
	TimeOffID     string          `json:"time_off_id"`
	ServiceIDs    []string        `json:"service_ids"`
}

// Why a booking is affected.
const (
	ReasonStaffRemoved = "staff_removed"
	ReasonNotEligible  = "not_eligible"
	ReasonTimeOff      = "time_off"
	ReasonOutsideHours = "outside_hours"
)

// ReplacementView is a staff member who could take a booking over.
type ReplacementView struct {
	StaffID     string `json:"staff_id"`
	DisplayName string `json:"display_name"`
}

// AffectedBooking is a booking that a change takes the time or the staff
// member from.
type AffectedBooking struct {
	BookingID         string    `json:"booking_id"`
	Version           int       `json:"version"`
	Status            string    `json:"status"`
	StaffID           string    `json:"staff_id"`
	ServiceID         string    `json:"service_id"`
	AddedServiceIDs   []string  `json:"added_service_ids"`
	Appointment       RangeView `json:"appointment"`
	AttendeeFirstName string    `json:"attendee_first_name"`
	ServiceName       string    `json:"service_name"`
	Reason            string    `json:"reason"`
	// Movable is false for requests, which are answered first, and for
	// appointments that have started.
	Movable               bool              `json:"movable"`
	ReplacementCandidates []ReplacementView `json:"replacement_candidates"`
}

// SchedulePreview is the TSP §4.13 Preview.
type SchedulePreview struct {
	PreviewHash string            `json:"preview_hash"`
	TimeZone    string            `json:"time_zone"`
	Affected    []AffectedBooking `json:"affected"`
}

// scheduleEdit is a change being worked out inside a transaction.
type scheduleEdit struct {
	tx         pgx.Tx
	q          *sqlcgen.Queries
	providerID string
	by         Caller
	role       string
	now        time.Time
	loc        *time.Location
	today      availability.Date

	wide     bool // touches the business, not single calendars
	staffIDs []string
	versions map[string]int64
}

var errPreviewDone = errors.New("usecase: preview worked out")

// PreviewScheduleChanges says which bookings changes would affect (S13-T02).
// Nothing is stored.
func (s *BookingService) PreviewScheduleChanges(ctx context.Context, c Caller, providerID string, changes []ScheduleChange) (SchedulePreview, error) {
	var out SchedulePreview
	now := s.d.Clock.Now()
	err := inProviderTx(ctx, s.d.DB, c, providerID, DeskOnly, now, func(ctx context.Context, tx pgx.Tx, m Member) error {
		var err error
		if out, _, err = s.applyChanges(ctx, tx, c, m, now, changes, nil); err != nil {
			return err
		}
		return errPreviewDone
	})
	if errors.Is(err, errPreviewDone) {
		err = nil
	}
	return out, err
}

// applyChanges locks, writes the changes and returns what they affect. extra
// are other staff calendars the caller goes on to write to.
func (s *BookingService) applyChanges(ctx context.Context, tx pgx.Tx, c Caller, m Member, now time.Time, changes []ScheduleChange, extra []string) (SchedulePreview, *scheduleEdit, error) {
	e := &scheduleEdit{tx: tx, q: repository.Queries(tx), providerID: m.ProviderID, by: c, role: m.Role, now: now}
	if len(changes) == 0 || len(changes) > maxScheduleChanges {
		return SchedulePreview{}, nil, fieldError("changes", fmt.Sprintf("must hold 1 to %d changes", maxScheduleChanges))
	}
	if err := e.scope(ctx, m, changes); err != nil {
		return SchedulePreview{}, nil, err
	}
	if err := e.lock(ctx, extra); err != nil {
		return SchedulePreview{}, nil, err
	}
	tz, err := e.q.GetProviderTimeZone(ctx, e.providerID)
	if err != nil {
		return SchedulePreview{}, nil, notFoundOr(err)
	}
	if e.loc, err = loadZone(tz); err != nil {
		return SchedulePreview{}, nil, err
	}
	e.today = availability.Today(now, e.loc)

	before, err := e.read(ctx)
	if err != nil {
		return SchedulePreview{}, nil, err
	}
	for i, ch := range changes {
		if err := e.apply(ctx, fmt.Sprintf("changes[%d].", i), ch); err != nil {
			return SchedulePreview{}, nil, err
		}
		if err := s.auditChange(ctx, tx, e, ch); err != nil {
			return SchedulePreview{}, nil, err
		}
	}
	after, err := e.read(ctx)
	if err != nil {
		return SchedulePreview{}, nil, err
	}
	affected, err := e.affected(before, after)
	if err != nil {
		return SchedulePreview{}, nil, err
	}
	return SchedulePreview{PreviewHash: previewHash(affected), TimeZone: tz, Affected: affected}, e, nil
}

func (s *BookingService) auditChange(ctx context.Context, tx pgx.Tx, e *scheduleEdit, ch ScheduleChange) error {
	target, targetID := "provider", e.providerID
	if ch.StaffID != "" {
		target, targetID = "staff", ch.StaffID
	}
	after := map[string]any{"type": ch.Type}
	switch ch.Type {
	case ChangeWeeklyHours:
		after["effective_from"], after["rules"] = ch.EffectiveFrom, ch.Rules
	case ChangeBreaks:
		after["rule_id"], after["breaks"] = ch.RuleID, ch.Breaks
	case ChangeAddTimeOff:
		after["kind"], after["local_start"], after["local_end"] = ch.Kind, ch.LocalStart, ch.LocalEnd
	case ChangeEndTimeOff:
		after["time_off_id"] = ch.TimeOffID
	case ChangeEligibility:
		after["service_ids"] = ch.ServiceIDs
	}
	_, err := s.d.Audit.Write(ctx, tx, repository.AuditEntry{
		ActorUserID: e.by.UserID, ActorRole: e.role, ProviderID: e.providerID, Action: "schedule.changed",
		TargetType: target, TargetID: targetID, After: after, RequestID: e.by.RequestID,
	})
	return err
}

// scope finds the calendars the changes touch and refuses a receptionist
// anything but manual blocks (S13-T06), as if the route were not there.
func (e *scheduleEdit) scope(ctx context.Context, m Member, changes []ScheduleChange) error {
	for i, ch := range changes {
		kind := ch.Kind
		staffID := ch.StaffID
		switch ch.Type {
		case ChangeWeeklyHours, ChangeAddTimeOff:
		case ChangeEndTimeOff:
			row, err := e.q.GetTimeOff(ctx, sqlcgen.GetTimeOffParams{ID: ch.TimeOffID, ProviderID: e.providerID})
			if err != nil {
				return notFoundOr(err)
			}
			kind, staffID = row.Kind, row.StaffID.String
		case ChangeBreaks, ChangeEligibility, ChangeRemoveStaff:
			if staffID == "" && m.IsOwner() {
				return fieldError(fmt.Sprintf("changes[%d].staff_id", i), "is required")
			}
		default:
			return fieldError(fmt.Sprintf("changes[%d].type", i), "is not a schedule change")
		}
		blocks := ch.Type == ChangeAddTimeOff || ch.Type == ChangeEndTimeOff
		if !m.IsOwner() && (!blocks || kind != kindManualBlock) {
			return errs.New(errs.NotFound)
		}
		if staffID == "" {
			e.wide = true
			continue
		}
		e.staffIDs = append(e.staffIDs, staffID)
	}
	e.staffIDs = sortedUnique(e.staffIDs)
	return nil
}

// lock takes the provider row, then staff rows in ascending ID order. Bookings
// hold both rows more weakly, so a booking and a change of the same calendar
// wait for each other (AC-061).
func (e *scheduleEdit) lock(ctx context.Context, extra []string) error {
	if e.wide {
		if _, err := e.q.LockProvider(ctx, e.providerID); err != nil {
			return notFoundOr(err)
		}
	} else if _, err := e.q.LockBookingProvider(ctx, e.providerID); err != nil {
		return notFoundOr(err)
	}
	live, err := e.q.ListLiveStaffIDs(ctx, e.providerID)
	if err != nil {
		return err
	}
	for _, sid := range e.staffIDs {
		if _, ok := slices.BinarySearch(live, sid); !ok {
			return fieldError("staff_id", "is not a staff calendar of this business")
		}
	}
	if e.wide {
		e.staffIDs = live
	}
	_, err = e.q.LockStaffRows(ctx, sqlcgen.LockStaffRowsParams{ProviderID: e.providerID, Ids: unionSorted(e.staffIDs, extra)})
	return err
}

// apply writes one change.
func (e *scheduleEdit) apply(ctx context.Context, field string, ch ScheduleChange) error {
	switch ch.Type {
	case ChangeWeeklyHours:
		return e.setWeeklyHours(ctx, field, ch)
	case ChangeBreaks:
		return e.setBreaks(ctx, field, ch)
	case ChangeAddTimeOff:
		return e.addTimeOff(ctx, field, ch)
	case ChangeEndTimeOff:
		return e.endTimeOff(ctx, field, ch)
	case ChangeEligibility:
		return e.setEligibility(ctx, field, ch)
	case ChangeRemoveStaff:
		return e.removeStaff(ctx, ch.StaffID)
	}
	return fieldError(field+"type", "is not a schedule change")
}

func parseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil
}

func pgClock(minute int) pgtype.Time {
	return pgtype.Time{Microseconds: int64(minute) * int64(time.Minute/time.Microsecond), Valid: true}
}

func (e *scheduleEdit) setWeeklyHours(ctx context.Context, field string, ch ScheduleChange) error {
	from, err := availability.ParseDate(ch.EffectiveFrom)
	switch {
	case err != nil:
		return fieldError(field+"effective_from", "must be a date like 2026-06-01")
	case from.Before(e.today):
		return fieldError(field+"effective_from", "must be today or later")
	case e.today.DaysUntil(from) > maxHoursAheadInDays:
		return fieldError(field+"effective_from", fmt.Sprintf("must be within %d days", maxHoursAheadInDays))
	case len(ch.Rules) > maxWeeklyIntervals:
		return fieldError(field+"rules", fmt.Sprintf("must hold at most %d intervals", maxWeeklyIntervals))
	}
	week := make([]availability.WeeklyInterval, len(ch.Rules))
	for i, r := range ch.Rules {
		start, ok1 := parseClock(r.StartLocal)
		end, ok2 := parseClock(r.EndLocal)
		if !ok1 || !ok2 {
			return fieldError(fmt.Sprintf("%srules[%d]", field, i), "must have times like 09:00")
		}
		week[i] = availability.WeeklyInterval{Weekday: r.Weekday, StartMinute: start, EndMinute: end}
	}
	if i, problem := availability.CheckWeek(week); i >= 0 {
		return fieldError(fmt.Sprintf("%srules[%d]", field, i), problem)
	}

	staffID := repository.OptionalText(ch.StaffID)
	old, breaks, err := e.replacedRules(ctx, staffID, from)
	if err != nil {
		return err
	}
	if err := e.q.DeleteRulesStartingFrom(ctx, sqlcgen.DeleteRulesStartingFromParams{
		ProviderID: e.providerID, StaffID: staffID, FromDate: pgDate(from),
	}); err != nil {
		return err
	}
	if err := e.q.EndRulesAfter(ctx, sqlcgen.EndRulesAfterParams{
		ProviderID: e.providerID, StaffID: staffID, LastDate: pgDate(from.AddDays(-1)),
	}); err != nil {
		return err
	}
	for _, w := range week {
		r := availability.Rule{ID: id.New(id.ScheduleRule), Weekday: w.Weekday, StartMinute: w.StartMinute, EndMinute: w.EndMinute}
		if err := e.q.InsertScheduleRule(ctx, sqlcgen.InsertScheduleRuleParams{
			ID: r.ID, ProviderID: e.providerID, StaffID: staffID, EffectiveFrom: pgDate(from),
			Weekday:    int16(r.Weekday), // #nosec G115 -- 0 to 6
			StartLocal: pgClock(r.StartMinute), EndLocal: pgClock(r.EndMinute),
		}); err != nil {
			return err
		}
		if err := e.insertBreaks(ctx, ch.StaffID, r.ID, availability.CarryBreaks(r, old, breaks)); err != nil {
			return err
		}
	}
	return nil
}

// replacedRules returns the rules in effect in the first week from a date,
// with their breaks.
func (e *scheduleEdit) replacedRules(ctx context.Context, staffID pgtype.Text, from availability.Date) ([]availability.Rule, []availability.Break, error) {
	rows, err := e.q.ListRulesInEffectFrom(ctx, sqlcgen.ListRulesInEffectFromParams{
		ProviderID: e.providerID, StaffID: staffID, FromDate: pgDate(from),
	})
	if err != nil || !staffID.Valid { // opening hours have no breaks
		return nil, nil, err
	}
	var rules []availability.Rule
	var ids []string
	for _, r := range rows {
		first := from.AddDays((int(r.Weekday) - from.Weekday() + 7) % 7)
		if availability.DateOf(r.EffectiveFrom.Time).After(first) ||
			(r.EffectiveTo.Valid && availability.DateOf(r.EffectiveTo.Time).Before(first)) {
			continue
		}
		rules = append(rules, availability.Rule{ID: r.ID, Weekday: int(r.Weekday)})
		ids = append(ids, r.ID)
	}
	if len(ids) == 0 {
		return nil, nil, nil
	}
	list, err := e.q.ListScheduleBreaks(ctx, sqlcgen.ListScheduleBreaksParams{ProviderID: e.providerID, RuleIds: ids})
	if err != nil {
		return nil, nil, err
	}
	breaks := make([]availability.Break, len(list))
	for i, b := range list {
		breaks[i] = availability.Break{RuleID: b.RuleID, StartMinute: minuteOf(b.StartLocal), EndMinute: minuteOf(b.EndLocal)}
	}
	return rules, breaks, nil
}

func (e *scheduleEdit) insertBreaks(ctx context.Context, staffID, ruleID string, breaks []availability.Break) error {
	for _, b := range breaks {
		if err := e.q.InsertScheduleBreak(ctx, sqlcgen.InsertScheduleBreakParams{
			ID: id.New(id.ScheduleBreak), ProviderID: e.providerID, StaffID: staffID, RuleID: ruleID,
			StartLocal: pgClock(b.StartMinute), EndLocal: pgClock(b.EndMinute),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (e *scheduleEdit) setBreaks(ctx context.Context, field string, ch ScheduleChange) error {
	row, err := e.q.GetStaffRule(ctx, sqlcgen.GetStaffRuleParams{ID: ch.RuleID, ProviderID: e.providerID, StaffID: ch.StaffID})
	if isNotFound(err) {
		return fieldError(field+"rule_id", "is not a working interval of this staff member")
	}
	if err != nil {
		return err
	}
	if len(ch.Breaks) > maxBreaksPerRule {
		return fieldError(field+"breaks", fmt.Sprintf("must hold at most %d breaks", maxBreaksPerRule))
	}
	breaks := make([]availability.Break, len(ch.Breaks))
	for i, b := range ch.Breaks {
		start, ok1 := parseClock(b.StartLocal)
		end, ok2 := parseClock(b.EndLocal)
		if !ok1 || !ok2 {
			return fieldError(fmt.Sprintf("%sbreaks[%d]", field, i), "must have times like 12:00")
		}
		breaks[i] = availability.Break{RuleID: ch.RuleID, StartMinute: start, EndMinute: end}
	}
	rule := availability.Rule{ID: ch.RuleID, StartMinute: minuteOf(row.StartLocal), EndMinute: minuteOf(row.EndLocal)}
	if i, problem := availability.CheckBreaks(rule, breaks); i >= 0 {
		return fieldError(fmt.Sprintf("%sbreaks[%d]", field, i), problem)
	}
	if err := e.q.DeleteRuleBreaks(ctx, sqlcgen.DeleteRuleBreaksParams{ProviderID: e.providerID, RuleID: ch.RuleID}); err != nil {
		return err
	}
	return e.insertBreaks(ctx, ch.StaffID, ch.RuleID, breaks)
}

// localInstant reads a local date and time like 2026-06-01T09:00.
func (e *scheduleEdit) localInstant(field, s string) (time.Time, error) {
	t, err := time.Parse("2006-01-02T15:04", s)
	if err != nil {
		return t, fieldError(field, "must be a local date and time like 2026-06-01T09:00")
	}
	at, _ := availability.LocalTime(availability.DateOf(t), t.Hour()*60+t.Minute(), e.loc)
	return at, nil
}

func (e *scheduleEdit) addTimeOff(ctx context.Context, field string, ch ScheduleChange) error {
	if !slices.Contains([]string{"day_off", "leave", kindManualBlock}, ch.Kind) {
		return fieldError(field+"kind", "must be day_off, leave or manual_block")
	}
	start, err := e.localInstant(field+"local_start", ch.LocalStart)
	if err != nil {
		return err
	}
	end, err := e.localInstant(field+"local_end", ch.LocalEnd)
	if err != nil {
		return err
	}
	reason := strings.TrimSpace(ch.Reason)
	switch {
	case !end.After(start):
		return fieldError(field+"local_end", "must be after the start")
	case !end.After(e.now):
		return fieldError(field+"local_end", "must be in the future")
	case end.Sub(start) > maxTimeOffDays*24*time.Hour:
		return fieldError(field+"local_end", fmt.Sprintf("must be within %d days of the start", maxTimeOffDays))
	case utf8.RuneCountInString(reason) > maxTimeOffReason:
		return fieldError(field+"reason", fmt.Sprintf("must be at most %d characters", maxTimeOffReason))
	}
	return e.q.InsertTimeOff(ctx, sqlcgen.InsertTimeOffParams{
		ID: id.New(id.TimeOff), ProviderID: e.providerID, StaffID: repository.OptionalText(ch.StaffID), Kind: ch.Kind,
		StartAt: repository.Timestamptz(start), EndAt: repository.Timestamptz(end),
		Reason: repository.OptionalText(reason), CreatedByUserID: e.by.UserID, Now: repository.Timestamptz(e.now),
	})
}

func (e *scheduleEdit) endTimeOff(ctx context.Context, field string, ch ScheduleChange) error {
	row, err := e.q.GetTimeOff(ctx, sqlcgen.GetTimeOffParams{ID: ch.TimeOffID, ProviderID: e.providerID})
	if err != nil {
		return notFoundOr(err)
	}
	if row.Kind == "holiday" {
		return fieldError(field+"time_off_id", "is a public holiday")
	}
	_, err = e.q.RemoveTimeOff(ctx, sqlcgen.RemoveTimeOffParams{
		ID: ch.TimeOffID, ProviderID: e.providerID, Now: repository.Timestamptz(e.now),
	})
	return err
}

func (e *scheduleEdit) setEligibility(ctx context.Context, field string, ch ScheduleChange) error {
	live, err := e.q.ListLiveServiceIDs(ctx, e.providerID)
	if err != nil {
		return err
	}
	want := sortedUnique(ch.ServiceIDs)
	for _, sid := range want {
		if _, ok := slices.BinarySearch(live, sid); !ok {
			return fieldError(field+"service_ids", "must be services of this business")
		}
	}
	if err := e.q.DeleteStaffServicesForStaff(ctx, sqlcgen.DeleteStaffServicesForStaffParams{
		ProviderID: e.providerID, StaffID: ch.StaffID,
	}); err != nil {
		return err
	}
	for _, sid := range want {
		if err := e.q.InsertStaffService(ctx, sqlcgen.InsertStaffServiceParams{
			ID: repository.MustUUIDBytes(id.NewUUIDBytes()), ProviderID: e.providerID, StaffID: ch.StaffID, ServiceID: sid,
			Now: repository.Timestamptz(e.now),
		}); err != nil {
			return err
		}
	}
	return nil
}

// removeStaff takes a calendar away (S13-T05). Its member of the staff role
// loses access; an owner who served customers stays an owner.
func (e *scheduleEdit) removeStaff(ctx context.Context, staffID string) error {
	now := repository.Timestamptz(e.now)
	if _, err := e.q.EndStaffMemberships(ctx, sqlcgen.EndStaffMembershipsParams{ProviderID: e.providerID, StaffID: staffID, Now: now}); err != nil {
		return err
	}
	if err := e.q.UnlinkStaffMemberships(ctx, sqlcgen.UnlinkStaffMembershipsParams{ProviderID: e.providerID, StaffID: staffID}); err != nil {
		return err
	}
	return e.q.RemoveStaff(ctx, sqlcgen.RemoveStaffParams{ID: staffID, ProviderID: e.providerID, Now: now})
}

// calendarState is what decides whether bookings stand: who works when, and
// who does what.
type calendarState struct {
	staff     []sqlcgen.ListEligibilityRow // live calendars by ID
	bookings  []sqlcgen.ListBookingsAheadRow
	calendars map[string]availability.Calendar
}

func (st *calendarState) find(staffID string) (sqlcgen.ListEligibilityRow, bool) {
	i, ok := slices.BinarySearchFunc(st.staff, staffID, func(r sqlcgen.ListEligibilityRow, id string) int {
		return strings.Compare(r.StaffID, id)
	})
	if !ok {
		return sqlcgen.ListEligibilityRow{}, false
	}
	return st.staff[i], true
}

func (e *scheduleEdit) read(ctx context.Context) (calendarState, error) {
	var st calendarState
	var err error
	if st.staff, err = e.q.ListEligibility(ctx, e.providerID); err != nil {
		return st, err
	}
	ids := make([]string, len(st.staff))
	for i, r := range st.staff {
		ids[i] = r.StaffID
	}
	if st.bookings, err = e.q.ListBookingsAhead(ctx, sqlcgen.ListBookingsAheadParams{
		ProviderID: e.providerID, StaffIds: unionSorted(ids, e.staffIDs), Now: repository.Timestamptz(e.now),
	}); err != nil || len(st.bookings) == 0 {
		return st, err
	}
	first, last := st.bookings[0].BlockedStart.Time, st.bookings[0].BlockedEnd.Time
	for _, b := range st.bookings {
		if b.BlockedStart.Time.Before(first) {
			first = b.BlockedStart.Time
		}
		if b.BlockedEnd.Time.After(last) {
			last = b.BlockedEnd.Time
		}
	}
	st.calendars, err = loadCalendars(ctx, e.q, e.providerID, e.loc, ids,
		availability.DateOf(first.In(e.loc)).AddDays(-1), availability.DateOf(last.In(e.loc)))
	return st, err
}

func blockedRange(b sqlcgen.ListBookingsAheadRow) availability.Range {
	return availability.Range{Start: b.BlockedStart.Time, End: b.BlockedEnd.Time}
}

// affected compares the calendars before and after the changes.
func (e *scheduleEdit) affected(before, after calendarState) ([]AffectedBooking, error) {
	out := []AffectedBooking{}
	for _, b := range after.bookings {
		if _, ok := slices.BinarySearch(e.staffIDs, b.StaffID); !ok {
			continue
		}
		reason := lostReason(before, after, b)
		if reason == "" {
			continue
		}
		a, err := e.describe(after, b, reason)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

// doesAll reports whether someone who does these services can take the booking.
func doesAll(services []string, b sqlcgen.ListBookingsAheadRow) bool {
	return !slices.ContainsFunc(visitServices(b.ServiceID, b.AddedServiceIds), func(sid string) bool { return !slices.Contains(services, sid) })
}

func lostReason(before, after calendarState, b sqlcgen.ListBookingsAheadRow) string {
	was, _ := before.find(b.StaffID)
	is, live := after.find(b.StaffID)
	blocked := blockedRange(b)
	switch {
	case !live:
		return ReasonStaffRemoved
	case doesAll(was.ServiceIds, b) && !doesAll(is.ServiceIds, b):
		return ReasonNotEligible
	case !availability.Loses(before.calendars[b.StaffID], after.calendars[b.StaffID], blocked):
		return ""
	case slices.ContainsFunc(after.calendars[b.StaffID].TimeOff, blocked.Overlaps):
		return ReasonTimeOff
	}
	return ReasonOutsideHours
}

func (e *scheduleEdit) describe(after calendarState, b sqlcgen.ListBookingsAheadRow, reason string) (AffectedBooking, error) {
	var snap booking.Snapshot
	if err := json.Unmarshal(b.Snapshot, &snap); err != nil {
		return AffectedBooking{}, fmt.Errorf("decode snapshot of %s: %w", b.ID, err)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(b.AttendeeName), " ")
	a := AffectedBooking{
		BookingID: b.ID, Version: int(b.Version), Status: b.Status, StaffID: b.StaffID, ServiceID: b.ServiceID, AddedServiceIDs: b.AddedServiceIds,
		Appointment:       RangeView{Start: b.StartAt.Time.UTC(), End: b.EndAt.Time.UTC()},
		AttendeeFirstName: first, ServiceName: snap.ServiceName, Reason: reason,
		Movable:               b.Status == string(booking.Confirmed) && b.StartAt.Time.After(e.now),
		ReplacementCandidates: []ReplacementView{},
	}
	if !a.Movable {
		return a, nil
	}
	blocked := blockedRange(b)
	for _, r := range after.staff {
		busy := func(o sqlcgen.ListBookingsAheadRow) bool {
			return o.StaffID == r.StaffID && blockedRange(o).Overlaps(blocked)
		}
		if r.StaffID != b.StaffID && doesAll(r.ServiceIds, b) &&
			availability.Covers(after.calendars[r.StaffID], blocked) && !slices.ContainsFunc(after.bookings, busy) {
			a.ReplacementCandidates = append(a.ReplacementCandidates, ReplacementView{StaffID: r.StaffID, DisplayName: r.DisplayName})
		}
	}
	return a, nil
}

// previewHash ties a commit to the bookings the owner saw: SHA-256 over their
// sorted IDs and versions.
func previewHash(affected []AffectedBooking) string {
	lines := make([]string, len(affected))
	for i, a := range affected {
		lines[i] = fmt.Sprintf("%s:%d\n", a.BookingID, a.Version)
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "")))
	return hex.EncodeToString(sum[:])
}

// finishChange counts the change on every calendar it touched and tells whoever
// caches their time.
func (s *BookingService) finishChange(ctx context.Context, e *scheduleEdit) error {
	now := repository.Timestamptz(e.now)
	if e.wide {
		if err := e.q.BumpProviderScheduleVersion(ctx, sqlcgen.BumpProviderScheduleVersionParams{ProviderID: e.providerID, Now: now}); err != nil {
			return err
		}
	}
	rows, err := e.q.BumpStaffScheduleVersions(ctx, sqlcgen.BumpStaffScheduleVersionsParams{ProviderID: e.providerID, Ids: e.staffIDs, Now: now})
	if err != nil {
		return err
	}
	e.versions = make(map[string]int64, len(rows))
	for _, r := range rows {
		e.versions[r.ID] = r.ScheduleVersion
	}
	return emitAvailabilityChanged(ctx, e.tx, s.d.Outbox, e.providerID, e.staffIDs, nil)
}
