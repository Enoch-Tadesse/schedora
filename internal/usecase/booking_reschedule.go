package usecase

import (
	"context"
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
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// RescheduleRequest is a new time for a confirmed booking.
type RescheduleRequest struct {
	ExpectedVersion int
	Start           time.Time
	StaffID         string // empty: the current staff member
	// The desk only.
	Reason         string
	OverrideReason string
}

func (r *RescheduleRequest) checkStart() error {
	if r.Start.IsZero() || !r.Start.Equal(r.Start.Truncate(time.Minute)) {
		return fieldError("start", "must be a time on a whole minute")
	}
	r.Start = r.Start.UTC()
	return nil
}

// relocation is a reschedule by any of its callers (S09-T01). Schedule-change
// resolutions (S13) use it too.
type relocation struct {
	RescheduleRequest
	place sqlcgen.GetBookingPlaceRow
	by    actorInfo
	// desk applies the business's rules: no limit, cutoff or notice, and the
	// customer may cancel for free afterwards.
	desk bool
	// back is the caller's scope. The move itself runs in the provider scope,
	// because it checks a calendar the customer cannot read.
	back      repository.Scope
	quiet     booking.QuietHours
	tokenHash []byte // of the manage token that replaces the current one
}

// errStaleBooking means the booking is no longer at the expected version. The
// caller answers with the booking as it may see it.
var errStaleBooking = errors.New("usecase: booking changed")

// Reschedule moves the customer's own booking (S09-T02).
func (s *BookingService) Reschedule(ctx context.Context, tx pgx.Tx, c Caller, bookingID string, r RescheduleRequest, lim BookingLimits) (BookingView, error) {
	q := repository.Queries(tx)
	place, err := q.GetBookingPlace(ctx, bookingID)
	if err != nil {
		return BookingView{}, notFoundOr(err)
	}
	if place.BookingAccountID.String != c.UserID {
		return BookingView{}, errs.New(errs.NotFound)
	}
	r.Reason, r.OverrideReason = "", ""
	return s.rescheduleAs(ctx, tx, relocation{
		RescheduleRequest: r, place: place, quiet: lim.Quiet,
		by:   actorInfo{c.UserID, booking.ActorCustomer, c.RequestID},
		back: repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID},
	})
}

// RescheduleByProvider moves a booking for the business (S09-T03). The
// customer learns why and may cancel for free until the new start.
func (s *BookingService) RescheduleByProvider(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, r RescheduleRequest, lim BookingLimits) (BookingView, error) {
	m, err := resolveMember(ctx, tx, c, providerID, DeskOnly, s.d.Clock.Now())
	if errors.Is(err, errMFANeeded) {
		err = errs.New(errs.MFARequired)
	}
	if err != nil {
		return BookingView{}, err
	}
	place, err := repository.Queries(tx).GetBookingPlace(ctx, bookingID)
	if err != nil {
		return BookingView{}, notFoundOr(err)
	}
	if place.ProviderID != providerID {
		return BookingView{}, errs.New(errs.NotFound)
	}
	if r.Reason, err = cleanReason(r.Reason, true); err != nil {
		return BookingView{}, err
	}
	r.OverrideReason = strings.TrimSpace(r.OverrideReason)
	if utf8.RuneCountInString(r.OverrideReason) > booking.MaxOverrideReasonLength {
		return BookingView{}, fieldError("override_reason", fmt.Sprintf("must be at most %d characters", booking.MaxOverrideReasonLength))
	}
	return s.rescheduleAs(ctx, tx, relocation{
		RescheduleRequest: r, place: place, quiet: lim.Quiet, desk: true,
		by:   actorInfo{c.UserID, booking.Actor(m.Role), c.RequestID},
		back: repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: providerID},
	})
}

func (s *BookingService) rescheduleAs(ctx context.Context, tx pgx.Tx, m relocation) (BookingView, error) {
	// The new link reaches the customer with the notification (S12), which
	// issues a token of its own; nobody ever sees this one.
	var err error
	if _, m.tokenHash, err = auth.GenerateOpaqueToken(); err != nil {
		return BookingView{}, err
	}
	err = s.relocate(ctx, tx, m)
	q := repository.Queries(tx)
	if errors.Is(err, errStaleBooking) {
		return BookingView{}, bookingChanged(s.getBooking(ctx, q, m.place.ID))
	}
	if err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, m.place.ID)
}

// relocate moves a booking in a savepoint, so that a refusal leaves the old
// time booked and the transaction usable. The locks are taken in the order of
// TSP §5.6: provider, staff member, bookings.
func (s *BookingService) relocate(ctx context.Context, tx pgx.Tx, m relocation) error {
	if err := m.checkStart(); err != nil {
		return err
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return fmt.Errorf("reschedule savepoint: %w", err)
	}
	p := bookingPlan{now: s.d.Clock.Now()}
	calendar := repository.Scope{Kind: repository.ScopeProvider, UserID: m.by.userID, ProviderID: m.place.ProviderID}
	if m.by.userID == "" { // a manage link has no user
		calendar.UserID = string(m.by.role)
	}
	err = repository.InScope(ctx, sp, calendar, m.back, func() error { return s.moveTo(ctx, sp, &m, &p, calendar.UserID) })
	if err == nil {
		if err := sp.Commit(ctx); err != nil {
			return fmt.Errorf("release reschedule savepoint: %w", err)
		}
		return nil
	}
	if rbErr := sp.Rollback(ctx); rbErr != nil {
		return errors.Join(err, fmt.Errorf("roll back reschedule savepoint: %w", rbErr))
	}
	constraint, exclusion := repository.IsKind(err, repository.KindExclusion)
	switch {
	case exclusion && constraint == constraintStaffOverlap:
		return errs.New(errs.SlotUnavailable)
	case exclusion && constraint == constraintAttendeeOverlap && m.by.role == booking.ActorCustomer:
		params := p.attendeeOverlapParams(m.by.userID)
		params.ExceptID = m.place.ID
		other, err := repository.Queries(tx).FindOverlappingAttendeeBooking(ctx, params)
		if err != nil && !isNotFound(err) {
			return err
		}
		return attendeeOverlap(other)
	case exclusion && constraint == constraintAttendeeOverlap:
		// The desk and a link holder do not learn about other bookings.
		return errs.New(errs.AttendeeOverlap)
	}
	return err
}

func (s *BookingService) moveTo(ctx context.Context, tx pgx.Tx, m *relocation, p *bookingPlan, scopeUserID string) error {
	q := repository.Queries(tx)
	if _, err := q.LockBookingProvider(ctx, m.place.ProviderID); err != nil {
		return notFoundOr(err)
	}
	staffID := m.StaffID
	if staffID == "" {
		staffID = m.place.StaffID
	}
	staff, err := q.LockBookingStaff(ctx, sqlcgen.LockBookingStaffParams{ID: staffID, ProviderID: m.place.ProviderID})
	staffGone := isNotFound(err)
	if err != nil && !staffGone {
		return err
	}
	b, err := lockBooking(ctx, q, m.place.ID, p.now)
	if err != nil {
		return err
	}
	if err := s.planMove(ctx, q, m, p, b); err != nil {
		return err
	}
	if staffID != b.StaffID {
		if staffGone || !slices.Contains(p.candidates, staffID) {
			return errs.New(errs.StaffNotEligible)
		}
	} else if staffGone {
		return errs.New(errs.SlotUnavailable)
	}
	if staffID == b.StaffID && m.Start.Equal(b.StartAt.Time) {
		return fieldError("start", "is already the time of this booking")
	}

	c := Caller{UserID: scopeUserID, RequestID: m.by.requestID}
	covered, err := s.clearStaffTime(ctx, tx, c, p, staffID)
	if err != nil {
		return err
	}
	p.by.overridden = !covered && m.OverrideReason != ""
	if !covered && !p.by.overridden {
		return errs.New(errs.OutsideWorkingHours)
	}
	if err := s.expireAttendeeHolds(ctx, tx, c, p); err != nil {
		return err
	}
	return s.recordMove(ctx, tx, m, p, b, staffID, staff.DisplayName)
}

// planMove checks the locked booking against the caller's rules and works out
// the new ranges from what was booked, not from the service as it is today.
func (s *BookingService) planMove(ctx context.Context, q *sqlcgen.Queries, m *relocation, p *bookingPlan, b lockedBooking) (err error) {
	rules := booking.ActorCustomer
	if m.desk {
		rules = m.by.role
	}
	if !booking.CanReschedule(b.status, rules, b.StartAt.Time, p.now) {
		return errs.New(errs.InvalidTransition)
	}
	// Without a chosen staff member the row that was locked is the one read
	// first; if the booking has moved since, it has changed.
	if int(b.Version) != m.ExpectedVersion || b.StaffID != m.place.StaffID {
		return errStaleBooking
	}
	if !m.desk {
		switch booking.CheckReschedule(b.StartAt.Time, int(b.RescheduleCount), b.snap.Policy, p.now) {
		case booking.RescheduleLimitReached:
			return errs.New(errs.RescheduleLimitReached)
		case booking.RescheduleCutoffPassed:
			return errs.New(errs.RescheduleCutoffPassed)
		}
	}
	if p.prov, err = q.GetBookingProvider(ctx, b.ProviderID); err != nil {
		return notFoundOr(err)
	}
	if p.loc, err = loadZone(p.prov.TimeZone); err != nil {
		return err
	}
	svc := availability.Service{
		DurationMinutes: b.snap.DurationMinutes, BufferBeforeMinutes: b.snap.BufferBeforeMinutes, BufferAfterMinutes: b.snap.BufferAfterMinutes,
	}
	p.appointment, p.blocked = svc.Appointment(m.Start), svc.StaffBlocked(m.Start)
	p.attendee.OverlapKey = b.OverlapKey
	// The whole move runs in the provider scope, like a desk booking.
	p.by = creator{role: m.by.role, accountID: b.BookingAccountID.String, desk: true, overrideReason: m.OverrideReason}
	if m.desk {
		if problem := booking.CheckDeskTime(p.appointment.Start, p.appointment.End, p.now); problem != "" {
			return fieldError("start", problem)
		}
	} else {
		w := availability.Window{
			Now: p.now, MinNotice: minutesDuration(p.prov.MinNoticeMinutes), MaxAdvance: time.Duration(p.prov.MaxAdvanceDays) * 24 * time.Hour,
		}
		switch w.Check(m.Start) {
		case availability.NoticeTooShort, availability.PastApprovalCutoff:
			return errs.New(errs.NoticeTooShort)
		case availability.BeyondMaxAdvance:
			return errs.New(errs.BeyondMaxAdvance)
		}
	}
	dayStart, dayEnd := p.localDay()
	p.candidates, err = q.RankEligibleStaff(ctx, sqlcgen.RankEligibleStaffParams{
		ProviderID: b.ProviderID, ServiceID: b.ServiceID, Now: repository.Timestamptz(p.now),
		DayStart: repository.Timestamptz(dayStart), DayEnd: repository.Timestamptz(dayEnd),
	})
	return err
}

// recordMove writes the new time and everything that depends on it.
func (s *BookingService) recordMove(ctx context.Context, tx pgx.Tx, m *relocation, p *bookingPlan, b lockedBooking, staffID, staffName string) error {
	q := repository.Queries(tx)
	now := repository.Timestamptz(p.now)
	operational, err := movedOperational(ctx, q, p, b, staffName)
	if err != nil {
		return err
	}
	params := sqlcgen.RescheduleBookingParams{
		ID: b.ID, Version: b.Version, StaffID: staffID, Operational: operational, Now: now,
		StartAt: repository.Timestamptz(p.appointment.Start), EndAt: repository.Timestamptz(p.appointment.End),
		BlockedStart: repository.Timestamptz(p.blocked.Start), BlockedEnd: repository.Timestamptz(p.blocked.End),
		RescheduleCount: b.RescheduleCount,
	}
	if m.desk {
		params.FreeCancelUntil = repository.Timestamptz(p.appointment.Start)
	} else {
		params.RescheduleCount++
	}
	if p.by.overridden {
		params.OverrideReason = pgText(m.OverrideReason)
	}
	version, err := q.RescheduleBooking(ctx, params)
	if err != nil {
		return err
	}

	if err := q.CancelBookingReminders(ctx, b.ID); err != nil {
		return err
	}
	if err := scheduleReminders(ctx, q, b.ID, p, m.quiet); err != nil {
		return err
	}
	if err := q.ConsumeManageToken(ctx, sqlcgen.ConsumeManageTokenParams{BookingID: b.ID, Now: now}); err != nil {
		return err
	}
	if err := insertManageToken(ctx, q, b.ID, m.tokenHash, p); err != nil {
		return err
	}
	before := map[string]any{"staff_id": b.StaffID, "start": b.StartAt.Time.UTC(), "end": b.EndAt.Time.UTC()}
	after := map[string]any{"staff_id": staffID, "start": p.appointment.Start.UTC(), "end": p.appointment.End.UTC()}
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: b.ID, providerID: b.ProviderID, actorUserID: m.by.userID, actorRole: string(m.by.role),
		action: "rescheduled", reason: m.Reason, before: before, after: after, requestID: m.by.requestID,
	}, p.now); err != nil {
		return err
	}
	if p.by.overridden {
		after["override_reason"] = m.OverrideReason
		if _, err := s.d.Audit.Write(ctx, tx, repository.AuditEntry{
			ActorUserID: m.by.userID, ActorRole: string(m.by.role), ProviderID: b.ProviderID, Action: "booking.after_hours",
			TargetType: "booking", TargetID: b.ID, After: after, RequestID: m.by.requestID,
		}); err != nil {
			return err
		}
	}
	if err := emitBooking(ctx, tx, s.d.Outbox, EventBookingRescheduled, b.ID, b.ProviderID, booking.Confirmed, version); err != nil {
		return err
	}
	calendars := []string{b.StaffID}
	if staffID != b.StaffID {
		calendars = append(calendars, staffID)
	}
	return emitAvailabilityChanged(ctx, tx, s.d.Outbox, b.ProviderID, calendars, nil)
}

// movedOperational describes the appointment at its new time with the staff
// member and the business as they are now. Arrival notes of a service that is
// no longer offered stay as they were.
func movedOperational(ctx context.Context, q *sqlcgen.Queries, p *bookingPlan, b lockedBooking, staffName string) ([]byte, error) {
	var old booking.Operational
	if err := json.Unmarshal(b.Operational, &old); err != nil {
		return nil, fmt.Errorf("decode operational data of %s: %w", b.ID, err)
	}
	svc, err := q.GetBookingService(ctx, sqlcgen.GetBookingServiceParams{ID: b.ServiceID, ProviderID: b.ProviderID})
	switch {
	case isNotFound(err):
		svc.ArrivalNotes = pgtype.Text{String: old.ArrivalNotes, Valid: old.ArrivalNotes != ""}
	case err != nil:
		return nil, err
	}
	p.svc = svc
	out, err := json.Marshal(p.operational(staffName))
	if err != nil {
		return nil, fmt.Errorf("encode booking operational data: %w", err)
	}
	return out, nil
}
