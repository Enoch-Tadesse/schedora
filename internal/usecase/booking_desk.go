package usecase

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	domainauth "github.com/schedora/schedora/internal/domain/auth"
	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/provider"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// DeskBookingRequest is a walk-in or phone booking. The attendee is either
// someone the business knows (AttendeeID) or a new name.
type DeskBookingRequest struct {
	ServiceID       string
	AddedServiceIDs []string
	OptionIDs       []string
	StaffID         string // empty: any available staff
	Start           time.Time
	AttendeeID      string
	DisplayName     string
	Phone           string
	OverrideReason  string
}

// DeskBookingView is the answer to a desk booking.
type DeskBookingView struct {
	Booking BookingView `json:"booking"`
	// DuplicateWarning says that a new walk-in's phone was already known here.
	DuplicateWarning bool `json:"duplicate_warning"`
}

func (r *DeskBookingRequest) validate() error {
	p := provider.NewProblems()
	r.DisplayName, r.Phone = strings.TrimSpace(r.DisplayName), strings.TrimSpace(r.Phone)
	switch {
	case r.AttendeeID != "" && (r.DisplayName != "" || r.Phone != ""):
		p.Add("attendee", "must be either attendee_id or a new name")
	case r.AttendeeID == "":
		name, ok := domainauth.ValidateDisplayName(r.DisplayName)
		if !ok {
			p.Add("attendee.display_name", "must be 1 to 80 characters")
		}
		r.DisplayName = name
		if r.Phone != "" {
			phone, ok := domainauth.NormalizePhoneE164(r.Phone)
			if !ok {
				p.Add("attendee.phone_e164", "must be a valid Ethiopian or E.164 phone number")
			}
			r.Phone = phone
		}
	}
	if r.ServiceID == "" {
		p.Add("service_id", "is required")
	}
	r.OverrideReason = strings.TrimSpace(r.OverrideReason)
	if utf8.RuneCountInString(r.OverrideReason) > booking.MaxOverrideReasonLength {
		p.Add("override_reason", fmt.Sprintf("must be at most %d characters", booking.MaxOverrideReasonLength))
	}
	if !p.Empty() {
		return invalid(p)
	}
	return nil
}

// CreateByDesk books for a walk-in or a caller (S07-T03) with the engine of
// customer bookings and the desk's own terms. tx runs in the provider scope.
func (s *BookingService) CreateByDesk(ctx context.Context, tx pgx.Tx, c Caller, providerID string, r DeskBookingRequest, lim BookingLimits) (DeskBookingView, error) {
	var out DeskBookingView
	now := s.d.Clock.Now()
	m, err := resolveMember(ctx, tx, c, providerID, DeskOnly, now)
	if errors.Is(err, errMFANeeded) {
		err = errs.New(errs.MFARequired)
	}
	if err != nil {
		return out, err
	}
	if err := r.validate(); err != nil {
		return out, err
	}
	p := bookingPlan{now: now, by: creator{role: booking.Actor(m.Role), desk: true, overrideReason: r.OverrideReason}}
	q := repository.Queries(tx)
	if r.AttendeeID == "" {
		if out.DuplicateWarning, err = s.addWalkIn(ctx, q, &p, providerID, r); err != nil {
			return out, err
		}
	} else if err := findDeskAttendee(ctx, q, &p, providerID, r.AttendeeID); err != nil {
		return out, err
	}

	req := BookingRequest{
		ProviderID: providerID, ServiceID: r.ServiceID, AddedServiceIDs: r.AddedServiceIDs, OptionIDs: r.OptionIDs, StaffID: r.StaffID,
		Start: r.Start, AttendeeID: p.attendee.ID,
	}
	if err := req.normalize(); err != nil {
		return out, err
	}
	if _, err := q.LockBookingProvider(ctx, providerID); err != nil {
		return out, notFoundOr(err)
	}
	if err := p.loadOffer(ctx, tx, c.UserID, req); err != nil {
		return out, err
	}
	// The desk takes payment itself: p.terms stays empty, so the booking is
	// confirmed and asks for no deposit.
	p.price.DepositMinor, p.price.BalanceMinor = 0, p.price.TotalMinor
	if problem := booking.CheckDeskTime(p.appointment.Start, p.appointment.End, now); problem != "" {
		return out, fieldError("start", problem)
	}
	bookingID, err := s.place(ctx, tx, c, &p, lim)
	if err != nil {
		return out, err
	}
	out.Booking, err = s.getBooking(ctx, q, bookingID)
	return out, err
}

// duplicateWindow is how far back people booked here count as known.
func duplicateWindow(now time.Time) pgtype.Timestamptz {
	return repository.Timestamptz(now.AddDate(0, -12, 0))
}

// addWalkIn creates the profile of someone new. Its overlap_key is NULL, so
// two walk-ins sharing a phone never conflict (AC-045).
func (s *BookingService) addWalkIn(ctx context.Context, q *sqlcgen.Queries, p *bookingPlan, providerID string, r DeskBookingRequest) (known bool, err error) {
	if r.Phone != "" {
		if known, err = q.ProviderKnowsPhone(ctx, sqlcgen.ProviderKnowsPhoneParams{
			ProviderID: providerID, Phone: r.Phone, Since: duplicateWindow(p.now),
		}); err != nil {
			return false, err
		}
	}
	p.attendee = sqlcgen.GetBookableAttendeeRow{ID: id.New(id.AttendeeProfile), Kind: "walk_in", DisplayName: r.DisplayName}
	return known, q.InsertWalkIn(ctx, sqlcgen.InsertWalkInParams{
		ID: p.attendee.ID, DisplayName: r.DisplayName, PhoneE164: repository.OptionalText(r.Phone),
		ProviderID: providerID, Now: repository.Timestamptz(p.now),
	})
}

func findDeskAttendee(ctx context.Context, q *sqlcgen.Queries, p *bookingPlan, providerID, attendeeID string) error {
	_, err := q.ShareWalkIn(ctx, sqlcgen.ShareWalkInParams{ID: attendeeID, ProviderID: providerID})
	if err != nil && !isNotFound(err) {
		return err
	}
	row, err := q.GetDeskAttendee(ctx, sqlcgen.GetDeskAttendeeParams{ID: attendeeID, ProviderID: providerID})
	if err != nil {
		return notFoundOr(err)
	}
	p.attendee = sqlcgen.GetBookableAttendeeRow{ID: row.ID, Kind: row.Kind, DisplayName: row.DisplayName, OverlapKey: row.OverlapKey}
	p.by.accountID = row.AccountID
	return nil
}

// DeskAttendeeView is a person the business has booked before.
type DeskAttendeeView struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	DisplayName   string  `json:"display_name"`
	PhoneE164     *string `json:"phone_e164"`
	PhoneVerified bool    `json:"phone_verified"`
}

// Attendee search limits.
const (
	minAttendeeQuery  = 2
	maxAttendeeQuery  = 80
	attendeeResults   = 10
	minPhoneQueryDigs = 3
)

// SearchAttendees finds people of this business by name or phone (PRV-06).
func (s *BookingService) SearchAttendees(ctx context.Context, c Caller, providerID, query string) ([]DeskAttendeeView, error) {
	query = strings.TrimSpace(query)
	out := []DeskAttendeeView{}
	now := s.d.Clock.Now()
	err := inProviderTx(ctx, s.d.DB, c, providerID, DeskOnly, now, func(ctx context.Context, tx pgx.Tx, _ Member) error {
		if n := utf8.RuneCountInString(query); n < minAttendeeQuery || n > maxAttendeeQuery {
			return fieldError("q", fmt.Sprintf("must be %d to %d characters", minAttendeeQuery, maxAttendeeQuery))
		}
		digits, phone := phoneQuery(query)
		rows, err := repository.Queries(tx).SearchProviderAttendees(ctx, sqlcgen.SearchProviderAttendeesParams{
			ProviderID: providerID, Since: duplicateWindow(now), Name: query, Digits: digits, Phone: phone, RowLimit: attendeeResults,
		})
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, DeskAttendeeView{
				ID: r.ID, Kind: r.Kind, DisplayName: r.DisplayName,
				PhoneE164: nonEmpty(r.PhoneE164.String), PhoneVerified: r.PhoneVerified,
			})
		}
		return nil
	})
	return out, err
}

// phoneQuery returns the digits to look for in stored E.164 numbers, and the
// whole number when the query is one. "0911" finds +251911...
func phoneQuery(query string) (digits, phone string) {
	if full, ok := domainauth.NormalizePhoneE164(query); ok {
		return full, full
	}
	cleaned := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", "+", "").Replace(query)
	if strings.Trim(cleaned, "0123456789") != "" {
		return "", ""
	}
	cleaned = strings.TrimPrefix(cleaned, "0")
	if len(cleaned) < minPhoneQueryDigs {
		return "", ""
	}
	return cleaned, ""
}
