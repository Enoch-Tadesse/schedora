package usecase

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// What happened at the appointment, recorded by any member of the business
// (TSP §4.17, §5.5, S10-T03). The staff role reaches its own bookings only.

// atAppointment is a locked confirmed booking whose outcome is being recorded.
type atAppointment struct {
	b     lockedBooking
	m     Member
	by    actorInfo
	now   time.Time
	times booking.Times
}

// openAppointment locks the booking and refuses it in this order: gone, ended,
// changed.
func (s *BookingService) openAppointment(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, to booking.Status, expectedVersion int) (atAppointment, error) {
	q := repository.Queries(tx)
	a := atAppointment{now: s.d.Clock.Now()}
	var err error
	if a.b, a.m, err = s.memberBooking(ctx, tx, c, providerID, bookingID, AnyMember, a.now); err != nil {
		return a, err
	}
	a.by = actorInfo{c.UserID, booking.Actor(a.m.Role), c.RequestID}
	if err := s.checkMove(ctx, q, a.b, to, a.by.role, expectedVersion); err != nil {
		return a, err
	}
	p, err := q.GetBookingProvider(ctx, providerID)
	if err != nil {
		return a, notFoundOr(err)
	}
	a.times = booking.Times{Start: a.b.StartAt.Time, End: a.b.EndAt.Time, Grace: minutesDuration(p.GraceMinutes)}
	return a, nil
}

// RecordArrival notes once that the customer is here.
func (s *BookingService) RecordArrival(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int) (BookingView, error) {
	a, err := s.openAppointment(ctx, tx, c, providerID, bookingID, booking.Confirmed, expectedVersion)
	if err != nil {
		return BookingView{}, err
	}
	if a.b.ArrivedAt.Valid {
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	if !a.times.ArrivalOpen(a.now) {
		return BookingView{}, errs.New(errs.WindowClosed)
	}
	version, err := repository.Queries(tx).RecordArrival(ctx, sqlcgen.RecordArrivalParams{
		ID: bookingID, Version: a.b.Version, Now: repository.Timestamptz(a.now),
	})
	if err != nil {
		return BookingView{}, fmt.Errorf("record arrival at %s: %w", bookingID, err)
	}
	return s.recordAppointment(ctx, tx, a, "arrived", "", EventBookingArrived, version,
		map[string]any{"arrived_at": nil}, map[string]any{"arrived_at": a.now.UTC()})
}

// recordAppointment writes the history and event of a booking that stays
// confirmed.
func (s *BookingService) recordAppointment(ctx context.Context, tx pgx.Tx, a atAppointment, action, reason, event string, version int32, before, after map[string]any) (BookingView, error) {
	q := repository.Queries(tx)
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: a.b.ID, providerID: a.b.ProviderID, actorUserID: a.by.userID, actorRole: string(a.by.role),
		action: action, reason: reason, before: before, after: after, requestID: a.by.requestID,
	}, a.now); err != nil {
		return BookingView{}, err
	}
	if err := emitBooking(ctx, tx, s.d.Outbox, event, a.b.ID, a.b.ProviderID, booking.Confirmed, version); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, a.b.ID)
}

// Late outcomes.
const (
	LateShortened = "shortened"
	LateNoShow    = "no_show"
)

// LateOutcomeRequest is what the business decides about a late customer.
type LateOutcomeRequest struct {
	ExpectedVersion int
	Outcome         string
	NewEnd          *time.Time
	Reason          string
}

// LateOutcome shortens the service of a customer who came after the grace
// period, or marks the booking as missed.
func (s *BookingService) LateOutcome(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, r LateOutcomeRequest) (BookingView, error) {
	to := booking.Confirmed
	switch r.Outcome {
	case LateShortened:
	case LateNoShow:
		to = booking.NoShow
	default:
		return BookingView{}, fieldError("outcome", "must be shortened or no_show")
	}
	a, err := s.openAppointment(ctx, tx, c, providerID, bookingID, to, r.ExpectedVersion)
	if err != nil {
		return BookingView{}, err
	}
	reason, err := cleanReason(r.Reason, true)
	if err != nil {
		return BookingView{}, err
	}
	if !a.b.ArrivedAt.Valid {
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	if !a.times.LateOutcomeOpen(a.now) {
		return BookingView{}, errs.New(errs.WindowClosed)
	}
	if to == booking.NoShow {
		return s.markMissed(ctx, tx, a, reason)
	}
	if r.NewEnd == nil {
		return BookingView{}, fieldError("new_end", "is required")
	}
	if problem := booking.CheckNewEnd(*r.NewEnd, a.times.End, a.now); problem != "" {
		return BookingView{}, fieldError("new_end", problem)
	}
	version, err := repository.Queries(tx).ShortenBooking(ctx, sqlcgen.ShortenBookingParams{
		ID: bookingID, Version: a.b.Version, NewEnd: repository.Timestamptz(*r.NewEnd), Now: repository.Timestamptz(a.now),
	})
	if err != nil {
		return BookingView{}, fmt.Errorf("shorten booking %s: %w", bookingID, err)
	}
	if err := emitAvailabilityChanged(ctx, tx, s.d.Outbox, a.b.ProviderID, []string{a.b.StaffID}, nil); err != nil {
		return BookingView{}, err
	}
	return s.recordAppointment(ctx, tx, a, "shortened", reason, EventBookingShortened, version,
		map[string]any{"end": a.times.End.UTC()}, map[string]any{"end": r.NewEnd.UTC()})
}

// Complete records that the service was given.
func (s *BookingService) Complete(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int) (BookingView, error) {
	a, err := s.openAppointment(ctx, tx, c, providerID, bookingID, booking.Completed, expectedVersion)
	if err != nil {
		return BookingView{}, err
	}
	if !a.times.CompleteOpen(a.now) {
		return BookingView{}, errs.New(errs.WindowClosed)
	}
	if err := moveBooking(ctx, tx, s.d.Outbox, a.b, completed(a.b), a.by, a.now); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, repository.Queries(tx), bookingID)
}

// completed keeps the deposit: it counts toward the price.
func completed(b lockedBooking) statusChange {
	return statusChange{to: booking.Completed, action: "completed", event: EventBookingCompleted, payment: b.PaymentStatus}
}

// MarkNoShow records that the customer did not come (S10-T04).
func (s *BookingService) MarkNoShow(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int, reason string) (BookingView, error) {
	a, err := s.openAppointment(ctx, tx, c, providerID, bookingID, booking.NoShow, expectedVersion)
	if err != nil {
		return BookingView{}, err
	}
	if reason, err = cleanReason(reason, true); err != nil {
		return BookingView{}, err
	}
	if !a.times.NoShowOpen(a.now) {
		return BookingView{}, errs.New(errs.WindowClosed)
	}
	return s.markMissed(ctx, tx, a, reason)
}

// markMissed ends the booking as a no-show. The penalty can be disputed for 48
// hours: until then the strike is pending and a paid deposit stays paid. The
// incident check of S19-T04 belongs here.
func (s *BookingService) markMissed(ctx context.Context, tx pgx.Tx, a atAppointment, reason string) (BookingView, error) {
	q := repository.Queries(tx)
	// The booking row is locked, as it is while a report is written.
	open, err := q.HasOpenReport(ctx, a.b.ID)
	if err != nil {
		return BookingView{}, err
	}
	if open {
		return BookingView{}, errs.New(errs.ReportOpen)
	}
	if err := moveBooking(ctx, tx, s.d.Outbox, a.b, statusChange{
		to: booking.NoShow, action: "no_show", event: EventBookingNoShow, reason: reason,
		payment: a.b.PaymentStatus, penaltyAt: &a.now,
	}, a.by, a.now); err != nil {
		return BookingView{}, err
	}
	if a.b.BookingAccountID.Valid {
		back := repository.Scope{Kind: repository.ScopeProvider, UserID: a.by.userID, ProviderID: a.b.ProviderID}
		if a.m.Role == provider.RoleStaff {
			back.StaffID = a.m.StaffID
		}
		if err := repository.InCustomerScope(ctx, tx, a.b.BookingAccountID.String, back, func() error {
			return insertPenaltyStrike(ctx, tx, a.b, a.now)
		}); err != nil {
			return BookingView{}, err
		}
	}
	return s.getBooking(ctx, q, a.b.ID)
}

// CompleteFinishedBookings is one batch of the auto-completion job (S10-T05):
// bookings 48 hours after their end, unless a report or dispute is open. It
// returns how many it completed.
func CompleteFinishedBookings(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, limit int32, now time.Time) (int, error) {
	q := repository.Queries(tx)
	ids, err := q.ClaimDueCompletions(ctx, sqlcgen.ClaimDueCompletionsParams{
		EndedBefore: repository.Timestamptz(booking.AutoCompleteBefore(now)), RowLimit: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("claim finished bookings: %w", err)
	}
	for _, bookingID := range ids {
		b, err := lockBooking(ctx, q, bookingID, now)
		if err != nil {
			return 0, err
		}
		if err := moveBooking(ctx, tx, w, b, completed(b), actorInfo{role: booking.ActorSystem}, now); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}
