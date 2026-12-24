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

// CancellationView is the free-cancellation rule of a quote.
type CancellationView struct {
	CutoffAt        time.Time `json:"cutoff_at"`
	LateConsequence string    `json:"late_consequence"`
}

// QuoteView is the TSP §4.5 Quote.
type QuoteView struct {
	PolicyVersionID   string           `json:"policy_version_id"`
	Price             MoneyView        `json:"price"`
	OptionsTotal      MoneyView        `json:"options_total"`
	Total             MoneyView        `json:"total"`
	Deposit           MoneyView        `json:"deposit"`
	Balance           MoneyView        `json:"balance"`
	Appointment       RangeView        `json:"appointment"`
	StaffBlocked      RangeView        `json:"staff_blocked"`
	Cancellation      CancellationView `json:"cancellation"`
	RescheduleLimit   int              `json:"reschedule_limit"`
	BookingMode       string           `json:"booking_mode"`
	DepositDeadlineAt *time.Time       `json:"deposit_deadline_at,omitempty"`
	ExpiresAt         *time.Time       `json:"expires_at,omitempty"`
}

// Quote prices a request and runs every check of a booking except the insert
// (S06-T05), so the customer learns about limits before confirming. It takes
// no locks and holds nothing.
func (s *BookingService) Quote(ctx context.Context, customerID string, r BookingRequest) (QuoteView, error) {
	if err := r.normalize(); err != nil {
		return QuoteView{}, err
	}
	lim, err := s.Limits(ctx)
	if err != nil {
		return QuoteView{}, err
	}
	var out QuoteView
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: customerID}
	err = s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		p, err := s.plan(ctx, tx, customerID, r, nil, lim)
		if err != nil {
			return err
		}
		if err := s.checkCalendar(ctx, tx, customerID, &p); err != nil {
			return err
		}
		out = p.quote()
		return nil
	})
	return out, err
}

// checkCalendar predicts the outcome of the insert: working time, a free staff
// member and a free attendee. Only the constraints decide a real booking.
func (s *BookingService) checkCalendar(ctx context.Context, tx pgx.Tx, customerID string, p *bookingPlan) error {
	q := repository.Queries(tx)
	covered, err := p.workingTimeCovers(ctx, q, p.candidates)
	if err != nil {
		return err
	}
	working := slices.DeleteFunc(slices.Clone(p.candidates), func(sid string) bool { return !covered[sid] })
	if len(working) == 0 {
		return errs.New(errs.OutsideWorkingHours)
	}
	busy, err := activeBookingRanges(ctx, tx, p.prov.ID, working, p.blocked.Start, p.blocked.End, p.now)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(working, func(sid string) bool {
		return !slices.ContainsFunc(busy[sid], func(b availability.Range) bool { return b.Overlaps(p.blocked) })
	}) {
		return errs.New(errs.SlotUnavailable)
	}
	if !p.attendee.OverlapKey.Valid {
		return nil
	}
	other, err := q.FindOverlappingAttendeeBooking(ctx, p.attendeeOverlapParams(customerID))
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return attendeeOverlap(other)
}

func (p *bookingPlan) attendeeOverlapParams(customerID string) sqlcgen.FindOverlappingAttendeeBookingParams {
	return sqlcgen.FindOverlappingAttendeeBookingParams{
		OverlapKey: p.attendee.OverlapKey.String, CustomerID: customerID, Now: repository.Timestamptz(p.now),
		RangeStart: repository.Timestamptz(p.appointment.Start), RangeEnd: repository.Timestamptz(p.appointment.End),
	}
}

// attendeeOverlap links the customer's other booking when it is known.
func attendeeOverlap(bookingID string) error {
	e := errs.New(errs.AttendeeOverlap)
	if bookingID == "" {
		return e
	}
	return e.WithDetails(map[string]any{"booking_id": bookingID})
}

func (p *bookingPlan) quote() QuoteView {
	money := func(minor int64) MoneyView { return MoneyView{AmountMinor: minor, Currency: p.svc.Currency} }
	out := QuoteView{
		PolicyVersionID: p.policyID,
		Price:           money(p.price.ServiceMinor),
		OptionsTotal:    money(p.price.OptionsMinor),
		Total:           money(p.price.TotalMinor),
		Deposit:         money(p.price.DepositMinor),
		Balance:         money(p.price.BalanceMinor),
		Appointment:     RangeView{Start: p.appointment.Start.UTC(), End: p.appointment.End.UTC()},
		StaffBlocked:    RangeView{Start: p.blocked.Start.UTC(), End: p.blocked.End.UTC()},
		Cancellation: CancellationView{
			CutoffAt:        booking.CancellationCutoff(p.appointment.Start, p.policy.CancellationCutoffHours).UTC(),
			LateConsequence: p.policy.LateCancelConsequence,
		},
		RescheduleLimit: p.policy.RescheduleLimit,
		BookingMode:     p.prov.BookingMode,
		ExpiresAt:       utcPtr(p.expiresAt()),
	}
	if p.terms.DepositRequired {
		w := p.window
		w.Hold = p.terms.DepositWindow
		deadline, _ := w.ExpiresAt(p.appointment.Start)
		out.DepositDeadlineAt = utcPtr(&deadline)
	}
	return out
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
