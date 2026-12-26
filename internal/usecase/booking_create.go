package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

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

	bookingID, err := s.place(ctx, tx, c, &p, lim)
	if err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, bookingID)
}

// place books the first staff member who is free and records the booking. An
// after-hours reason counts only when no working calendar has room.
func (s *BookingService) place(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan, lim BookingLimits) (string, error) {
	bookingID := id.New(id.Booking)
	sawBusy := false
	try := func() (string, error) {
		for _, sid := range p.candidates {
			res, err := s.tryStaff(ctx, tx, c, p, bookingID, sid)
			if err != nil {
				return "", err
			}
			if res == candidateBooked {
				return sid, nil
			}
			sawBusy = sawBusy || res != candidateNotWorking
		}
		return "", nil
	}
	staffID, err := try()
	if err == nil && staffID == "" && p.by.overrideReason != "" {
		p.by.allowOverride = true
		staffID, err = try()
	}
	switch {
	case err != nil:
		return "", err
	case staffID != "":
		return bookingID, s.recordCreated(ctx, tx, c, p, bookingID, staffID, lim)
	case sawBusy:
		return "", errs.New(errs.SlotUnavailable)
	default:
		return "", errs.New(errs.OutsideWorkingHours)
	}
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
	case exclusion && constraint == constraintAttendeeOverlap && p.by.desk:
		// The other booking may be at another business: say no more.
		return 0, errs.New(errs.AttendeeOverlap)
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
	p.by.overridden = false
	err := p.inCalendar(ctx, tx, c.UserID, p.prov.ID, func() error {
		row, err := q.LockBookingStaff(ctx, sqlcgen.LockBookingStaffParams{ID: staffID, ProviderID: p.prov.ID})
		if isNotFound(err) {
			res = candidateGone
			return nil
		}
		if err != nil {
			return err
		}
		staffName = row.DisplayName
		// The staff member was chosen before the row was locked; a schedule
		// change may have taken the service from them since (S13).
		eligible, err := q.IsStaffEligible(ctx, sqlcgen.IsStaffEligibleParams{ProviderID: p.prov.ID, StaffID: staffID, ServiceIds: p.serviceIDs})
		if err != nil {
			return err
		}
		if !eligible {
			res = candidateGone
			return nil
		}
		covered, err := s.clearStaffTime(ctx, tx, c, p, staffID)
		if err != nil {
			return err
		}
		if !covered {
			p.by.overridden = p.by.allowOverride
			if !p.by.overridden {
				res = candidateNotWorking
			}
		}
		return nil
	})
	if err != nil || res != candidateBooked {
		return res, err
	}

	if err := s.expireAttendeeHolds(ctx, tx, c, p); err != nil {
		return 0, err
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
	var override pgtype.Text
	if p.by.overridden {
		override = pgText(p.by.overrideReason)
	}
	err = p.inCalendar(ctx, tx, c.UserID, p.prov.ID, func() error {
		return q.InsertBooking(ctx, sqlcgen.InsertBookingParams{
			ID: bookingID, ProviderID: p.prov.ID, StaffID: staffID, ServiceID: p.svc.ID, AddedServiceIds: p.serviceIDs[1:], AttendeeID: p.attendee.ID,
			BookingAccountID: repository.OptionalText(p.by.accountID), CreatedByUserID: c.UserID,
			CreatedByRole: string(p.by.role), OverrideReason: override,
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

// clearStaffTime ends lapsed requests that still hold the wanted time of a
// locked staff member and reports whether working time covers it.
func (s *BookingService) clearStaffTime(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan, staffID string) (bool, error) {
	q := repository.Queries(tx)
	overdue, err := q.LockOverdueStaffBookings(ctx, sqlcgen.LockOverdueStaffBookingsParams{
		StaffID: staffID, Now: repository.Timestamptz(p.now),
		RangeStart: repository.Timestamptz(p.blocked.Start), RangeEnd: repository.Timestamptz(p.blocked.End),
	})
	if err != nil {
		return false, err
	}
	if err := expireBookings(ctx, tx, s.d.Outbox, overdue, "lazy_expired", c.RequestID, p.now); err != nil {
		return false, err
	}
	covered, err := p.workingTimeCovers(ctx, q, []string{staffID})
	return covered[staffID], err
}

// expireAttendeeHolds ends the attendee's own lapsed requests at this time, at
// any provider: they hold no time either.
func (s *BookingService) expireAttendeeHolds(ctx context.Context, tx pgx.Tx, c Caller, p *bookingPlan) error {
	if !p.attendee.OverlapKey.Valid || p.by.accountID == "" {
		return nil
	}
	expire := func() error {
		rows, err := repository.Queries(tx).LockOverdueAttendeeBookings(ctx, sqlcgen.LockOverdueAttendeeBookingsParams{
			OverlapKey: p.attendee.OverlapKey.String, Now: repository.Timestamptz(p.now),
			RangeStart: repository.Timestamptz(p.appointment.Start), RangeEnd: repository.Timestamptz(p.appointment.End),
		})
		if err != nil {
			return err
		}
		overdue := make([]sqlcgen.LockOverdueStaffBookingsRow, len(rows))
		for i, r := range rows {
			overdue[i] = sqlcgen.LockOverdueStaffBookingsRow(r)
		}
		return expireBookings(ctx, tx, s.d.Outbox, overdue, "lazy_expired", c.RequestID, p.now)
	}
	if !p.by.desk {
		return expire()
	}
	return repository.InCustomerScope(ctx, tx, p.by.accountID, repository.Scope{
		Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: p.prov.ID,
	}, expire)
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
	if p.by.overridden {
		// Customers read the history: the reason stays on the booking and in the
		// audit log, which only the business sees.
		audited := maps.Clone(after)
		audited["override_reason"] = p.by.overrideReason
		if _, err := s.d.Audit.Write(ctx, tx, repository.AuditEntry{
			ActorUserID: c.UserID, ActorRole: string(p.by.role), ProviderID: p.prov.ID, Action: "booking.after_hours",
			TargetType: "booking", TargetID: bookingID, After: audited, RequestID: c.RequestID,
		}); err != nil {
			return err
		}
	}
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: bookingID, providerID: p.prov.ID, actorUserID: c.UserID, actorRole: string(p.by.role),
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
	if err := scheduleReminders(ctx, q, bookingID, p, lim.Quiet); err != nil {
		return err
	}
	// Only the hash is kept, so a reminder that carries the link (S12) issues
	// a fresh token in place of this one.
	_, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return err
	}
	if err := insertManageToken(ctx, q, bookingID, hash, p); err != nil {
		return err
	}
	if err := emitBooking(ctx, tx, s.d.Outbox, EventBookingCreated, bookingID, p.prov.ID, status, 1); err != nil {
		return err
	}
	// The staff member's time changed for every service they do.
	return emitAvailabilityChanged(ctx, tx, s.d.Outbox, p.prov.ID, []string{staffID}, nil)
}

func scheduleReminders(ctx context.Context, q *sqlcgen.Queries, bookingID string, p *bookingPlan, quiet booking.QuietHours) error {
	for _, r := range booking.PlanReminders(p.appointment.Start, p.now, quiet, p.loc) {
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
	return nil
}

// insertManageToken stores the live token of a booking. It works until the
// appointment starts.
func insertManageToken(ctx context.Context, q *sqlcgen.Queries, bookingID string, hash []byte, p *bookingPlan) error {
	return q.InsertManageToken(ctx, sqlcgen.InsertManageTokenParams{
		ID: repository.MustUUIDBytes(id.NewUUIDBytes()), BookingID: bookingID, TokenHash: hash,
		Now: repository.Timestamptz(p.now), ExpiresAt: repository.Timestamptz(p.appointment.Start),
	})
}
