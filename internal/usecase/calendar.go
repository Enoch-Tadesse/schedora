package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// maxCalendarDays bounds a calendar read (TSP §4.17).
const maxCalendarDays = 31

// CalendarAttendeeView is who a calendar booking is for. The phone is null for
// the staff role.
type CalendarAttendeeView struct {
	DisplayName   string  `json:"display_name"`
	PhoneE164     *string `json:"phone_e164"`
	PhoneVerified bool    `json:"phone_verified"`
}

// CalendarBookingView is the TSP §4.17 CalendarBooking.
type CalendarBookingView struct {
	ID            string               `json:"id"`
	Version       int                  `json:"version"`
	Status        booking.Status       `json:"status"`
	StaffID       string               `json:"staff_id"`
	Appointment   RangeView            `json:"appointment"`
	StaffBlocked  RangeView            `json:"staff_blocked"`
	ServiceName   string               `json:"service_name"`
	Attendee      CalendarAttendeeView `json:"attendee"`
	PaymentStatus string               `json:"payment_status"`
	OpenReport    bool                 `json:"open_report"`
	// ReminderUndelivered and CustomerUnreachable mean that the customer needs a
	// call.
	ReminderUndelivered bool    `json:"reminder_undelivered"`
	CustomerUnreachable bool    `json:"customer_unreachable"`
	CreatedByRole       string  `json:"created_by_role"`
	OverrideReason      *string `json:"override_reason"`
}

// StaffTimeView is one stretch of a staff member's working time.
type StaffTimeView struct {
	StaffID string    `json:"staff_id"`
	During  RangeView `json:"during"`
}

// CalendarView is the TSP §4.17 calendar.
type CalendarView struct {
	TimeZone string                `json:"time_zone"`
	Staff    []NamedView           `json:"staff"`
	Items    []CalendarBookingView `json:"items"`
	TimeOff  []TimeOffView         `json:"time_off"`
	// Working is when each staff member works: rules within opening hours
	// minus breaks and time off. Everything else is unavailable.
	Working     []StaffTimeView `json:"working"`
	GeneratedAt time.Time       `json:"generated_at"`
}

// Calendar returns the bookings and working time of the local dates from to
// to, inclusive (S07-T02). The staff role sees its own calendar only.
func (s *BookingService) Calendar(ctx context.Context, c Caller, providerID, fromDate, toDate, staffID string) (CalendarView, error) {
	now := s.d.Clock.Now()
	out := CalendarView{
		Staff: []NamedView{}, Items: []CalendarBookingView{}, TimeOff: []TimeOffView{}, Working: []StaffTimeView{},
		GeneratedAt: now.UTC(),
	}
	err := inProviderTx(ctx, s.d.DB, c, providerID, AnyMember, now, func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		if m.Role == provider.RoleStaff {
			if staffID != "" && staffID != m.StaffID {
				return errs.New(errs.NotFound)
			}
			staffID = m.StaffID
		}
		from, to, err := calendarRange(fromDate, toDate)
		if err != nil {
			return err
		}
		if out.TimeZone, err = q.GetProviderTimeZone(ctx, providerID); err != nil {
			return err
		}
		loc, err := loadZone(out.TimeZone)
		if err != nil {
			return err
		}
		days := from.DaysUntil(to) + 1
		rangeStart, rangeEnd := repository.Timestamptz(localMidnight(from, loc)), repository.Timestamptz(localMidnight(from.AddDays(days), loc))
		staff, err := q.ListCalendarStaff(ctx, sqlcgen.ListCalendarStaffParams{ProviderID: providerID, RangeStart: rangeStart, RangeEnd: rangeEnd})
		if err != nil {
			return err
		}
		var staffIDs []string
		for _, st := range staff {
			if staffID == "" || st.ID == staffID {
				out.Staff = append(out.Staff, NamedView{ID: st.ID, DisplayName: st.DisplayName})
				if !st.Removed {
					staffIDs = append(staffIDs, st.ID)
				}
			}
		}
		if staffID != "" && len(out.Staff) == 0 {
			return errs.New(errs.NotFound)
		}
		if err := out.addWorking(ctx, q, m, loc, staffIDs, from, days); err != nil {
			return err
		}
		return out.addBookings(ctx, q, m, sqlcgen.ListCalendarBookingsParams{
			ProviderID: providerID, StaffID: repository.OptionalText(staffID), Now: repository.Timestamptz(now),
			RangeStart: rangeStart, RangeEnd: rangeEnd,
		})
	})
	return out, err
}

func calendarRange(fromDate, toDate string) (from, to availability.Date, err error) {
	if from, err = availability.ParseDate(fromDate); err != nil {
		return from, to, fieldError("from", "must be a date like 2026-06-01")
	}
	if to, err = availability.ParseDate(toDate); err != nil {
		return from, to, fieldError("to", "must be a date like 2026-06-07")
	}
	if to.Before(from) {
		return from, to, fieldError("to", "must not be before from")
	}
	if from.DaysUntil(to) >= maxCalendarDays {
		return from, to, fieldError("to", fmt.Sprintf("must be within %d days of from", maxCalendarDays))
	}
	return from, to, nil
}

func (v *CalendarView) addWorking(ctx context.Context, q *sqlcgen.Queries, m Member, loc *time.Location, staffIDs []string, from availability.Date, days int) error {
	if staffIDs == nil {
		staffIDs = []string{}
	}
	cals, err := loadCalendars(ctx, q, m.ProviderID, loc, staffIDs, from.AddDays(-1), from.AddDays(days))
	if err != nil {
		return err
	}
	for _, sid := range staffIDs {
		for _, r := range availability.WorkingTime(cals[sid], from, days) {
			v.Working = append(v.Working, StaffTimeView{StaffID: sid, During: RangeView{Start: r.Start.UTC(), End: r.End.UTC()}})
		}
	}
	rows, err := q.ListTimeOff(ctx, sqlcgen.ListTimeOffParams{
		ProviderID: m.ProviderID, StaffIds: staffIDs,
		RangeStart: repository.Timestamptz(localMidnight(from, loc)),
		RangeEnd:   repository.Timestamptz(localMidnight(from.AddDays(days), loc)),
	})
	if err != nil {
		return err
	}
	for _, t := range rows {
		v.TimeOff = append(v.TimeOff, timeOffView(t, m))
	}
	return nil
}

func (v *CalendarView) addBookings(ctx context.Context, q *sqlcgen.Queries, m Member, params sqlcgen.ListCalendarBookingsParams) error {
	rows, err := q.ListCalendarBookings(ctx, params)
	if err != nil {
		return err
	}
	for _, r := range rows {
		var snap booking.Snapshot
		if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
			return fmt.Errorf("decode snapshot of %s: %w", r.ID, err)
		}
		item := CalendarBookingView{
			ID: r.ID, Version: int(r.Version), Status: booking.Status(r.Status), StaffID: r.StaffID,
			Appointment:   RangeView{Start: r.StartAt.Time.UTC(), End: r.EndAt.Time.UTC()},
			StaffBlocked:  RangeView{Start: r.BlockedStartAt.Time.UTC(), End: r.BlockedEndAt.Time.UTC()},
			ServiceName:   snap.ServiceName,
			Attendee:      CalendarAttendeeView{DisplayName: r.AttendeeName, PhoneVerified: r.PhoneVerified},
			PaymentStatus: r.PaymentStatus, CreatedByRole: r.CreatedByRole, OverrideReason: nonEmpty(r.OverrideReason.String),
			OpenReport: r.OpenReport, ReminderUndelivered: r.ReminderUndelivered, CustomerUnreachable: r.CustomerUnreachable,
		}
		if m.Role != provider.RoleStaff {
			item.Attendee.PhoneE164 = nonEmpty(r.PhoneE164.String)
		}
		v.Items = append(v.Items, item)
	}
	return nil
}

// ProviderBookingView is one booking as the business sees it (PRV-05).
type ProviderBookingView struct {
	Booking        BookingView          `json:"booking"`
	Attendee       CalendarAttendeeView `json:"attendee"`
	AttendeeKind   string               `json:"attendee_kind"`
	Claimable      bool                 `json:"claimable"`
	HasAccount     bool                 `json:"has_account"`
	CreatedByRole  string               `json:"created_by_role"`
	OverrideReason *string              `json:"override_reason"`
	// GraceMinutes is how long after the start a customer counts as late.
	GraceMinutes int                `json:"grace_minutes"`
	History      []HistoryEntryView `json:"history"`
}

// panelHistory is how many of the latest history entries the panel shows.
const panelHistory = 20

// ProviderBooking returns one booking of the business; the staff role reads
// only its own calendar's bookings and no phone numbers.
func (s *BookingService) ProviderBooking(ctx context.Context, c Caller, providerID, bookingID string) (ProviderBookingView, error) {
	var out ProviderBookingView
	err := inProviderTx(ctx, s.d.DB, c, providerID, AnyMember, s.d.Clock.Now(), func(ctx context.Context, tx pgx.Tx, m Member) error {
		q := repository.Queries(tx)
		extra, err := q.GetDeskBooking(ctx, sqlcgen.GetDeskBookingParams{ID: bookingID, ProviderID: providerID})
		if err != nil {
			return notFoundOr(err)
		}
		b, err := s.getBooking(ctx, q, bookingID)
		if err != nil {
			return err
		}
		out = ProviderBookingView{
			Booking: b, AttendeeKind: extra.Kind,
			Attendee:      CalendarAttendeeView{DisplayName: b.Attendee.DisplayName, PhoneVerified: extra.PhoneVerified},
			CreatedByRole: extra.CreatedByRole, OverrideReason: nonEmpty(extra.OverrideReason.String),
			GraceMinutes: int(extra.GraceMinutes), HasAccount: extra.HasAccount,
		}
		if m.Role != provider.RoleStaff {
			out.Attendee.PhoneE164 = nonEmpty(extra.PhoneE164.String)
			out.Claimable = extra.Claimable
		}
		rows, err := q.ListBookingHistory(ctx, sqlcgen.ListBookingHistoryParams{BookingID: bookingID, RowLimit: panelHistory})
		if err != nil {
			return err
		}
		out.History = make([]HistoryEntryView, len(rows))
		for i, r := range rows {
			out.History[i] = historyView(r, actorName(b, r.ActorRole))
		}
		return nil
	})
	return out, err
}
