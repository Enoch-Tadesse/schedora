package usecase

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// Exclusion constraints of the bookings table.
const (
	constraintStaffOverlap    = "bookings_staff_no_overlap"
	constraintAttendeeOverlap = "bookings_attendee_no_overlap"
)

// candidateResult is what happened with one staff member.
type candidateResult int

const (
	candidateBooked candidateResult = iota + 1
	candidateBusy
	candidateNotWorking
	candidateGone
)

// Create books a slot (TSP §5.4). It runs inside the idempotency transaction,
// whose key row is the first lock; then come the customer, the provider, one
// staff member at a time and booking rows, in that order.
func (s *BookingService) Create(ctx context.Context, tx pgx.Tx, c Caller, r BookingRequest, accepted AcceptedTerms, lim BookingLimits) (BookingView, error) {
	if err := r.normalize(); err != nil {
		return BookingView{}, err
	}
	q := repository.Queries(tx)
	if err := q.LockCustomer(ctx, c.UserID); err != nil {
		return BookingView{}, fmt.Errorf("lock customer: %w", err)
	}
	err := repository.InProviderScope(ctx, tx, c.UserID, r.ProviderID, func() error {
		_, err := q.LockBookingProvider(ctx, r.ProviderID)
		return notFoundOr(err)
	})
	if err != nil {
		return BookingView{}, err
	}
	p, err := s.plan(ctx, tx, c.UserID, r, &accepted, lim)
	if err != nil {
		return BookingView{}, err
	}

	bookingID := id.New(id.Booking)
	var staffID string
	sawBusy := false
	for _, sid := range p.candidates {
		res, err := s.tryStaff(ctx, tx, c, &p, bookingID, sid)
		if err != nil {
			return BookingView{}, err
		}
		if res == candidateBooked {
			staffID = sid
			break
		}
		sawBusy = sawBusy || res != candidateNotWorking
	}
	switch {
	case staffID != "":
	case sawBusy:
		return BookingView{}, errs.New(errs.SlotUnavailable)
	default:
		return BookingView{}, errs.New(errs.OutsideWorkingHours)
	}

	if err := s.recordCreated(ctx, tx, c, &p, bookingID, staffID, lim); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, bookingID)
}

// tryStaff attempts the insert for one staff member inside a savepoint. The
// exclusion constraint, not a query, decides whether the time is free.
func (s *BookingService) tryStaff(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan, bookingID, staffID string) (candidateResult, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("staff savepoint: %w", err)
	}
	res, err := s.insertFor(ctx, sp, c, p, bookingID, staffID)
	if err == nil && res == candidateBooked {
		if err := sp.Commit(ctx); err != nil {
			return 0, fmt.Errorf("release staff savepoint: %w", err)
		}
		return res, nil
	}
	// Rolling back also drops this candidate's locks and lazy expiries.
	if rbErr := sp.Rollback(ctx); rbErr != nil && err == nil {
		return 0, fmt.Errorf("roll back staff savepoint: %w", rbErr)
	}
	if err == nil {
		return res, nil
	}
	constraint, exclusion := repository.IsKind(err, repository.KindExclusion)
	switch {
	case exclusion && constraint == constraintStaffOverlap:
		return candidateBusy, nil
	case exclusion && constraint == constraintAttendeeOverlap:
		other, err := repository.Queries(tx).FindOverlappingAttendeeBooking(ctx, p.attendeeOverlapParams(c.UserID))
		if err != nil && !isNotFound(err) {
			return 0, err
		}
		return 0, attendeeOverlap(other)
	}
	if _, fk := repository.IsKind(err, repository.KindForeignKey); fk {
		return 0, errs.New(errs.ValidationFailed).Wrap(err)
	}
	return 0, err
}

func (s *BookingService) insertFor(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan, bookingID, staffID string) (candidateResult, error) {
	q := repository.Queries(tx)
	var staffName string
	res := candidateBooked
	err := repository.InProviderScope(ctx, tx, c.UserID, p.prov.ID, func() error {
		row, err := q.LockBookingStaff(ctx, sqlcgen.LockBookingStaffParams{ID: staffID, ProviderID: p.prov.ID})
		if isNotFound(err) {
			res = candidateGone
			return nil
		}
		if err != nil {
			return err
		}
		staffName = row.DisplayName
		overdue, err := q.LockOverdueStaffBookings(ctx, sqlcgen.LockOverdueStaffBookingsParams{
			StaffID: staffID, Now: repository.Timestamptz(p.now),
			RangeStart: repository.Timestamptz(p.blocked.Start), RangeEnd: repository.Timestamptz(p.blocked.End),
		})
		if err != nil {
			return err
		}
		if err := expireBookings(ctx, tx, s.d.Outbox, overdue, "lazy_expired", c.RequestID, p.now); err != nil {
			return err
		}
		covered, err := p.workingTimeCovers(ctx, q, []string{staffID})
		if err != nil {
			return err
		}
		if !covered[staffID] {
			res = candidateNotWorking
		}
		return nil
	})
	if err != nil || res != candidateBooked {
		return res, err
	}

	// The attendee's own lapsed requests, at any provider, hold no time either.
	if p.attendee.OverlapKey.Valid {
		rows, err := q.LockOverdueAttendeeBookings(ctx, sqlcgen.LockOverdueAttendeeBookingsParams{
			OverlapKey: p.attendee.OverlapKey.String, Now: repository.Timestamptz(p.now),
			RangeStart: repository.Timestamptz(p.appointment.Start), RangeEnd: repository.Timestamptz(p.appointment.End),
		})
		if err != nil {
			return 0, err
		}
		overdue := make([]sqlcgen.LockOverdueStaffBookingsRow, len(rows))
		for i, r := range rows {
			overdue[i] = sqlcgen.LockOverdueStaffBookingsRow(r)
		}
		if err := expireBookings(ctx, tx, s.d.Outbox, overdue, "lazy_expired", c.RequestID, p.now); err != nil {
			return 0, err
		}
	}

	snapshot, err := json.Marshal(p.snapshot())
	if err != nil {
		return 0, fmt.Errorf("encode booking snapshot: %w", err)
	}
	operational, err := json.Marshal(p.operational(staffName))
	if err != nil {
		return 0, fmt.Errorf("encode booking operational data: %w", err)
	}
	payment := booking.PaymentNotRequired
	if p.terms.DepositRequired {
		payment = booking.PaymentAwaiting
	}
	err = repository.InProviderScope(ctx, tx, c.UserID, p.prov.ID, func() error {
		return q.InsertBooking(ctx, sqlcgen.InsertBookingParams{
			ID: bookingID, ProviderID: p.prov.ID, StaffID: staffID, ServiceID: p.svc.ID, AttendeeID: p.attendee.ID,
			BookingAccountID: pgText(c.UserID), CreatedByUserID: c.UserID, CreatedByRole: "customer",
			Status:  string(p.terms.InitialStatus()),
			StartAt: repository.Timestamptz(p.appointment.Start), EndAt: repository.Timestamptz(p.appointment.End),
			BlockedStart: repository.Timestamptz(p.blocked.Start), BlockedEnd: repository.Timestamptz(p.blocked.End),
			OverlapKey: p.attendee.OverlapKey, ExpiresAt: repository.OptionalTimestamptz(p.expiresAt()),
			PolicyVersionID: p.policyID, Snapshot: snapshot, Operational: operational,
			DepositRequired: p.terms.DepositRequired, PaymentStatus: payment, Now: repository.Timestamptz(p.now),
		})
	})
	if err != nil {
		return 0, err
	}
	return candidateBooked, nil
}

// recordCreated writes everything that goes with a new booking: history, the
// owed deposit, reminders, the manage token and events (step 7).
func (s *BookingService) recordCreated(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan, bookingID, staffID string, lim BookingLimits) error {
	q := repository.Queries(tx)
	now := repository.Timestamptz(p.now)
	status := p.terms.InitialStatus()
	after := map[string]any{
		"status":   status,
		"staff_id": staffID,
		"start":    p.appointment.Start.UTC(),
		"end":      p.appointment.End.UTC(),
	}
	if exp := p.expiresAt(); exp != nil {
		after["expires_at"] = exp.UTC()
	}
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: bookingID, providerID: p.prov.ID, actorUserID: c.UserID, actorRole: "customer",
		action: "created", after: after, requestID: c.RequestID,
	}, p.now); err != nil {
		return err
	}
	if p.terms.DepositRequired {
		if err := q.InsertLedgerEntry(ctx, sqlcgen.InsertLedgerEntryParams{
			ID: id.New(id.LedgerEntry), ProviderID: p.prov.ID, BookingID: bookingID, EntryType: booking.EntryOwed,
			AmountMinor: p.price.DepositMinor, Currency: p.svc.Currency, Now: now,
		}); err != nil {
			return err
		}
	}
	for _, r := range booking.PlanReminders(p.appointment.Start, p.now, lim.Quiet, p.loc) {
		state := "scheduled"
		if r.Skipped {
			state = "skipped"
		}
		if err := q.InsertReminder(ctx, sqlcgen.InsertReminderParams{
			ID: id.New(id.Reminder), BookingID: bookingID, Kind: string(r.Kind), Status: state,
			AppointmentStart: repository.Timestamptz(p.appointment.Start), SendAt: repository.Timestamptz(r.SendAt),
		}); err != nil {
			return err
		}
	}
	// Only the hash is kept, so a reminder that carries the link (S12) issues
	// a fresh token in place of this one.
	_, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return err
	}
	if err := q.InsertManageToken(ctx, sqlcgen.InsertManageTokenParams{
		ID: repository.MustUUIDBytes(id.NewUUIDBytes()), BookingID: bookingID, TokenHash: hash, Now: now,
		ExpiresAt: repository.Timestamptz(p.appointment.Start),
	}); err != nil {
		return err
	}
	if err := emitBooking(ctx, tx, s.d.Outbox, EventBookingCreated, bookingID, p.prov.ID, status, 1); err != nil {
		return err
	}
	// The staff member's time changed for every service they do.
	return emitAvailabilityChanged(ctx, tx, s.d.Outbox, p.prov.ID, []string{staffID}, nil)
}
