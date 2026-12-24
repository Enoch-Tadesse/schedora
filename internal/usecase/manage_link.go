package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// ManageLink is the booking behind a manage-link token (TSP §4.7).
type ManageLink struct {
	ref   repository.ManageTokenRef
	token string
}

// ActorID names the link in idempotency keys.
func (l ManageLink) ActorID() string { return "mlt:" + l.ref.TokenID.String() }

// Scope limits a transaction to the one booking.
func (l ManageLink) Scope() repository.Scope {
	return repository.Scope{Kind: repository.ScopeToken, BookingID: l.ref.BookingID}
}

// NextURL is the link that replaces this one once a reschedule with this
// idempotency key succeeds.
func (s *BookingService) NextURL(l ManageLink, idempotencyKey string) string {
	token, _ := auth.NextOpaqueToken(l.token, idempotencyKey)
	return strings.TrimRight(s.d.WebBaseURL, "/") + "/m/" + url.PathEscape(token)
}

// ManagedBookingView is the TSP §4.7 ManagedBooking: what anyone with the link
// may see. No phone numbers, payment details or IDs.
type ManagedBookingView struct {
	Version           int             `json:"version"`
	Status            booking.Status  `json:"status"`
	AttendeeFirstName string          `json:"attendee_first_name"`
	ServiceName       string          `json:"service_name"`
	Appointment       RangeView       `json:"appointment"`
	TimeZone          string          `json:"time_zone"`
	ProviderName      string          `json:"provider_name"`
	Landmark          string          `json:"landmark"`
	Location          ManagedLocation `json:"location"`
	CutoffAt          time.Time       `json:"cancellation_cutoff_at"`
	FreeCancelUntil   *time.Time      `json:"free_cancel_until"`
	ReschedulesLeft   int             `json:"reschedules_left"`
	// NewManageURL is set by the delivery layer after a reschedule, so that the
	// stored idempotent response holds no live link.
	NewManageURL string `json:"new_manage_url,omitempty"`
}

// ManagedLocation is a pin on the map.
type ManagedLocation struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

// ResolveManageLink finds the booking of a token, or returns 404. It does not
// say whether the link still works: a replayed request must get its original
// answer from a link that request used up.
func (s *BookingService) ResolveManageLink(ctx context.Context, token string) (ManageLink, error) {
	l := ManageLink{token: token}
	err := s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopePublic}, func(ctx context.Context, tx pgx.Tx) (err error) {
		l.ref, err = repository.LookupManageToken(ctx, tx, auth.HashToken(token))
		return notFoundOr(err)
	})
	return l, err
}

// checkLive returns 410 for a used or expired token. Writes call it with the
// booking locked, so that of two actions through one link only one counts.
func (s *BookingService) checkLive(ctx context.Context, q *sqlcgen.Queries, l ManageLink) error {
	t, err := q.GetManageToken(ctx, l.ref.TokenID)
	if err != nil {
		return notFoundOr(err)
	}
	if t.ConsumedAt.Valid || !s.d.Clock.Now().Before(t.ExpiresAt.Time) {
		return errs.New(errs.ManageLinkExpired)
	}
	return nil
}

// withLink runs a read through a live link.
func (s *BookingService) withLink(ctx context.Context, l ManageLink, fn func(ctx context.Context, q *sqlcgen.Queries) error) error {
	return s.d.DB.InTx(ctx, l.Scope(), func(ctx context.Context, tx pgx.Tx) error {
		q := repository.Queries(tx)
		if err := s.checkLive(ctx, q, l); err != nil {
			return err
		}
		return fn(ctx, q)
	})
}

// ManagedBooking shows the booking behind a link. Looking does not use it up.
func (s *BookingService) ManagedBooking(ctx context.Context, l ManageLink) (ManagedBookingView, error) {
	var out ManagedBookingView
	err := s.withLink(ctx, l, func(ctx context.Context, q *sqlcgen.Queries) (err error) {
		out, err = s.managedBooking(ctx, q, l)
		return err
	})
	return out, err
}

func (s *BookingService) managedBooking(ctx context.Context, q *sqlcgen.Queries, l ManageLink) (ManagedBookingView, error) {
	r, err := q.GetManagedBooking(ctx, l.ref.BookingID)
	if err != nil {
		return ManagedBookingView{}, notFoundOr(err)
	}
	var snap booking.Snapshot
	if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
		return ManagedBookingView{}, fmt.Errorf("decode snapshot of %s: %w", l.ref.BookingID, err)
	}
	var op booking.Operational
	if err := json.Unmarshal(r.Operational, &op); err != nil {
		return ManagedBookingView{}, fmt.Errorf("decode operational data of %s: %w", l.ref.BookingID, err)
	}
	first, _, _ := strings.Cut(strings.TrimSpace(r.AttendeeName), " ")
	return ManagedBookingView{
		Version:           int(r.Version),
		Status:            booking.EffectiveStatus(booking.Status(r.Status), optionalTime(r.ExpiresAt), s.d.Clock.Now()),
		AttendeeFirstName: first,
		ServiceName:       snap.ServiceName,
		Appointment:       RangeView{Start: r.StartAt.Time.UTC(), End: r.EndAt.Time.UTC()},
		TimeZone:          op.TimeZone,
		ProviderName:      op.ProviderName,
		Landmark:          op.Landmark,
		Location:          ManagedLocation{Lat: op.Lat, Lng: op.Lng},
		CutoffAt:          booking.CancellationCutoff(r.StartAt.Time, snap.Policy.CancellationCutoffHours).UTC(),
		FreeCancelUntil:   optionalTime(r.FreeCancelUntil),
		ReschedulesLeft:   max(0, snap.Policy.RescheduleLimit-int(r.RescheduleCount)),
	}, nil
}

// ManagedPreviewCancel says what cancelling through the link would cost.
func (s *BookingService) ManagedPreviewCancel(ctx context.Context, l ManageLink) (CancellationPreview, error) {
	var out CancellationPreview
	err := s.withLink(ctx, l, func(ctx context.Context, q *sqlcgen.Queries) error {
		now := s.d.Clock.Now()
		b, err := lockBooking(ctx, q, l.ref.BookingID, now)
		if err != nil {
			return err
		}
		out, err = b.cancellationPreview(now)
		return err
	})
	return out, err
}

// ManagedAvailability is the availability query for moving the booking: the
// booked service and options with the current staff member, or with anyone.
func (s *BookingService) ManagedAvailability(ctx context.Context, l ManageLink, anyStaff bool) (AvailabilityQuery, error) {
	var out AvailabilityQuery
	err := s.withLink(ctx, l, func(ctx context.Context, q *sqlcgen.Queries) error {
		b, err := lockBooking(ctx, q, l.ref.BookingID, s.d.Clock.Now())
		if err != nil {
			return err
		}
		out = AvailabilityQuery{ProviderID: b.ProviderID, ServiceID: b.ServiceID}
		if !anyStaff {
			out.StaffID = b.StaffID
		}
		for _, o := range b.snap.Options {
			out.OptionIDs = append(out.OptionIDs, o.ID)
		}
		return nil
	})
	return out, err
}

// CancelByLink cancels through a manage link inside the idempotency
// transaction (S09-T04). The customer's rules apply; history names the link.
func (s *BookingService) CancelByLink(ctx context.Context, tx pgx.Tx, l ManageLink, requestID string, r CancelRequest) (ManagedBookingView, error) {
	q := repository.Queries(tx)
	now := s.d.Clock.Now()
	b, err := lockBooking(ctx, q, l.ref.BookingID, now)
	if err != nil {
		return ManagedBookingView{}, err
	}
	if err := s.checkLive(ctx, q, l); err != nil {
		return ManagedBookingView{}, err
	}
	if !cancelOpen(b, booking.ActorCustomer, now) {
		return ManagedBookingView{}, errs.New(errs.InvalidTransition)
	}
	if int(b.Version) != r.ExpectedVersion {
		return ManagedBookingView{}, bookingChanged(s.managedBooking(ctx, q, l))
	}
	r.Reason = ""
	by := actorInfo{role: booking.ActorManageLink, requestID: requestID}
	if err := s.cancelAsCustomer(ctx, tx, b, r, by, now); err != nil {
		return ManagedBookingView{}, err
	}
	return s.managedBooking(ctx, q, l)
}

// RescheduleByLink moves the booking through a manage link. The link is used
// up; NextURL gives the one that replaces it.
func (s *BookingService) RescheduleByLink(ctx context.Context, tx pgx.Tx, l ManageLink, requestID, idempotencyKey string, r RescheduleRequest, lim BookingLimits) (ManagedBookingView, error) {
	q := repository.Queries(tx)
	if err := s.checkLive(ctx, q, l); err != nil {
		return ManagedBookingView{}, err
	}
	place, err := q.GetBookingPlace(ctx, l.ref.BookingID)
	if err != nil {
		return ManagedBookingView{}, notFoundOr(err)
	}
	r.Reason, r.OverrideReason = "", ""
	_, hash := auth.NextOpaqueToken(l.token, idempotencyKey)
	err = s.relocate(ctx, tx, relocation{
		RescheduleRequest: r, place: place, quiet: lim.Quiet, tokenHash: hash, back: l.Scope(),
		by: actorInfo{role: booking.ActorManageLink, requestID: requestID},
	})
	if errors.Is(err, errStaleBooking) {
		// Another action through this link may have won: then it is used up.
		if err := s.checkLive(ctx, q, l); err != nil {
			return ManagedBookingView{}, err
		}
		return ManagedBookingView{}, bookingChanged(s.managedBooking(ctx, q, l))
	}
	if err != nil {
		return ManagedBookingView{}, err
	}
	return s.managedBooking(ctx, q, l)
}
