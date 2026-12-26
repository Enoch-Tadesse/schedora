package usecase

import (
	"context"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// ClaimCodeView is a new claim code, shown once (PRV-07).
type ClaimCodeView struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// claimCodeTries is how often a code that is live elsewhere is drawn again.
const claimCodeTries = 5

// CreateClaimCode issues a code for a walk-in nobody has claimed; it replaces
// the profile's earlier codes (S07-T04).
func (s *BookingService) CreateClaimCode(ctx context.Context, c Caller, providerID, attendeeID string) (ClaimCodeView, error) {
	var out ClaimCodeView
	now := s.d.Clock.Now()
	err := inProviderTx(ctx, s.d.DB, c, providerID, DeskOnly, now, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		q := repository.Queries(tx)
		if _, err := q.LockUnclaimedWalkIn(ctx, sqlcgen.LockUnclaimedWalkInParams{ID: attendeeID, ProviderID: providerID}); err != nil {
			return notFoundOr(err)
		}
		if err := q.EndClaimCodes(ctx, sqlcgen.EndClaimCodesParams{AttendeeID: attendeeID, Now: repository.Timestamptz(now)}); err != nil {
			return err
		}
		for range claimCodeTries {
			code, salt, hash, err := auth.GenerateClaimCode()
			if err != nil {
				return err
			}
			taken, err := repository.ClaimCodeLive(ctx, tx, code, now)
			if err != nil {
				return err
			}
			if taken {
				continue
			}
			expires := now.Add(booking.ClaimCodeTTL)
			out = ClaimCodeView{Code: code, ExpiresAt: expires.UTC()}
			return q.InsertClaimCode(ctx, sqlcgen.InsertClaimCodeParams{
				ID: repository.MustUUIDBytes(id.NewUUIDBytes()), AttendeeID: attendeeID, ProviderID: providerID,
				CodeHash: hash, Salt: salt, CreatedByUserID: c.UserID,
				Now: repository.Timestamptz(now), ExpiresAt: repository.Timestamptz(expires),
			})
		}
		return errors.New("usecase: no free claim code")
	})
	return out, err
}

var claimCodePattern = regexp.MustCompile(`^[0-9]{6}$`)

// Claim gives the customer the walk-in profile behind a code, with all its
// bookings (S07-T04). Wrong, expired, used and locked codes look the same.
func (s *BookingService) Claim(ctx context.Context, customerID, code string) (AttendeeView, error) {
	if !claimCodePattern.MatchString(code) {
		return AttendeeView{}, fieldError("code", "must be 6 digits")
	}
	var out AttendeeView
	missed := false
	now := s.d.Clock.Now()
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: customerID}
	err := s.d.DB.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		missed = false
		q := repository.Queries(tx)
		// One claim at a time per customer, so guesses in parallel are all
		// counted, and none of their own bookings slips past the overlap check.
		if err := q.LockCustomer(ctx, customerID); err != nil {
			return err
		}
		misses, err := q.CountClaimMisses(ctx, sqlcgen.CountClaimMissesParams{
			UserID: customerID, Since: repository.Timestamptz(now.Add(-booking.ClaimCodeTTL)),
		})
		if err != nil {
			return err
		}
		if misses >= booking.MaxClaimMisses {
			return errs.New(errs.NotFound)
		}
		ref, err := repository.LookupClaimCode(ctx, tx, code, now)
		if isNotFound(err) {
			missed = true // commit the miss, then answer 404
			return q.InsertClaimMiss(ctx, sqlcgen.InsertClaimMissParams{
				ID: repository.MustUUIDBytes(id.NewUUIDBytes()), UserID: customerID, Now: repository.Timestamptz(now),
			})
		}
		if err != nil {
			return err
		}
		if err := takeWalkIn(ctx, tx, customerID, ref, now); err != nil {
			return err
		}
		out, err = claimedAttendee(ctx, q, customerID, ref.AttendeeID)
		return err
	})
	if err == nil && missed {
		err = errs.New(errs.NotFound)
	}
	return out, err
}

func takeWalkIn(ctx context.Context, tx pgx.Tx, customerID string, ref repository.ClaimCodeRef, now time.Time) error {
	q := repository.Queries(tx)
	at := repository.Timestamptz(now)
	err := repository.InProviderScope(ctx, tx, customerID, ref.ProviderID, func() error {
		// The profile row first: the desk holds it while it books or issues a code.
		if _, err := q.LockUnclaimedWalkIn(ctx, sqlcgen.LockUnclaimedWalkInParams{ID: ref.AttendeeID, ProviderID: ref.ProviderID}); err != nil {
			return notFoundOr(err)
		}
		n, err := q.UseClaimCode(ctx, sqlcgen.UseClaimCodeParams{ID: ref.ClaimID, Now: at})
		if err != nil {
			return err
		}
		if n == 0 {
			return errs.New(errs.NotFound)
		}
		if err := q.ClaimWalkIn(ctx, sqlcgen.ClaimWalkInParams{ID: ref.AttendeeID, UserID: customerID, Now: at}); err != nil {
			return err
		}
		return q.ClaimWalkInBookings(ctx, sqlcgen.ClaimWalkInBookingsParams{AttendeeID: ref.AttendeeID, UserID: customerID, Now: at})
	})
	if constraint, ok := repository.IsKind(err, repository.KindExclusion); ok && constraint == constraintAttendeeOverlap {
		return errs.New(errs.AttendeeOverlap)
	}
	if err != nil {
		return err
	}
	// The constraint compares one profile with itself; the customer is the same
	// person under their own profile.
	other, err := q.FindClaimConflict(ctx, sqlcgen.FindClaimConflictParams{AttendeeID: ref.AttendeeID, UserID: customerID, Now: at})
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	return attendeeOverlap(other)
}

func claimedAttendee(ctx context.Context, q *sqlcgen.Queries, customerID, attendeeID string) (AttendeeView, error) {
	rows, err := q.ListBookableAttendees(ctx, customerID)
	if err != nil {
		return AttendeeView{}, err
	}
	for _, r := range rows {
		if r.ID == attendeeID {
			return attendeeView(r), nil
		}
	}
	return AttendeeView{}, errs.New(errs.NotFound)
}
