package http

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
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
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	if err := s.bookings.CheckDesk(r.Context(), c, providerID); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	scope := repository.Scope{Kind: repository.ScopeProvider, UserID: c.UserID, ProviderID: providerID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, raw []byte) (int, any, error) {
		var body T
		if err := json.Unmarshal(raw, &body); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := fn(ctx, tx, c, body)
		return http.StatusOK, out, err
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
