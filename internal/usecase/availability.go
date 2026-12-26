package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/availcache"
	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Availability limits (TSP §4.5).
const (
	DefaultAvailabilityDays = 7
	MaxAvailabilityDays     = 14
	maxOptionIDs            = 20
)

// AvailabilityCache is implemented by *availcache.Cache.
type AvailabilityCache interface {
	Versions(ctx context.Context, staffIDs []string) (map[string]int64, error)
	GetMany(ctx context.Context, keys []string) (map[string][]byte, error)
	SetMany(ctx context.Context, entries map[string][]byte) error
	Key(staffID string, version int64, serviceID, optionsHash, localDate string) string
}

// AvailabilityDeps holds the dependencies of AvailabilityService.
type AvailabilityDeps struct {
	DB     *repository.DB
	Clock  clock.Clock
	Logger *slog.Logger
	// Cache is optional; without it every request reads PostgreSQL.
	Cache AvailabilityCache
	// Scope is the RLS scope of reads: public for the API, worker for jobs.
	Scope repository.ScopeKind
}

// AvailabilityService computes slots (TSP §4.5, §5.3), public holidays and
// next open slots.
type AvailabilityService struct {
	d AvailabilityDeps
}

// NewAvailabilityService constructs an AvailabilityService.
func NewAvailabilityService(d AvailabilityDeps) *AvailabilityService {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	if d.Scope == "" {
		d.Scope = repository.ScopePublic
	}
	return &AvailabilityService{d: d}
}

// AvailabilityQuery is the GET availability query.
type AvailabilityQuery struct {
	ProviderID string
	ServiceID  string
	// AddedServiceIDs are done in the same visit by the same staff member.
	AddedServiceIDs []string
	OptionIDs       []string
	StaffID         string // empty: any eligible staff
	FromDate        string
	Days            int // 0: the default of 7
}

// SlotView is one offered start with the staff free for it.
type SlotView struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	StaffIDs []string  `json:"staff_ids"`
}

// AvailabilityDayView is one local date.
type AvailabilityDayView struct {
	LocalDate string     `json:"local_date"`
	Slots     []SlotView `json:"slots"`
}

// AvailabilityView is the availability response.
type AvailabilityView struct {
	TimeZone string                `json:"time_zone"`
	Days     []AvailabilityDayView `json:"days"`
}

// bookingTarget is what availability needs to know about a provider and service.
type bookingTarget struct {
	providerID  string
	loc         *time.Location
	svc         availability.Service
	serviceID   string // of all services, as the cache names them
	optionsHash string
	staffIDs    []string // eligible staff to compute, ascending
	window      func(now time.Time) availability.Window
	bookable    bool
}

// GetAvailability returns slots for days local dates from FromDate. Slots come
// from Redis when present and from PostgreSQL otherwise; notice, advance and
// approval cutoff are applied on every request because they move with the
// clock.
func (s *AvailabilityService) GetAvailability(ctx context.Context, q AvailabilityQuery) (AvailabilityView, error) {
	from, days, err := availabilityRange(q.FromDate, q.Days)
	if err != nil {
		return AvailabilityView{}, err
	}
	optionIDs := slices.Clone(q.OptionIDs)
	slices.Sort(optionIDs)
	optionIDs = slices.Compact(optionIDs)
	if len(optionIDs) > maxOptionIDs {
		return AvailabilityView{}, fieldError("option_ids", fmt.Sprintf("must list at most %d options", maxOptionIDs))
	}
	if q.ProviderID == "" || q.ServiceID == "" {
		return AvailabilityView{}, errs.New(errs.NotFound)
	}
	services := visitServices(q.ServiceID, q.AddedServiceIDs)
	if err := checkServiceCount(services); err != nil {
		return AvailabilityView{}, err
	}

	var target bookingTarget
	err = s.d.DB.InTx(ctx, repository.Scope{Kind: s.d.Scope}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		target, err = loadBookingTarget(ctx, repository.Queries(tx), q.ProviderID, services, optionIDs, q.StaffID)
		return err
	})
	if err != nil {
		return AvailabilityView{}, err
	}
	if !target.bookable || len(target.staffIDs) == 0 {
		return combineSlots(target.loc, from, days, nil, nil, availability.Window{}), nil
	}
	perStaff, err := s.staffSlots(ctx, target, from, days)
	if err != nil {
		return AvailabilityView{}, err
	}
	return combineSlots(target.loc, from, days, target.staffIDs, perStaff, target.window(s.d.Clock.Now())), nil
}

// availabilityRange checks the dates of a query for free times.
func availabilityRange(fromDate string, days int) (availability.Date, int, error) {
	if days == 0 {
		days = DefaultAvailabilityDays
	}
	if days < 1 || days > MaxAvailabilityDays {
		return availability.Date{}, 0, fieldError("days", fmt.Sprintf("must be between 1 and %d", MaxAvailabilityDays))
	}
	from, err := availability.ParseDate(fromDate)
	if err != nil {
		return availability.Date{}, 0, fieldError("from_date", "must be a date like 2026-06-01")
	}
	return from, days, nil
}

// combineSlots merges the slots of each staff member that pass w into one list
// per local date.
func combineSlots(loc *time.Location, from availability.Date, days int, staffIDs []string, perStaff map[string][]availability.Day, w availability.Window) AvailabilityView {
	out := AvailabilityView{TimeZone: loc.String(), Days: make([]AvailabilityDayView, days)}
	for i := range out.Days {
		out.Days[i] = AvailabilityDayView{LocalDate: from.AddDays(i).String(), Slots: []SlotView{}}
		filtered := make(map[string][]availability.Slot, len(perStaff))
		for sid, dayList := range perStaff {
			filtered[sid] = w.Filter(dayList[i].Slots)
		}
		for _, o := range availability.Combine(staffIDs, filtered) {
			out.Days[i].Slots = append(out.Days[i].Slots, SlotView{Start: o.Start.UTC(), End: o.End.UTC(), StaffIDs: o.StaffIDs})
		}
	}
	return out
}

// staffSlots returns each staff member's unfiltered slots per day, from the
// cache where possible. A cache error means PostgreSQL for everything.
func (s *AvailabilityService) staffSlots(ctx context.Context, t bookingTarget, from availability.Date, days int) (map[string][]availability.Day, error) {
	out := make(map[string][]availability.Day, len(t.staffIDs))
	if s.d.Cache == nil {
		return s.computeFromDB(ctx, t, t.staffIDs, from, days)
	}

	keys := map[string][]string{} // staff -> keys per day
	var all []string
	versions, err := s.d.Cache.Versions(ctx, t.staffIDs)
	var hits map[string][]byte
	if err == nil {
		for _, sid := range t.staffIDs {
			ks := make([]string, days)
			for i := range days {
				ks[i] = s.d.Cache.Key(sid, versions[sid], t.serviceID, t.optionsHash, from.AddDays(i).String())
			}
			keys[sid] = ks
			all = append(all, ks...)
		}
		hits, err = s.d.Cache.GetMany(ctx, all)
	}
	if err != nil {
		s.d.Logger.WarnContext(ctx, "availability cache unavailable, reading postgresql", "error", err)
		return s.computeFromDB(ctx, t, t.staffIDs, from, days)
	}

	var missing []string
	for _, sid := range t.staffIDs {
		dayList := make([]availability.Day, days)
		complete := true
		for i, k := range keys[sid] {
			raw, ok := hits[k]
			if !ok {
				complete = false
				break
			}
			slots, err := decodeSlots(raw)
			if err != nil {
				complete = false
				break
			}
			dayList[i] = availability.Day{Date: from.AddDays(i), Slots: slots}
		}
		if complete {
			out[sid] = dayList
			continue
		}
		missing = append(missing, sid)
	}
	if len(missing) == 0 {
		return out, nil
	}

	computed, err := s.computeFromDB(ctx, t, missing, from, days)
	if err != nil {
		return nil, err
	}
	entries := map[string][]byte{}
	for _, sid := range missing {
		out[sid] = computed[sid]
		for i, d := range computed[sid] {
			entries[keys[sid][i]] = encodeSlots(d.Slots)
		}
	}
	if err := s.d.Cache.SetMany(ctx, entries); err != nil {
		s.d.Logger.WarnContext(ctx, "availability cache not written", "error", err)
	}
	return out, nil
}

func (s *AvailabilityService) computeFromDB(ctx context.Context, t bookingTarget, staffIDs []string, from availability.Date, days int) (map[string][]availability.Day, error) {
	var out map[string][]availability.Day
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: s.d.Scope}, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		out, err = computeSlots(ctx, tx, t, staffIDs, from, days, s.d.Clock.Now(), nil)
		return err
	})
	return out, err
}

// cachedSlot is the cache encoding of a slot: Unix seconds.
type cachedSlot [2]int64

func encodeSlots(slots []availability.Slot) []byte {
	out := make([]cachedSlot, len(slots))
	for i, s := range slots {
		out[i] = cachedSlot{s.Start.Unix(), s.End.Unix()}
	}
	raw, _ := json.Marshal(out) // a slice of int pairs always encodes
	return raw
}

func decodeSlots(raw []byte) ([]availability.Slot, error) {
	var in []cachedSlot
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("decode cached slots: %w", err)
	}
	out := make([]availability.Slot, len(in))
	for i, s := range in {
		out[i] = availability.Slot{Start: time.Unix(s[0], 0).UTC(), End: time.Unix(s[1], 0).UTC()}
	}
	return out, nil
}

// loadBookingTarget reads the provider, the services of one visit, their
// options and the staff who do them all.
// An unknown or unverified provider, service or staff member is 404; an
// option of another service and staff who cannot do the service are 400.
func loadBookingTarget(ctx context.Context, q *sqlcgen.Queries, providerID string, serviceIDs, optionIDs []string, staffID string) (bookingTarget, error) {
	prov, err := q.GetAvailabilityProvider(ctx, providerID)
	if err != nil {
		if isNotFound(err) {
			return bookingTarget{}, errs.New(errs.NotFound)
		}
		return bookingTarget{}, err
	}
	loc, err := loadZone(prov.TimeZone)
	if err != nil {
		return bookingTarget{}, err
	}
	rows := make([]sqlcgen.GetBookingServiceRow, len(serviceIDs))
	for i, sid := range serviceIDs {
		if rows[i], err = q.GetBookingService(ctx, sqlcgen.GetBookingServiceParams{ID: sid, ProviderID: providerID}); err != nil {
			return bookingTarget{}, notFoundOr(err)
		}
	}
	svc, err := combineServices(rows, prov.DefaultPolicyVersionID)
	if err != nil {
		return bookingTarget{}, err
	}
	opts, err := q.ListServiceOptionMinutes(ctx, sqlcgen.ListServiceOptionMinutesParams{ProviderID: providerID, ServiceIds: serviceIDs})
	if err != nil {
		return bookingTarget{}, err
	}
	optionMinutes := 0
	for _, want := range optionIDs {
		i := slices.IndexFunc(opts, func(o sqlcgen.ListServiceOptionMinutesRow) bool { return o.ID == want })
		if i < 0 {
			return bookingTarget{}, fieldError("option_ids", "must be options of this service")
		}
		optionMinutes += int(opts[i].ExtraMinutes)
	}
	eligible, err := q.ListEligibleLiveStaff(ctx, sqlcgen.ListEligibleLiveStaffParams{ProviderID: providerID, ServiceIds: serviceIDs})
	if err != nil {
		return bookingTarget{}, err
	}
	staffIDs := eligible
	if staffID != "" {
		if _, err := q.GetStaffInProvider(ctx, sqlcgen.GetStaffInProviderParams{ID: staffID, ProviderID: providerID}); err != nil {
			if isNotFound(err) {
				return bookingTarget{}, errs.New(errs.NotFound)
			}
			return bookingTarget{}, err
		}
		if !slices.Contains(eligible, staffID) {
			return bookingTarget{}, fieldError("staff_id", "does not offer this service")
		}
		staffIDs = []string{staffID}
	}

	policyID := prov.DefaultPolicyVersionID
	if svc.PolicyVersionID.Valid {
		policyID = svc.PolicyVersionID
	}
	var pol *provider.Policy
	if policyID.Valid {
		depositType, err := q.GetPolicyDepositType(ctx, sqlcgen.GetPolicyDepositTypeParams{ID: policyID.String, ProviderID: providerID})
		if err != nil {
			return bookingTarget{}, err
		}
		pol = &provider.Policy{DepositType: depositType}
	}
	reasons := provider.Bookability(provider.ServiceFacts{
		EligibleStaffCount:  len(eligible),
		EffectivePolicy:     pol,
		PaymentInstructions: prov.PaymentInstructions.Valid,
	})

	var hold time.Duration
	switch {
	case prov.BookingMode == provider.BookingModeApproval:
		hold = minutesDuration(prov.ResponseWindowMinutes)
	case pol != nil && pol.HasDeposit():
		hold = minutesDuration(prov.DepositWindowMinutes)
	}
	return bookingTarget{
		providerID: providerID,
		loc:        loc,
		serviceID:  strings.Join(serviceIDs, "+"),
		svc: availability.Service{
			DurationMinutes:     int(svc.DurationMinutes),
			OptionMinutes:       optionMinutes,
			BufferBeforeMinutes: int(svc.BufferBeforeMinutes),
			BufferAfterMinutes:  int(svc.BufferAfterMinutes),
		},
		optionsHash: availcache.OptionsHash(optionIDs),
		staffIDs:    staffIDs,
		bookable:    len(reasons) == 0,
		window: func(now time.Time) availability.Window {
			return availability.Window{
				Now:            now,
				MinNotice:      minutesDuration(prov.MinNoticeMinutes),
				MaxAdvance:     time.Duration(prov.MaxAdvanceDays) * 24 * time.Hour,
				Hold:           hold,
				ApprovalCutoff: minutesDuration(prov.ApprovalCutoffMinutes),
			}
		},
	}, nil
}

// computeSlots loads schedules and active bookings for staffIDs and returns
// their unfiltered slots. ignore names bookings that do not count as busy.
func computeSlots(ctx context.Context, tx pgx.Tx, t bookingTarget, staffIDs []string, from availability.Date, days int, now time.Time, ignore func(staffID string, r availability.Range) bool) (map[string][]availability.Day, error) {
	first, last := from.AddDays(-1), from.AddDays(days)
	cals, err := loadCalendars(ctx, repository.Queries(tx), t.providerID, t.loc, staffIDs, first, last)
	if err != nil {
		return nil, err
	}
	busy, err := activeBookingRanges(ctx, tx, t.providerID, staffIDs,
		localMidnight(first, t.loc), localMidnight(last.AddDays(2), t.loc), now)
	if err != nil {
		return nil, err
	}
	out := make(map[string][]availability.Day, len(staffIDs))
	for _, sid := range staffIDs {
		cal := cals[sid]
		cal.Busy = busy[sid]
		if ignore != nil {
			cal.Busy = slices.DeleteFunc(cal.Busy, func(r availability.Range) bool { return ignore(sid, r) })
		}
		out[sid] = availability.Slots(cal, t.svc, from, days)
	}
	return out, nil
}

// loadCalendars builds each staff member's calendar for the local dates
// [first, last]: opening hours, rules, breaks and time off. Bookings are left
// out: a booking request relies on the exclusion constraint for those.
func loadCalendars(ctx context.Context, q *sqlcgen.Queries, providerID string, loc *time.Location, staffIDs []string, first, last availability.Date) (map[string]availability.Calendar, error) {
	rules, err := q.ListScheduleRules(ctx, sqlcgen.ListScheduleRulesParams{
		ProviderID: providerID, StaffIds: staffIDs, FromDate: pgDate(first), ToDate: pgDate(last),
	})
	if err != nil {
		return nil, err
	}
	ruleIDs := make([]string, 0, len(rules))
	for _, r := range rules {
		if r.StaffID.Valid {
			ruleIDs = append(ruleIDs, r.ID)
		}
	}
	breaks, err := q.ListScheduleBreaks(ctx, sqlcgen.ListScheduleBreaksParams{ProviderID: providerID, RuleIds: ruleIDs})
	if err != nil {
		return nil, err
	}
	rangeStart := localMidnight(first, loc)
	rangeEnd := localMidnight(last.AddDays(2), loc)
	timeOff, err := q.ListTimeOff(ctx, sqlcgen.ListTimeOffParams{
		ProviderID: providerID, StaffIds: staffIDs,
		RangeStart: repository.Timestamptz(rangeStart), RangeEnd: repository.Timestamptz(rangeEnd),
	})
	if err != nil {
		return nil, err
	}

	var opening []availability.Rule
	staffRules := map[string][]availability.Rule{}
	for _, r := range rules {
		ar := ruleOf(r)
		if !r.StaffID.Valid {
			opening = append(opening, ar)
			continue
		}
		staffRules[r.StaffID.String] = append(staffRules[r.StaffID.String], ar)
	}
	staffBreaks := map[string][]availability.Break{}
	for _, b := range breaks {
		staffBreaks[b.StaffID] = append(staffBreaks[b.StaffID], availability.Break{
			RuleID: b.RuleID, StartMinute: minuteOf(b.StartLocal), EndMinute: minuteOf(b.EndLocal),
		})
	}
	out := make(map[string]availability.Calendar, len(staffIDs))
	for _, sid := range staffIDs {
		cal := availability.Calendar{
			Location: loc,
			Opening:  opening,
			Rules:    staffRules[sid],
			Breaks:   staffBreaks[sid],
		}
		for _, to := range timeOff {
			if !to.StaffID.Valid || to.StaffID.String == sid {
				cal.TimeOff = append(cal.TimeOff, availability.Range{Start: to.StartAt.Time, End: to.EndAt.Time})
			}
		}
		out[sid] = cal
	}
	return out, nil
}

// activeBookingRanges returns the staff blocked ranges of active bookings per
// staff member, leaving out pending bookings past expires_at (TSP §5.3).
func activeBookingRanges(ctx context.Context, tx pgx.Tx, providerID string, staffIDs []string, from, to, now time.Time) (map[string][]availability.Range, error) {
	rows, err := repository.ActiveBookingRanges(ctx, tx, providerID, staffIDs, from, to, now)
	if err != nil {
		return nil, err
	}
	out := map[string][]availability.Range{}
	for _, r := range rows {
		out[r.StaffID] = append(out[r.StaffID], availability.Range{Start: r.Start.UTC(), End: r.End.UTC()})
	}
	return out, nil
}

func ruleOf(r sqlcgen.ListScheduleRulesRow) availability.Rule {
	ar := availability.Rule{
		ID:            r.ID,
		Weekday:       int(r.Weekday),
		StartMinute:   minuteOf(r.StartLocal),
		EndMinute:     minuteOf(r.EndLocal),
		EffectiveFrom: availability.DateOf(r.EffectiveFrom.Time),
	}
	if r.EffectiveTo.Valid {
		to := availability.DateOf(r.EffectiveTo.Time)
		ar.EffectiveTo = &to
	}
	return ar
}

func minuteOf(t pgtype.Time) int { return int(t.Microseconds / int64(time.Minute/time.Microsecond)) }

func pgDate(d availability.Date) pgtype.Date { return pgtype.Date{Time: d.Time(), Valid: true} }

// localMidnight returns the first instant of local date d.
func localMidnight(d availability.Date, loc *time.Location) time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, loc).UTC()
}

var zones sync.Map // name -> *time.Location

// loadZone caches time.LoadLocation, which reads the zone database each call.
func loadZone(name string) (*time.Location, error) {
	if loc, ok := zones.Load(name); ok {
		return loc.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("load zone %s: %w", name, err)
	}
	zones.Store(name, loc)
	return loc, nil
}

func minutesDuration(m int32) time.Duration { return time.Duration(m) * time.Minute }

// PublicHolidayView is one public holiday.
type PublicHolidayView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	LocalDate string `json:"local_date"`
	Tentative bool   `json:"tentative"`
}

// ListPublicHolidays returns a Gregorian year's public holidays (TSP §4.13).
func (s *AvailabilityService) ListPublicHolidays(ctx context.Context, year int) ([]PublicHolidayView, error) {
	if year < 2000 || year > 2100 {
		return nil, fieldError("year", "must be between 2000 and 2100")
	}
	out := []PublicHolidayView{}
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: s.d.Scope}, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := repository.Queries(tx).ListPublicHolidays(ctx, sqlcgen.ListPublicHolidaysParams{
			FromDate: pgDate(availability.Date{Year: year, Month: time.January, Day: 1}),
			ToDate:   pgDate(availability.Date{Year: year, Month: time.December, Day: 31}),
		})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, PublicHolidayView{
				ID: r.ID, Name: r.Name, LocalDate: availability.DateOf(r.LocalDate.Time).String(), Tentative: r.Tentative,
			})
		}
		return nil
	})
	return out, err
}

// ParseIDs splits a comma-separated list of IDs.
func ParseIDs(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
