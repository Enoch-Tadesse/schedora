package http

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

// Bookings as the business works on them (TSP §4.17).

// ListBookingRequests handles GET /v1/providers/{provider_id}/booking-requests.
func (s *Server) ListBookingRequests(w http.ResponseWriter, r *http.Request, providerID string, params ListBookingRequestsParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	out, err := s.bookings.ListRequests(r.Context(), c, providerID, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// deskWrite runs an idempotent write for an owner or receptionist.
func deskWrite[T any](s *Server, w http.ResponseWriter, r *http.Request, providerID string, fn func(ctx context.Context, tx pgx.Tx, c usecase.Caller, body T) (usecase.BookingView, error)) {
	c, ok := s.deskCaller(w, r, providerID)
	if !ok {
		return
	}
	serveDesk(s, w, r, c, providerID, http.StatusOK, fn)
}

// deskCaller lets owners and receptionists of the business through.
func (s *Server) deskCaller(w http.ResponseWriter, r *http.Request, providerID string) (usecase.Caller, bool) {
	return s.memberCaller(w, r, providerID, usecase.DeskOnly)
}

func (s *Server) memberCaller(w http.ResponseWriter, r *http.Request, providerID string, access usecase.Access) (usecase.Caller, bool) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return c, false
	}
	if err := s.bookings.CheckMember(r.Context(), c, providerID, access); err != nil {
		WriteError(w, r, s.logger, err)
		return c, false
	}
	return c, true
}

func serveDesk[T, V any](s *Server, w http.ResponseWriter, r *http.Request, c usecase.Caller, providerID string, status int, fn func(ctx context.Context, tx pgx.Tx, c usecase.Caller, body T) (V, error)) {
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: providerID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, raw []byte) (int, any, error) {
		var body T
		if err := json.Unmarshal(raw, &body); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := fn(ctx, tx, c, body)
		return status, out, err
	})
}

// ApproveBooking handles POST /v1/providers/{provider_id}/bookings/{booking_id}/approve.
func (s *Server) ApproveBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ ApproveBookingParams) {
	deskWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingVersionRequest) (usecase.BookingView, error) {
		return s.bookings.Approve(ctx, tx, c, providerID, bookingID, b.ExpectedVersion)
	})
}

// DeclineBooking handles POST /v1/providers/{provider_id}/bookings/{booking_id}/decline.
func (s *Server) DeclineBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ DeclineBookingParams) {
	deskWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingReasonRequest) (usecase.BookingView, error) {
		return s.bookings.Decline(ctx, tx, c, providerID, bookingID, b.ExpectedVersion, b.Reason)
	})
}

// CancelProviderBooking handles POST /v1/providers/{provider_id}/bookings/{booking_id}/cancel.
func (s *Server) CancelProviderBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ CancelProviderBookingParams) {
	deskWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingReasonRequest) (usecase.BookingView, error) {
		return s.bookings.CancelByProvider(ctx, tx, c, providerID, bookingID, b.ExpectedVersion, b.Reason)
	})
}

// RescheduleProviderBooking handles POST /v1/providers/{provider_id}/bookings/{booking_id}/reschedule.
func (s *Server) RescheduleProviderBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ RescheduleProviderBookingParams) {
	c, ok := s.deskCaller(w, r, providerID)
	if !ok {
		return
	}
	limits, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	serveDesk(s, w, r, c, providerID, http.StatusOK, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b RescheduleProviderBookingRequest) (usecase.BookingView, error) {
		return s.bookings.RescheduleByProvider(ctx, tx, c, providerID, bookingID, usecase.RescheduleRequest{
			ExpectedVersion: b.ExpectedVersion, Start: b.Start, StaffID: derefString(b.StaffId),
			Reason: b.Reason, OverrideReason: derefString(b.OverrideReason),
		}, limits)
	})
}

// memberWrite runs an idempotent write for any member of the business.
func memberWrite[T any](s *Server, w http.ResponseWriter, r *http.Request, providerID string, fn func(ctx context.Context, tx pgx.Tx, c usecase.Caller, body T) (usecase.BookingView, error)) {
	c, ok := s.memberCaller(w, r, providerID, usecase.AnyMember)
	if !ok {
		return
	}
	serveDesk(s, w, r, c, providerID, http.StatusOK, fn)
}

// RecordArrival handles POST /v1/providers/{provider_id}/bookings/{booking_id}/arrival.
func (s *Server) RecordArrival(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ RecordArrivalParams) {
	memberWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingVersionRequest) (usecase.BookingView, error) {
		return s.bookings.RecordArrival(ctx, tx, c, providerID, bookingID, b.ExpectedVersion)
	})
}

// RecordLateOutcome handles POST /v1/providers/{provider_id}/bookings/{booking_id}/late-outcome.
func (s *Server) RecordLateOutcome(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ RecordLateOutcomeParams) {
	memberWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b LateOutcomeRequest) (usecase.BookingView, error) {
		return s.bookings.LateOutcome(ctx, tx, c, providerID, bookingID, usecase.LateOutcomeRequest{
			ExpectedVersion: b.ExpectedVersion, Outcome: string(b.Outcome), NewEnd: b.NewEnd, Reason: b.Reason,
		})
	})
}

// CompleteBooking handles POST /v1/providers/{provider_id}/bookings/{booking_id}/complete.
func (s *Server) CompleteBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ CompleteBookingParams) {
	memberWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingVersionRequest) (usecase.BookingView, error) {
		return s.bookings.Complete(ctx, tx, c, providerID, bookingID, b.ExpectedVersion)
	})
}

// MarkNoShow handles POST /v1/providers/{provider_id}/bookings/{booking_id}/no-show.
func (s *Server) MarkNoShow(w http.ResponseWriter, r *http.Request, providerID, bookingID string, _ MarkNoShowParams) {
	memberWrite(s, w, r, providerID, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b BookingReasonRequest) (usecase.BookingView, error) {
		return s.bookings.MarkNoShow(ctx, tx, c, providerID, bookingID, b.ExpectedVersion, b.Reason)
	})
}

// walkInLimit is counted per business, after the membership check: a stranger
// must not be able to use it up (TSP §6.3).
var walkInLimit = ratelimit.Limit{Name: "walk_in_create", Capacity: 120, Window: time.Minute}

// CreateProviderBooking handles POST /v1/providers/{provider_id}/bookings.
func (s *Server) CreateProviderBooking(w http.ResponseWriter, r *http.Request, providerID string, _ CreateProviderBookingParams) {
	c, ok := s.deskCaller(w, r, providerID)
	if !ok {
		return
	}
	if s.limiter != nil && !allow(w, r, s.limiter, walkInLimit, providerID, s.logger) {
		return
	}
	limits, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	serveDesk(s, w, r, c, providerID, http.StatusCreated, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b CreateProviderBookingRequest) (usecase.DeskBookingView, error) {
		return s.bookings.CreateByDesk(ctx, tx, c, providerID, usecase.DeskBookingRequest{
			ServiceID: b.ServiceId, AddedServiceIDs: derefStrings(b.AddedServiceIds), OptionIDs: derefStrings(b.OptionIds),
			StaffID: derefString(b.StaffId), Start: b.Start,
			AttendeeID: derefString(b.Attendee.AttendeeId), DisplayName: derefString(b.Attendee.DisplayName),
			Phone: derefString(b.Attendee.PhoneE164), OverrideReason: derefString(b.OverrideReason),
		}, limits)
	})
}

// GetProviderCalendar handles GET /v1/providers/{provider_id}/calendar.
func (s *Server) GetProviderCalendar(w http.ResponseWriter, r *http.Request, providerID string, params GetProviderCalendarParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.Calendar(r.Context(), c, providerID, params.From, params.To, derefString(params.StaffId))
	s.respond(w, r, http.StatusOK, out, err)
}

// GetProviderBooking handles GET /v1/providers/{provider_id}/bookings/{booking_id}.
func (s *Server) GetProviderBooking(w http.ResponseWriter, r *http.Request, providerID, bookingID string) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.ProviderBooking(r.Context(), c, providerID, bookingID)
	s.respond(w, r, http.StatusOK, out, err)
}

// SearchProviderAttendees handles GET /v1/providers/{provider_id}/attendees.
func (s *Server) SearchProviderAttendees(w http.ResponseWriter, r *http.Request, providerID string, params SearchProviderAttendeesParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.SearchAttendees(r.Context(), c, providerID, params.Q)
	s.respond(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

// CreateClaimCode handles POST /v1/providers/{provider_id}/attendees/{attendee_id}/claim-codes.
func (s *Server) CreateClaimCode(w http.ResponseWriter, r *http.Request, providerID, attendeeID string, _ CreateClaimCodeParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.CreateClaimCode(r.Context(), c, providerID, attendeeID)
	s.respond(w, r, http.StatusCreated, out, err)
}

// CreateStaffFeedLink handles POST /v1/providers/{provider_id}/staff/{staff_id}/ics-key.
func (s *Server) CreateStaffFeedLink(w http.ResponseWriter, r *http.Request, providerID, staffID string, _ CreateStaffFeedLinkParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	link, err := s.bookings.RotateFeedKey(r.Context(), c, providerID, staffID)
	s.respond(w, r, http.StatusCreated, StaffFeedLink{FeedUrl: link}, err)
}

// GetStaffFeed handles GET /v1/staff/{staff_id}/calendar.ics.
func (s *Server) GetStaffFeed(w http.ResponseWriter, r *http.Request, staffID string, params GetStaffFeedParams) {
	if s.bookings == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return
	}
	feed, err := s.bookings.StaffFeed(r.Context(), staffID, derefString(params.Key))
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `inline; filename="schedora.ics"`)
	w.Header().Set("Cache-Control", "private, max-age=300")
	_, _ = io.WriteString(w, feed)
}
