package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Schedule read range (TSP §4.13): from_date defaults to today in the
// provider's zone, to_date to 27 days later, and a range spans at most 92 days.
const (
	defaultScheduleDays = 28
	maxScheduleDays     = 92
)

// RuleView is the TSP §4.13 Rule.
type RuleView struct {
	ID            string  `json:"id"`
	Weekday       int     `json:"weekday"`
	StartLocal    string  `json:"start_local"`
	EndLocal      string  `json:"end_local"`
	EffectiveFrom string  `json:"effective_from"`
	EffectiveTo   *string `json:"effective_to"`
}

// BreakView is the TSP §4.13 Break.
type BreakView struct {
	ID         string `json:"id"`
	RuleID     string `json:"rule_id"`
	StartLocal string `json:"start_local"`
	EndLocal   string `json:"end_local"`
}

// RangeView is a half-open UTC range.
type RangeView struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

// TimeOffView is one time-off row. reason is shown to owners only.
type TimeOffView struct {
	ID        string    `json:"id"`
	StaffID   *string   `json:"staff_id"`
	Kind      string    `json:"kind"`
	During    RangeView `json:"during"`
	Reason    *string   `json:"reason"`
	HolidayID *string   `json:"holiday_id"`
}

// ScheduleView is the TSP §4.13 Schedule.
type ScheduleView struct {
	TimeZone string        `json:"time_zone"`
	FromDate string        `json:"from_date"`
	ToDate   string        `json:"to_date"`
	Rules    []RuleView    `json:"rules"`
	Breaks   []BreakView   `json:"breaks"`
	TimeOff  []TimeOffView `json:"time_off"`
}

// GetProviderSchedule returns opening hours and provider-wide time off,
// including holiday closures (any member).
func (s *ProviderService) GetProviderSchedule(ctx context.Context, c Caller, providerID string, fromDate, toDate string) (ScheduleView, error) {
	var out ScheduleView
	err := s.inProvider(ctx, c, providerID, AnyMember, func(ctx context.Context, tx pgx.Tx, m Member) error {
		var err error
		out, err = s.schedule(ctx, repository.Queries(tx), m, "", fromDate, toDate)
		return err
	})
	return out, err
}

// GetStaffSchedule returns one staff calendar's rules and breaks with its own
// and the provider-wide time off (owner, receptionist, or the staff member
// itself; anyone else gets 404).
func (s *ProviderService) GetStaffSchedule(ctx context.Context, c Caller, providerID, staffID string, fromDate, toDate string) (ScheduleView, error) {
	var out ScheduleView
	err := s.inProvider(ctx, c, providerID, AnyMember, func(ctx context.Context, tx pgx.Tx, m Member) error {
		if m.Role == provider.RoleStaff && m.StaffID != staffID {
			return errs.New(errs.NotFound)
		}
		q := repository.Queries(tx)
		if _, err := q.GetStaffInProvider(ctx, sqlcgen.GetStaffInProviderParams{ID: staffID, ProviderID: providerID}); err != nil {
			if isNotFound(err) {
				return errs.New(errs.NotFound)
			}
			return err
		}
		var err error
		out, err = s.schedule(ctx, q, m, staffID, fromDate, toDate)
		return err
	})
	return out, err
}

// schedule reads rules, breaks and time off for staffID, or the provider's
// opening hours when staffID is empty.
func (s *ProviderService) schedule(ctx context.Context, q *sqlcgen.Queries, m Member, staffID, fromDate, toDate string) (ScheduleView, error) {
	tz, err := q.GetProviderTimeZone(ctx, m.ProviderID)
	if err != nil {
		return ScheduleView{}, err
	}
	loc, err := loadZone(tz)
	if err != nil {
		return ScheduleView{}, err
	}
	from, to, err := scheduleRange(s.d.Clock.Now(), loc, fromDate, toDate)
	if err != nil {
		return ScheduleView{}, err
	}
	staffIDs := []string{}
	if staffID != "" {
		staffIDs = []string{staffID}
	}
	rules, err := q.ListScheduleRules(ctx, sqlcgen.ListScheduleRulesParams{
		ProviderID: m.ProviderID, StaffIds: staffIDs, FromDate: pgDate(from), ToDate: pgDate(to),
	})
	if err != nil {
		return ScheduleView{}, err
	}
	out := ScheduleView{
		TimeZone: tz, FromDate: from.String(), ToDate: to.String(),
		Rules: []RuleView{}, Breaks: []BreakView{}, TimeOff: []TimeOffView{},
	}
	var ruleIDs []string
	for _, r := range rules {
		// The staff schedule lists the calendar's own rules; opening hours
		// belong to the provider schedule.
		if r.StaffID.Valid != (staffID != "") {
			continue
		}
		ruleIDs = append(ruleIDs, r.ID)
		v := RuleView{
			ID: r.ID, Weekday: int(r.Weekday),
			StartLocal: clockString(minuteOf(r.StartLocal)), EndLocal: clockString(minuteOf(r.EndLocal)),
			EffectiveFrom: availability.DateOf(r.EffectiveFrom.Time).String(),
		}
		if r.EffectiveTo.Valid {
			s := availability.DateOf(r.EffectiveTo.Time).String()
			v.EffectiveTo = &s
		}
		out.Rules = append(out.Rules, v)
	}
	if len(ruleIDs) > 0 {
		breaks, err := q.ListScheduleBreaks(ctx, sqlcgen.ListScheduleBreaksParams{ProviderID: m.ProviderID, RuleIds: ruleIDs})
		if err != nil {
			return ScheduleView{}, err
		}
		for _, b := range breaks {
			out.Breaks = append(out.Breaks, BreakView{
				ID: b.ID, RuleID: b.RuleID,
				StartLocal: clockString(minuteOf(b.StartLocal)), EndLocal: clockString(minuteOf(b.EndLocal)),
			})
		}
	}
	timeOff, err := q.ListTimeOff(ctx, sqlcgen.ListTimeOffParams{
		ProviderID: m.ProviderID, StaffIds: staffIDs,
		RangeStart: repository.Timestamptz(localMidnight(from, loc)),
		RangeEnd:   repository.Timestamptz(localMidnight(to.AddDays(1), loc)),
	})
	if err != nil {
		return ScheduleView{}, err
	}
	for _, t := range timeOff {
		out.TimeOff = append(out.TimeOff, timeOffView(t, m))
	}
	return out, nil
}

func timeOffView(t sqlcgen.ListTimeOffRow, m Member) TimeOffView {
	v := TimeOffView{
		ID: t.ID, StaffID: ptrText(t.StaffID), Kind: t.Kind, HolidayID: ptrText(t.HolidayID),
		During: RangeView{Start: t.StartAt.Time.UTC(), End: t.EndAt.Time.UTC()},
	}
	if m.IsOwner() {
		v.Reason = ptrText(t.Reason)
	}
	return v
}

// scheduleRange applies the defaults and limits of a schedule read.
func scheduleRange(now time.Time, loc *time.Location, fromDate, toDate string) (availability.Date, availability.Date, error) {
	from := availability.Today(now, loc)
	if fromDate != "" {
		d, err := availability.ParseDate(fromDate)
		if err != nil {
			return from, from, fieldError("from_date", "must be a date like 2026-06-01")
		}
		from = d
	}
	to := from.AddDays(defaultScheduleDays - 1)
	if toDate != "" {
		d, err := availability.ParseDate(toDate)
		if err != nil {
			return from, to, fieldError("to_date", "must be a date like 2026-06-30")
		}
		to = d
	}
	if to.Before(from) {
		return from, to, fieldError("to_date", "must not be before from_date")
	}
	if from.DaysUntil(to) >= maxScheduleDays {
		return from, to, fieldError("to_date", fmt.Sprintf("must be within %d days of from_date", maxScheduleDays))
	}
	return from, to, nil
}

func clockString(minute int) string { return fmt.Sprintf("%02d:%02d", minute/60, minute%60) }
