package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/booking"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// BookingView is the TSP §4.6 Booking.
type BookingView struct {
	ID            string              `json:"id"`
	Version       int                 `json:"version"`
	Status        booking.Status      `json:"status"`
	Provider      BookingProviderView `json:"provider"`
	Staff         NamedView           `json:"staff"`
	Service       BookingServiceView  `json:"service"`
	Attendee      NamedView           `json:"attendee"`
	Appointment   RangeView           `json:"appointment"`
	TimeZone      string              `json:"time_zone"`
	Location      BookingLocationView `json:"location"`
	Snapshot      BookingSnapshotView `json:"snapshot"`
	Policy        BookingPolicyView   `json:"policy"`
	PaymentStatus string              `json:"payment_status"`
	Balance       MoneyView           `json:"balance"`
	ExpiresAt     *time.Time          `json:"expires_at"`
	StatusReason  *string             `json:"status_reason"`
	// AwaitingApproval tells a request the business still has to answer from
	// one that only waits for its deposit.
	AwaitingApproval bool       `json:"awaiting_approval"`
	ArrivedAt        *time.Time `json:"arrived_at"`
	// DisputeUntil is set while the booking carries a penalty: until then the
	// customer may dispute it, afterwards it is final.
	DisputeUntil *time.Time `json:"dispute_until"`
	OpenReport   bool       `json:"open_report"`
	OpenDispute  bool       `json:"open_dispute"`
	ArrivalNotes *string    `json:"arrival_notes"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

// BookingProviderView is the business of a booking.
type BookingProviderView struct {
	ID                string `json:"id"`
	Slug              string `json:"slug"`
	Name              string `json:"name"`
	BusinessPhoneE164 string `json:"business_phone_e164"`
}

// NamedView is an ID with a display name.
type NamedView struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// BookingServiceView is the booked service as it was named at booking time.
type BookingServiceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Sensitive bool   `json:"sensitive"`
	// AddedIDs are the other services of the visit; Name names them all.
	AddedIDs []string `json:"added_ids"`
}

// BookingLocationView is where the appointment happens.
type BookingLocationView struct {
	Lat      float64 `json:"lat"`
	Lng      float64 `json:"lng"`
	Landmark string  `json:"landmark"`
	SubCity  string  `json:"sub_city"`
	Woreda   *string `json:"woreda"`
}

// BookingOptionView is one booked option.
type BookingOptionView struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	ExtraMinutes int       `json:"extra_minutes"`
	ExtraPrice   MoneyView `json:"extra_price"`
}

// BookingSnapshotView is the commercial part of the snapshot.
type BookingSnapshotView struct {
	Price           MoneyView           `json:"price"`
	Options         []BookingOptionView `json:"options"`
	Total           MoneyView           `json:"total"`
	Deposit         MoneyView           `json:"deposit"`
	DurationMinutes int                 `json:"duration_minutes"`
}

// BookingPolicyView is the accepted policy applied to this booking.
type BookingPolicyView struct {
	CancellationCutoffAt time.Time `json:"cancellation_cutoff_at"`
	// FreeCancelUntil is set after the business moved the booking: until then
	// cancelling is free whatever the cutoff says.
	FreeCancelUntil *time.Time `json:"free_cancel_until"`
	LateConsequence string     `json:"late_consequence"`
	RescheduleLimit int        `json:"reschedule_limit"`
	ReschedulesLeft int        `json:"reschedules_left"`
}

// BookingsPage is a page of bookings.
type BookingsPage struct {
	Items      []BookingView `json:"items"`
	NextCursor *string       `json:"next_cursor"`
}

// HistoryEntryView is the TSP §4.6 HistoryEntry.
type HistoryEntryView struct {
	ID               string          `json:"id"`
	Action           string          `json:"action"`
	ActorRole        string          `json:"actor_role"`
	ActorDisplayName string          `json:"actor_display_name"`
	Reason           *string         `json:"reason"`
	Before           json.RawMessage `json:"before"`
	After            json.RawMessage `json:"after"`
	CreatedAt        time.Time       `json:"created_at"`
}

// HistoryPage is a page of history entries, newest first.
type HistoryPage struct {
	Items      []HistoryEntryView `json:"items"`
	NextCursor *string            `json:"next_cursor"`
}

// Booking list scopes.
const (
	ScopeUpcoming = "upcoming"
	ScopePast     = "past"
)

type bookingCursor struct {
	Scope string `json:"s"`
	At    int64  `json:"t"` // microseconds, the precision PostgreSQL stores
	ID    string `json:"i"`
}

func bookingView(r sqlcgen.GetBookingRow, now time.Time) (BookingView, error) {
	var snap booking.Snapshot
	if err := json.Unmarshal(r.Snapshot, &snap); err != nil {
		return BookingView{}, fmt.Errorf("decode snapshot of %s: %w", r.ID, err)
	}
	var op booking.Operational
	if err := json.Unmarshal(r.Operational, &op); err != nil {
		return BookingView{}, fmt.Errorf("decode operational data of %s: %w", r.ID, err)
	}
	money := func(minor int64) MoneyView { return MoneyView{AmountMinor: minor, Currency: snap.Currency} }

	var expiresAt *time.Time
	if r.ExpiresAt.Valid {
		expiresAt = utcPtr(&r.ExpiresAt.Time)
	}
	status := booking.EffectiveStatus(booking.Status(r.Status), expiresAt, now)
	payment := r.PaymentStatus
	if status != booking.Status(r.Status) {
		payment, _ = booking.EndPending(payment)
	}
	if status != booking.Pending {
		expiresAt = nil
	}
	options := make([]BookingOptionView, len(snap.Options))
	for i, o := range snap.Options {
		options[i] = BookingOptionView{ID: o.ID, Name: o.Name, ExtraMinutes: o.ExtraMinutes, ExtraPrice: money(o.ExtraPriceMinor)}
	}
	// A waived deposit is paid at the business with the rest.
	balance := snap.TotalMinor - snap.DepositMinor
	if payment == booking.PaymentWaived {
		balance = snap.TotalMinor
	}
	var disputeUntil *time.Time
	if r.PenaltyAppliedAt.Valid && (status == booking.NoShow || status == booking.Cancelled) {
		until := booking.DisputeUntil(r.PenaltyAppliedAt.Time)
		disputeUntil = utcPtr(&until)
	}
	return BookingView{
		ID:       r.ID,
		Version:  int(r.Version),
		Status:   status,
		Provider: BookingProviderView{ID: r.ProviderID, Slug: r.ProviderSlug, Name: op.ProviderName, BusinessPhoneE164: r.BusinessPhoneE164},
		Staff:    NamedView{ID: r.StaffID, DisplayName: op.StaffName},
		Service:  BookingServiceView{ID: r.ServiceID, Name: snap.ServiceName, Sensitive: snap.Sensitive, AddedIDs: r.AddedServiceIds},
		Attendee: NamedView{ID: r.AttendeeID, DisplayName: r.AttendeeName},
		Appointment: RangeView{
			Start: r.StartAt.Time.UTC(), End: r.EndAt.Time.UTC(),
		},
		TimeZone: op.TimeZone,
		Location: BookingLocationView{Lat: op.Lat, Lng: op.Lng, Landmark: op.Landmark, SubCity: op.SubCity, Woreda: nonEmpty(op.Woreda)},
		Snapshot: BookingSnapshotView{
			Price: money(snap.PriceMinor), Options: options, Total: money(snap.TotalMinor),
			Deposit: money(snap.DepositMinor), DurationMinutes: snap.DurationMinutes,
		},
		Policy: BookingPolicyView{
			CancellationCutoffAt: booking.CancellationCutoff(r.StartAt.Time, snap.Policy.CancellationCutoffHours).UTC(),
			FreeCancelUntil:      optionalTime(r.FreeCancelUntil),
			LateConsequence:      snap.Policy.LateCancelConsequence,
			RescheduleLimit:      snap.Policy.RescheduleLimit,
			ReschedulesLeft:      max(0, snap.Policy.RescheduleLimit-int(r.RescheduleCount)),
		},
		PaymentStatus:    payment,
		Balance:          money(balance),
		ExpiresAt:        expiresAt,
		StatusReason:     nonEmpty(r.StatusReason.String),
		AwaitingApproval: booking.AwaitingApproval(status, snap.ApprovalRequired, r.Approved, payment),
		ArrivedAt:        optionalTime(r.ArrivedAt),
		DisputeUntil:     disputeUntil,
		OpenReport:       r.OpenReport,
		OpenDispute:      r.OpenDispute,
		ArrivalNotes:     nonEmpty(op.ArrivalNotes),
		CreatedAt:        r.CreatedAt.Time.UTC(),
		UpdatedAt:        r.UpdatedAt.Time.UTC(),
	}, nil
}

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return utcPtr(&t.Time)
}

func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *BookingService) getBooking(ctx context.Context, q *sqlcgen.Queries, bookingID string) (BookingView, error) {
	row, err := q.GetBooking(ctx, bookingID)
	if err != nil {
		return BookingView{}, notFoundOr(err)
	}
	return bookingView(row, s.d.Clock.Now())
}

// asCustomer runs fn in the customer scope. RLS limits it to bookings of the
// account; S14 extends the policy to guardians of the attendee.
func (s *BookingService) asCustomer(ctx context.Context, customerID string, fn func(ctx context.Context, q *sqlcgen.Queries) error) error {
	return s.d.DB.InTx(ctx, repository.Scope{Kind: repository.ScopeCustomer, UserID: customerID}, func(ctx context.Context, tx pgx.Tx) error {
		return fn(ctx, repository.Queries(tx))
	})
}

// GetBooking returns one of the customer's bookings, or 404.
func (s *BookingService) GetBooking(ctx context.Context, customerID, bookingID string) (BookingView, error) {
	var out BookingView
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) (err error) {
		out, err = s.getBooking(ctx, q, bookingID)
		return err
	})
	return out, err
}

// ListBookings pages through the customer's upcoming or past bookings.
func (s *BookingService) ListBookings(ctx context.Context, customerID, scope, rawCursor string, limit int) (BookingsPage, error) {
	if scope != ScopeUpcoming && scope != ScopePast {
		return BookingsPage{}, fieldError("scope", "must be upcoming or past")
	}
	params := sqlcgen.ListUpcomingBookingsParams{
		CustomerID: customerID,
		Now:        repository.Timestamptz(s.d.Clock.Now()),
		RowLimit:   int32(limit + 1), // #nosec G115 -- limit is at most 50
	}
	if rawCursor != "" {
		var pos bookingCursor
		if err := s.d.Cursors.Decode(rawCursor, &pos); err != nil || pos.Scope != scope {
			return BookingsPage{}, fieldError("cursor", "invalid or expired")
		}
		params.AfterStart = repository.Timestamptz(time.UnixMicro(pos.At))
		params.AfterID = pgText(pos.ID)
	}
	out := BookingsPage{Items: []BookingView{}}
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		var rows []sqlcgen.GetBookingRow
		if scope == ScopeUpcoming {
			list, err := q.ListUpcomingBookings(ctx, params)
			if err != nil {
				return err
			}
			for _, r := range list {
				rows = append(rows, sqlcgen.GetBookingRow(r))
			}
		} else {
			list, err := q.ListPastBookings(ctx, sqlcgen.ListPastBookingsParams(params))
			if err != nil {
				return err
			}
			for _, r := range list {
				rows = append(rows, sqlcgen.GetBookingRow(r))
			}
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			tok, err := s.d.Cursors.Encode(bookingCursor{Scope: scope, At: last.StartAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &tok
		}
		for _, r := range rows {
			v, err := bookingView(r, s.d.Clock.Now())
			if err != nil {
				return err
			}
			out.Items = append(out.Items, v)
		}
		return nil
	})
	return out, err
}

const scopeHistory = "history"

// ListHistory pages through a booking's history, newest first. People at the
// business appear under the business's name, not their own.
func (s *BookingService) ListHistory(ctx context.Context, customerID, bookingID, rawCursor string, limit int) (HistoryPage, error) {
	params := sqlcgen.ListBookingHistoryParams{
		BookingID: bookingID,
		RowLimit:  int32(limit + 1), // #nosec G115 -- limit is at most 50
	}
	if rawCursor != "" {
		var pos bookingCursor
		if err := s.d.Cursors.Decode(rawCursor, &pos); err != nil || pos.Scope != scopeHistory {
			return HistoryPage{}, fieldError("cursor", "invalid or expired")
		}
		params.AfterCreated = repository.Timestamptz(time.UnixMicro(pos.At))
		params.AfterID = pgText(pos.ID)
	}
	out := HistoryPage{Items: []HistoryEntryView{}}
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		b, err := s.getBooking(ctx, q, bookingID)
		if err != nil {
			return err
		}
		rows, err := q.ListBookingHistory(ctx, params)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			tok, err := s.d.Cursors.Encode(bookingCursor{Scope: scopeHistory, At: last.CreatedAt.Time.UnixMicro(), ID: last.ID})
			if err != nil {
				return err
			}
			out.NextCursor = &tok
		}
		me, err := q.GetUserByID(ctx, customerID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			name := actorName(b, r.ActorRole)
			if r.ActorRole == "customer" && r.ActorUserID.String == customerID {
				name = me.DisplayName
			}
			out.Items = append(out.Items, historyView(r, name))
		}
		return nil
	})
	return out, err
}

// actorName names who acted without naming people at the business.
func actorName(b BookingView, role string) string {
	switch role {
	case "customer", "manage_link":
		return b.Attendee.DisplayName
	case "system", "admin":
		return "Schedora"
	default:
		return b.Provider.Name
	}
}

func historyView(r sqlcgen.ListBookingHistoryRow, actor string) HistoryEntryView {
	v := HistoryEntryView{
		ID: r.ID, Action: r.Action, ActorRole: r.ActorRole, ActorDisplayName: actor,
		Reason: nonEmpty(r.Reason.String), After: r.After, CreatedAt: r.CreatedAt.Time.UTC(),
	}
	if len(r.Before) > 0 {
		v.Before = r.Before
	}
	return v
}

// AttendeeView is the TSP §4.3 Attendee: a person the customer can book for.
type AttendeeView struct {
	ID            string         `json:"id"`
	Kind          string         `json:"kind"`
	DisplayName   string         `json:"display_name"`
	Relationship  *string        `json:"relationship"`
	PhoneE164     *string        `json:"phone_e164"`
	PhoneVerified bool           `json:"phone_verified"`
	Guardians     []GuardianView `json:"guardians"` // dependents only (S14)
	CreatedAt     time.Time      `json:"created_at"`
}

// GuardianView is one guardian of a dependent.
type GuardianView struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
}

func attendeeView(r sqlcgen.ListBookableAttendeesRow) AttendeeView {
	return AttendeeView{
		ID: r.ID, Kind: r.Kind, DisplayName: r.DisplayName, Relationship: nonEmpty(r.Relationship.String),
		PhoneE164: nonEmpty(r.PhoneE164.String), PhoneVerified: r.PhoneVerified,
		Guardians: []GuardianView{}, CreatedAt: r.CreatedAt.Time.UTC(),
	}
}

// ListAttendees returns the people the customer can book for, self first.
func (s *BookingService) ListAttendees(ctx context.Context, customerID string) ([]AttendeeView, error) {
	out := []AttendeeView{}
	err := s.asCustomer(ctx, customerID, func(ctx context.Context, q *sqlcgen.Queries) error {
		rows, err := q.ListBookableAttendees(ctx, customerID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			out = append(out, attendeeView(r))
		}
		return nil
	})
	return out, err
}
