package usecase

import (
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/availability"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// RescheduleTimesQuery asks for the times a booking could move to.
type RescheduleTimesQuery struct {
	StaffID  string // empty: anyone who does the service
	FromDate string
	Days     int // 0: the default of 7
}

// RescheduleTimes returns the times the customer's own booking could move to.
func (s *BookingService) RescheduleTimes(ctx context.Context, customerID, bookingID string, q RescheduleTimesQuery) (AvailabilityView, error) {
	var b lockedBooking
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, tx *sqlcgen.Queries) (err error) {
		b, err = s.lockOwnBooking(ctx, tx, customerID, bookingID, s.d.Clock.Now())
		return err
	})
	if err != nil {
		return AvailabilityView{}, err
	}
	return s.rescheduleTimes(ctx, customerID, b, q)
}

// ManagedRescheduleTimes is RescheduleTimes for the holder of a manage link,
// who asks for the current staff member or for anyone.
func (s *BookingService) ManagedRescheduleTimes(ctx context.Context, l ManageLink, anyStaff bool, q RescheduleTimesQuery) (AvailabilityView, error) {
	var b lockedBooking
	err := s.withLink(ctx, l, func(ctx context.Context, tx *sqlcgen.Queries) (err error) {
		b, err = lockBooking(ctx, tx, l.ref.BookingID, s.d.Clock.Now())
		return err
	})
	if err != nil {
		return AvailabilityView{}, err
	}
	q.StaffID = ""
	if !anyStaff {
		q.StaffID = b.StaffID
	}
	return s.rescheduleTimes(ctx, string(booking.ActorManageLink), b, q)
}

// rescheduleTimes offers what a reschedule accepts (planMove and moveTo). It
// differs from the availability of a new booking: lengths come from what was
// booked, the booking's own time is free, a confirmed booking needs no second
// approval, and neither a removed service or option nor a suspension of the
// business stands in the way. Nothing here is cached.
func (s *BookingService) rescheduleTimes(ctx context.Context, scopeUserID string, b lockedBooking, q RescheduleTimesQuery) (AvailabilityView, error) {
	from, days, err := availabilityRange(q.FromDate, q.Days)
	if err != nil {
		return AvailabilityView{}, err
	}
	now := s.d.Clock.Now()
	if !booking.CanReschedule(b.status, booking.ActorCustomer, b.StartAt.Time, now) {
		return AvailabilityView{}, errs.New(errs.InvalidTransition)
	}
	var out AvailabilityView
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: scopeUserID, ProviderID: b.ProviderID}
	err = s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		queries := repository.Queries(tx)
		prov, err := queries.GetBookingProvider(ctx, b.ProviderID)
		if err != nil {
			return notFoundOr(err)
		}
		loc, err := loadZone(prov.TimeZone)
		if err != nil {
			return err
		}
		staffIDs, err := rescheduleStaff(ctx, queries, b, q.StaffID)
		if err != nil {
			return err
		}
		target := bookingTarget{providerID: b.ProviderID, loc: loc, svc: b.bookedService()}
		perStaff, err := slotsWithout(ctx, tx, target, staffIDs, from, days, now, b)
		if err != nil {
			return err
		}
		out = combineSlots(loc, from, days, staffIDs, perStaff, availability.Window{
			Now: now, MinNotice: minutesDuration(prov.MinNoticeMinutes), MaxAdvance: time.Duration(prov.MaxAdvanceDays) * 24 * time.Hour,
		})
		return nil
	})
	return out, err
}

// bookedService is the length of the booking as it was made.
func (b *lockedBooking) bookedService() availability.Service {
	return availability.Service{
		DurationMinutes: b.snap.DurationMinutes, BufferBeforeMinutes: b.snap.BufferBeforeMinutes, BufferAfterMinutes: b.snap.BufferAfterMinutes,
	}
}

// services lists everything the booking is for.
func (b *lockedBooking) services() []string { return visitServices(b.ServiceID, b.AddedServiceIds) }

// rescheduleStaff lists who could take the booking. The current staff member
// keeps it even when they no longer do the service.
func rescheduleStaff(ctx context.Context, q *sqlcgen.Queries, b lockedBooking, staffID string) ([]string, error) {
	ids, err := q.ListEligibleLiveStaff(ctx, sqlcgen.ListEligibleLiveStaffParams{ProviderID: b.ProviderID, ServiceIds: b.services()})
	if err != nil {
		return nil, err
	}
	if !slices.Contains(ids, b.StaffID) {
		_, err := q.GetStaffInProvider(ctx, sqlcgen.GetStaffInProviderParams{ID: b.StaffID, ProviderID: b.ProviderID})
		switch {
		case err == nil:
			ids = append(ids, b.StaffID)
			slices.Sort(ids)
		case !isNotFound(err):
			return nil, err
		}
	}
	switch {
	case staffID == "":
		return ids, nil
	case slices.Contains(ids, staffID):
		return []string{staffID}, nil
	case staffID == b.StaffID: // has left the business
		return nil, nil
	}
	return nil, fieldError("staff_id", "does not offer this service")
}

// slotsWithout computes slots as if booking b did not exist, leaving out the
// one it already has.
func slotsWithout(ctx context.Context, tx pgx.Tx, t bookingTarget, staffIDs []string, from availability.Date, days int, now time.Time, b lockedBooking) (map[string][]availability.Day, error) {
	own := t.svc.StaffBlocked(b.StartAt.Time)
	out, err := computeSlots(ctx, tx, t, staffIDs, from, days, now, func(sid string, r availability.Range) bool {
		// Blocked ranges of one staff member never overlap, so this is b.
		return sid == b.StaffID && r.Start.Equal(own.Start)
	})
	if err != nil {
		return nil, err
	}
	for i := range out[b.StaffID] {
		d := &out[b.StaffID][i]
		d.Slots = slices.DeleteFunc(d.Slots, func(sl availability.Slot) bool { return sl.Start.Equal(b.StartAt.Time) })
	}
	return out, nil
}
