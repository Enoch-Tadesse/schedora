package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// maxReasonLength matches bookings.status_reason.
const maxReasonLength = 500

// lockedBooking is a booking row held FOR UPDATE by a transition.
type lockedBooking struct {
	sqlcgen.LockBookingRow
	snap   booking.Snapshot
	status booking.Status // effective: overdue requests are expired
}

func lockBooking(ctx context.Context, q *sqlcgen.Queries, bookingID string, now time.Time) (lockedBooking, error) {
	row, err := q.LockBooking(ctx, bookingID)
	if err != nil {
		return lockedBooking{}, notFoundOr(err)
	}
	b := lockedBooking{LockBookingRow: row}
	if err := json.Unmarshal(row.Snapshot, &b.snap); err != nil {
		return b, fmt.Errorf("decode snapshot of %s: %w", row.ID, err)
	}
	var expiresAt *time.Time
	if row.ExpiresAt.Valid {
		expiresAt = &row.ExpiresAt.Time
	}
	b.status = booking.EffectiveStatus(booking.Status(row.Status), expiresAt, now)
	return b, nil
}

func (b *lockedBooking) cancelFacts() booking.CancelFacts {
	f := booking.CancelFacts{
		Status: b.status, PaymentStatus: b.PaymentStatus, Start: b.StartAt.Time,
		Policy: b.snap.Policy, DepositMinor: b.snap.DepositMinor,
	}
	if b.FreeCancelUntil.Valid {
		f.FreeCancelUntil = &b.FreeCancelUntil.Time
	}
	return f
}

// over reports whether the booking no longer holds any time, cleanup included.
// Ending it then frees nothing.
func (b *lockedBooking) over(now time.Time) bool {
	return b.EndAt.Valid && !now.Before(b.EndAt.Time.Add(time.Duration(b.snap.BufferAfterMinutes)*time.Minute))
}

// actorInfo is who makes a change.
type actorInfo struct {
	userID    string // empty for the system
	role      booking.Actor
	requestID string
}

// statusChange is one transition and what goes with it.
type statusChange struct {
	to            booking.Status
	action, event string
	reason        string
	payment       string // new payment status
	ledger        string // ledger entry to write, empty for none
	expiresAt     *time.Time
	penaltyAt     *time.Time
	running       bool // also after the start
}

// checkMove refuses a transition the table does not allow, then a stale
// version, in that order: whoever loses a race to an ending learns that the
// booking has ended (AC-058).
func (s *BookingService) checkMove(ctx context.Context, q *sqlcgen.Queries, b lockedBooking, to booking.Status, actor booking.Actor, expectedVersion int) error {
	if !booking.CanMove(b.status, to, actor) {
		return errs.New(errs.InvalidTransition)
	}
	if int(b.Version) != expectedVersion {
		return bookingChanged(s.getBooking(ctx, q, b.ID))
	}
	return nil
}

// bookingChanged is 409 BOOKING_CHANGED with the booking as the caller may see it.
func bookingChanged[V any](current V, err error) error {
	if err != nil {
		return err
	}
	return errs.New(errs.BookingChanged).WithDetails(map[string]any{"current": current})
}

// moveBooking applies a checked change to a locked booking: the row, its
// ledger entry, reminders, manage token, history and events, all in tx.
func moveBooking(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, b lockedBooking, ch statusChange, by actorInfo, now time.Time) error {
	q := repository.Queries(tx)
	from := booking.Status(b.Status)
	var completedAt pgtype.Timestamptz
	if ch.to == booking.Completed {
		completedAt = repository.Timestamptz(now)
	}
	version, err := q.MoveBooking(ctx, sqlcgen.MoveBookingParams{
		ID: b.ID, FromStatus: string(from), Version: b.Version, ToStatus: string(ch.to), PaymentStatus: ch.payment,
		ExpiresAt: repository.OptionalTimestamptz(ch.expiresAt), StatusReason: repository.OptionalText(ch.reason),
		PenaltyAppliedAt: repository.OptionalTimestamptz(ch.penaltyAt), CompletedAt: completedAt, Now: repository.Timestamptz(now),
	})
	if err != nil {
		return fmt.Errorf("move booking %s to %s: %w", b.ID, ch.to, err)
	}
	if ch.ledger != "" {
		if err := q.InsertLedgerEntry(ctx, sqlcgen.InsertLedgerEntryParams{
			ID: id.New(id.LedgerEntry), ProviderID: b.ProviderID, BookingID: b.ID, EntryType: ch.ledger,
			AmountMinor: b.snap.DepositMinor, Currency: b.snap.Currency, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
	}
	ended := ch.to != booking.Pending && ch.to != booking.Confirmed
	if ended {
		if err := q.CancelBookingReminders(ctx, b.ID); err != nil {
			return err
		}
	}
	if ch.to == booking.Cancelled {
		if err := q.ConsumeManageToken(ctx, sqlcgen.ConsumeManageTokenParams{
			BookingID: b.ID, Now: repository.Timestamptz(now),
		}); err != nil {
			return err
		}
	}
	before := map[string]any{"status": from, "payment_status": b.PaymentStatus}
	after := map[string]any{"status": ch.to, "payment_status": ch.payment}
	if ch.to == booking.Pending {
		before["expires_at"] = b.ExpiresAt.Time.UTC()
		after["expires_at"] = ch.expiresAt.UTC()
	}
	if ch.penaltyAt != nil {
		after["penalty_applied_at"] = ch.penaltyAt.UTC()
	}
	if err := writeHistory(ctx, q, historyEntry{
		bookingID: b.ID, providerID: b.ProviderID, actorUserID: by.userID, actorRole: string(by.role),
		action: ch.action, reason: ch.reason, before: before, after: after, requestID: by.requestID,
	}, now); err != nil {
		return err
	}
	if err := emitBooking(ctx, tx, w, ch.event, b.ID, b.ProviderID, ch.to, version); err != nil {
		return err
	}
	if !ended || b.over(now) {
		return nil
	}
	return emitAvailabilityChanged(ctx, tx, w, b.ProviderID, []string{b.StaffID}, nil)
}

// expireBookings ends overdue requests whose rows the caller has locked. The
// expiry job and lazy expiry differ only in the action they record.
func expireBookings(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, rows []sqlcgen.LockOverdueStaffBookingsRow, action, requestID string, now time.Time) error {
	for _, r := range rows {
		b := lockedBooking{LockBookingRow: sqlcgen.LockBookingRow{
			ID: r.ID, ProviderID: r.ProviderID, StaffID: r.StaffID, Version: r.Version,
			Status: string(booking.Pending), PaymentStatus: r.PaymentStatus,
		}}
		if err := json.Unmarshal(r.Snapshot, &b.snap); err != nil {
			return fmt.Errorf("decode snapshot of %s: %w", r.ID, err)
		}
		payment, entry := booking.EndPending(r.PaymentStatus)
		if err := moveBooking(ctx, tx, w, b, statusChange{
			to: booking.Expired, action: action, event: EventBookingExpired, payment: payment, ledger: entry,
			expiresAt: &r.ExpiresAt.Time,
		}, actorInfo{role: booking.ActorSystem, requestID: requestID}, now); err != nil {
			return err
		}
	}
	return nil
}

// ExpireOverdueBookings is one batch of the expiry job (S08-T03). It returns
// how many requests it ended; running it again ends none of them twice.
func ExpireOverdueBookings(ctx context.Context, tx pgx.Tx, w *repository.OutboxWriter, limit int32, now time.Time) (int, error) {
	rows, err := repository.Queries(tx).ClaimOverdueBookings(ctx, sqlcgen.ClaimOverdueBookingsParams{
		Now: repository.Timestamptz(now), RowLimit: limit,
	})
	if err != nil {
		return 0, fmt.Errorf("claim overdue bookings: %w", err)
	}
	overdue := make([]sqlcgen.LockOverdueStaffBookingsRow, len(rows))
	for i, r := range rows {
		overdue[i] = sqlcgen.LockOverdueStaffBookingsRow(r)
	}
	return len(rows), expireBookings(ctx, tx, w, overdue, "expired", "", now)
}

// CancellationPreview is the TSP §4.6 cancellation preview.
type CancellationPreview struct {
	Late        bool   `json:"late"`
	Consequence string `json:"consequence"`
	// DepositEffect is the paid deposit: kept when the consequence is
	// deposit_forfeited, due back otherwise.
	DepositEffect MoneyView `json:"deposit_effect"`
	CutoffAt      time.Time `json:"cutoff_at"`
}

// lockOwnBooking locks one of the customer's own bookings, or returns 404.
func (s *BookingService) lockOwnBooking(ctx context.Context, q *sqlcgen.Queries, customerID, bookingID string, now time.Time) (lockedBooking, error) {
	b, err := lockBooking(ctx, q, bookingID, now)
	if err != nil {
		return b, err
	}
	if b.BookingAccountID.String != customerID {
		return b, errs.New(errs.NotFound)
	}
	return b, nil
}

func cancelOpen(b lockedBooking, actor booking.Actor, now time.Time) bool {
	return booking.CanMove(b.status, booking.Cancelled, actor) &&
		booking.Times{Start: b.StartAt.Time, End: b.EndAt.Time}.CancelOpen(actor, now)
}

// PreviewCancel says what cancelling now would cost the customer.
func (s *BookingService) PreviewCancel(ctx context.Context, customerID, bookingID string) (CancellationPreview, error) {
	var out CancellationPreview
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		now := s.d.Clock.Now()
		b, err := s.lockOwnBooking(ctx, q, customerID, bookingID, now)
		if err != nil {
			return err
		}
		out, err = b.cancellationPreview(now)
		return err
	})
	return out, err
}

// CancelRequest is a customer's cancellation.
type CancelRequest struct {
	ExpectedVersion int
	Reason          string
	Acknowledged    bool
}

// Cancel ends the customer's own booking inside the idempotency transaction
// (S08-T04). The incident check of S19-T04 belongs where the consequence is
// decided.
func (s *BookingService) Cancel(ctx context.Context, tx pgx.Tx, c Caller, bookingID string, r CancelRequest) (BookingView, error) {
	reason, err := cleanReason(r.Reason, false)
	if err != nil {
		return BookingView{}, err
	}
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	b, err := s.lockOwnBooking(ctx, q, c.UserID, bookingID, now)
	if err != nil {
		return BookingView{}, err
	}
	if !cancelOpen(b, booking.ActorCustomer, now) {
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	if err := s.checkMove(ctx, q, b, booking.Cancelled, booking.ActorCustomer, r.ExpectedVersion); err != nil {
		return BookingView{}, err
	}
	r.Reason = reason
	if err := s.cancelAsCustomer(ctx, tx, b, r, actorInfo{c.UserID, booking.ActorCustomer, c.RequestID}, now); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, bookingID)
}

// cancelAsCustomer applies the accepted policy to a checked cancellation and
// ends the booking, for its account or for whoever holds its manage link.
func (s *BookingService) cancelAsCustomer(ctx context.Context, tx pgx.Tx, b lockedBooking, r CancelRequest, by actorInfo, now time.Time) error {
	pre := previewCancel(b, now)
	if pre.Late && !r.Acknowledged {
		return errs.New(errs.ConsequenceNotAcknowledged)
	}
	ch := statusChange{to: booking.Cancelled, action: "cancelled", event: EventBookingCancelled, reason: r.Reason}
	ch.payment, ch.ledger = booking.EndCancelled(b.PaymentStatus, pre.Consequence)
	if pre.Consequence != provider.ConsequenceNone {
		ch.penaltyAt = &now
	}
	if err := moveBooking(ctx, tx, s.d.Outbox, b, ch, by, now); err != nil {
		return err
	}
	if pre.Consequence != provider.ConsequenceStrike {
		return nil
	}
	if by.role != booking.ActorManageLink {
		return insertPenaltyStrike(ctx, tx, b, now)
	}
	// The link sees one booking; the strike belongs to its account.
	return repository.InCustomerScope(ctx, tx, b.BookingAccountID.String,
		repository.Scope{Kind: repository.ScopeToken, BookingID: b.ID},
		func() error { return insertPenaltyStrike(ctx, tx, b, now) })
}

// insertPenaltyStrike gives the booking's account a strike that counts once
// the penalty can no longer be disputed. It runs in the customer's scope.
func insertPenaltyStrike(ctx context.Context, tx pgx.Tx, b lockedBooking, now time.Time) error {
	activates, expires := booking.StrikeTimes(now)
	err := repository.Queries(tx).InsertPenaltyStrike(ctx, sqlcgen.InsertPenaltyStrikeParams{
		ID: id.New(id.Strike), UserID: b.BookingAccountID.String, BookingID: b.ID,
		ActivatesAt: repository.Timestamptz(activates), ExpiresAt: repository.Timestamptz(expires),
		Now: repository.Timestamptz(now),
	})
	if err != nil {
		return fmt.Errorf("insert strike: %w", err)
	}
	return nil
}

func previewCancel(b lockedBooking, now time.Time) booking.Cancellation {
	c := booking.PreviewCancellation(b.cancelFacts(), now)
	c.Consequence = booking.LinkConsequence(c.Consequence, b.BookingAccountID.Valid)
	return c
}

func (b *lockedBooking) cancellationPreview(now time.Time) (CancellationPreview, error) {
	if !cancelOpen(*b, booking.ActorCustomer, now) {
		return CancellationPreview{}, errs.New(errs.InvalidTransition)
	}
	c := previewCancel(*b, now)
	return CancellationPreview{
		Late: c.Late, Consequence: c.Consequence, CutoffAt: c.FreeUntil.UTC(),
		DepositEffect: MoneyView{AmountMinor: c.DepositMinor, Currency: b.snap.Currency},
	}, nil
}

// CheckMember lets members of the business with the given access through.
// Provider writes call it before their transaction, so that 401 MFA_REQUIRED
// can carry its details; the transaction checks again.
func (s *BookingService) CheckMember(ctx context.Context, c Caller, providerID string, access Access) error {
	return inProviderTx(ctx, s.d.DB, c, providerID, access, s.d.Clock.Now(),
		func(context.Context, pgx.Tx, Member) error { return nil })
}

// deskBooking resolves an owner or receptionist and locks a booking of the
// business.
func (s *BookingService) deskBooking(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, now time.Time) (lockedBooking, actorInfo, error) {
	b, m, err := s.memberBooking(ctx, tx, c, providerID, bookingID, DeskOnly, now)
	return b, actorInfo{c.UserID, booking.Actor(m.Role), c.RequestID}, err
}

// memberBooking resolves the caller and locks a booking of the business. The
// staff role reaches its own calendar's bookings only.
func (s *BookingService) memberBooking(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, access Access, now time.Time) (lockedBooking, Member, error) {
	m, err := resolveMember(ctx, tx, c, providerID, access, now)
	if errors.Is(err, errMFANeeded) {
		err = errs.New(errs.MFARequired)
	}
	if err != nil {
		return lockedBooking{}, m, err
	}
	b, err := lockBooking(ctx, repository.Queries(tx), bookingID, now)
	if err != nil {
		return b, m, err
	}
	if b.ProviderID != providerID || (m.Role == provider.RoleStaff && b.StaffID != m.StaffID) {
		return b, m, errs.New(errs.NotFound)
	}
	return b, m, nil
}

// Approve accepts a request (S08-T02). With the deposit still owed the booking
// stays pending until the deposit deadline.
func (s *BookingService) Approve(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int) (BookingView, error) {
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	b, by, err := s.deskBooking(ctx, tx, c, providerID, bookingID, now)
	if err != nil {
		return BookingView{}, err
	}
	if !booking.AwaitingApproval(b.status, b.snap.ApprovalRequired, b.Approved, b.PaymentStatus) {
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	if err := s.checkMove(ctx, q, b, booking.Confirmed, by.role, expectedVersion); err != nil {
		return BookingView{}, err
	}
	ch := statusChange{to: booking.Confirmed, action: "approved", event: EventBookingApproved, payment: b.PaymentStatus}
	if b.PaymentStatus == booking.PaymentAwaiting {
		p, err := q.GetBookingProvider(ctx, providerID)
		if err != nil {
			return BookingView{}, err
		}
		deadline := booking.DepositDeadline(b.CreatedAt.Time, b.StartAt.Time, b.ExpiresAt.Time,
			minutesDuration(p.DepositWindowMinutes), minutesDuration(p.ApprovalCutoffMinutes))
		ch.to, ch.expiresAt = booking.Pending, &deadline
	}
	if err := moveBooking(ctx, tx, s.d.Outbox, b, ch, by, now); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, bookingID)
}

// Decline refuses a request; the customer sees the reason.
func (s *BookingService) Decline(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int, reason string) (BookingView, error) {
	return s.endByDesk(ctx, tx, c, providerID, bookingID, expectedVersion, reason, statusChange{
		to: booking.Declined, action: "declined", event: EventBookingDeclined,
	})
}

// CancelByProvider cancels a confirmed booking before it starts (S08-T05). It
// counts against the business, except inside an incident (S19-T04).
func (s *BookingService) CancelByProvider(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int, reason string) (BookingView, error) {
	return s.cancelByDesk(ctx, tx, c, providerID, bookingID, expectedVersion, reason, false)
}

// cancelByDesk is CancelByProvider; running also cancels an appointment that
// has begun, which only a schedule change does (TSP §4.13).
func (s *BookingService) cancelByDesk(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int, reason string, running bool) (BookingView, error) {
	out, err := s.endByDesk(ctx, tx, c, providerID, bookingID, expectedVersion, reason, statusChange{
		to: booking.Cancelled, action: "cancelled", event: EventBookingCancelled, running: running,
	})
	if err != nil {
		return out, err
	}
	err = repository.Queries(tx).InsertReliabilityEvent(ctx, sqlcgen.InsertReliabilityEventParams{
		ID: id.New(id.ReliabilityEvent), ProviderID: providerID, BookingID: pgText(bookingID),
		Kind: provider.ReliabilityCancellation, Weight: provider.ReliabilityWeights[provider.ReliabilityCancellation],
		Now: repository.Timestamptz(s.d.Clock.Now()),
	})
	if err != nil {
		return out, fmt.Errorf("insert reliability event: %w", err)
	}
	return out, emitReliabilityChanged(ctx, tx, s.d.Outbox, providerID)
}

func (s *BookingService) endByDesk(ctx context.Context, tx pgx.Tx, c Caller, providerID, bookingID string, expectedVersion int, reason string, ch statusChange) (BookingView, error) {
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	b, by, err := s.deskBooking(ctx, tx, c, providerID, bookingID, now)
	if err != nil {
		return BookingView{}, err
	}
	if ch.reason, err = cleanReason(reason, true); err != nil {
		return BookingView{}, err
	}
	if ch.to == booking.Cancelled && !cancelOpen(b, by.role, now) && (!ch.running || !now.Before(b.EndAt.Time)) {
		return BookingView{}, errs.New(errs.InvalidTransition)
	}
	if err := s.checkMove(ctx, q, b, ch.to, by.role, expectedVersion); err != nil {
		return BookingView{}, err
	}
	ch.payment, ch.ledger = booking.EndPending(b.PaymentStatus)
	if err := moveBooking(ctx, tx, s.d.Outbox, b, ch, by, now); err != nil {
		return BookingView{}, err
	}
	return s.getBooking(ctx, q, bookingID)
}

func cleanReason(reason string, required bool) (string, error) {
	reason = strings.TrimSpace(reason)
	if required && reason == "" {
		return "", fieldError("reason", "is required")
	}
	if utf8.RuneCountInString(reason) > maxReasonLength {
		return "", fieldError("reason", fmt.Sprintf("must be at most %d characters", maxReasonLength))
	}
	return reason, nil
}

const scopeRequests = "requests"

// ListRequests pages through the requests waiting for the business's answer,
// oldest deadline first (PRV-08).
func (s *BookingService) ListRequests(ctx context.Context, c Caller, providerID, rawCursor string, limit int) (BookingsPage, error) {
	now := s.d.Clock.Now()
	params := sqlcgen.ListApprovalRequestsParams{
		ProviderID: providerID, Now: repository.Timestamptz(now),
		RowLimit: int32(limit + 1), // #nosec G115 -- limit is at most 50
	}
	if rawCursor != "" {
		var pos bookingCursor
		if err := s.d.Cursors.Decode(rawCursor, &pos); err != nil || pos.Scope != scopeRequests {
			return BookingsPage{}, fieldError("cursor", "invalid or expired")
		}
		params.AfterExpires = repository.Timestamptz(time.UnixMicro(pos.At))
		params.AfterID = pgText(pos.ID)
	}
	out := BookingsPage{Items: []BookingView{}}
	err := inProviderTx(ctx, s.d.DB, c, providerID, DeskOnly, now, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		rows, err := repository.Queries(tx).ListApprovalRequests(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			tok, err := s.d.Cursors.Encode(bookingCursor{Scope: scopeRequests, At: last.ExpiresAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &tok
		}
		for _, r := range rows {
			v, err := bookingView(sqlcgen.GetBookingRow(r), now)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, v)
		}
		return nil
	})
	return out, err
}
