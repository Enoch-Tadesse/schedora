package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

// Customer booking routes and public provider pages (TSP §4.4 to §4.6).

const (
	defaultPageLimit = 20
	maxPageLimit     = 50
)

// BookingRateLimits limits booking writes to 30 per minute per account and
// public provider pages to 120 per minute per IP and manage links to 30 per
// minute per token (TSP §6.3).
func BookingRateLimits() RouteLimits {
	public := RouteLimit{Limit: ratelimit.Limit{Name: "public_provider", Capacity: 120, Window: time.Minute}}
	write := RouteLimit{
		Limit:   ratelimit.Limit{Name: "booking_write", Capacity: 30, Window: time.Minute},
		Subject: accountSubject,
	}
	link := RouteLimit{
		Limit:   ratelimit.Limit{Name: "manage_link", Capacity: 30, Window: time.Minute},
		Subject: manageTokenSubject,
	}
	return RouteLimits{
		"POST /v1/bookings":                         write,
		"POST /v1/bookings/{booking_id}/cancel":     write,
		"POST /v1/bookings/{booking_id}/reschedule": write,
		"GET /v1/bookings/{booking_id}/availability": {
			Limit:   ratelimit.Limit{Name: "reschedule_times", Capacity: 120, Window: time.Minute},
			Subject: accountSubject,
		},
		"GET /v1/manage/{token}":                      link,
		"GET /v1/manage/{token}/availability":         link,
		"GET /v1/manage/{token}/cancellation-preview": link,
		"POST /v1/manage/{token}/cancel":              link,
		"POST /v1/manage/{token}/reschedule":          link,
		"POST /v1/attendee-claims": {
			Limit:   ratelimit.Limit{Name: "attendee_claim", Capacity: 20, Window: time.Hour},
			Subject: accountSubject,
		},
		"GET /v1/public/providers/{slug}":         public,
		"GET /v1/public/providers/{slug}/reviews": public,
	}
}

func accountSubject(r *http.Request) string {
	if p, ok := PrincipalFrom(r.Context()); ok && p.UserID != "" {
		return p.UserID
	}
	return ClientIP(r)
}

// bookingCaller returns the signed-in customer, or writes 401 or 503.
func (s *Server) bookingCaller(w http.ResponseWriter, r *http.Request) (usecase.Caller, bool) {
	if s.bookings == nil || s.idempotency == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return usecase.Caller{}, false
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return usecase.Caller{}, false
	}
	return usecase.Caller{UserID: p.UserID, MFAVerifiedAt: p.MFAVerifiedAt, RequestID: RequestIDFrom(r.Context())}, true
}

// pageParams applies the list defaults of TSP §4.1.
func (s *Server) pageParams(w http.ResponseWriter, r *http.Request, cursor *Cursor, limit *Limit) (string, int, bool) {
	n := defaultPageLimit
	if limit != nil {
		n = *limit
	}
	if n < 1 || n > maxPageLimit {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"limit": "must be between 1 and 50"},
		}))
		return "", 0, false
	}
	return derefString(cursor), n, true
}

// GetPublicProvider handles GET /v1/public/providers/{slug}.
func (s *Server) GetPublicProvider(w http.ResponseWriter, r *http.Request, slug string) {
	if !s.requireAvailability(w, r) {
		return
	}
	out, err := s.availability.GetPublicProvider(r.Context(), slug)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListPublicReviews handles GET /v1/public/providers/{slug}/reviews. Reviews
// arrive with S16; until then every business has none.
func (s *Server) ListPublicReviews(w http.ResponseWriter, r *http.Request, slug string, params ListPublicReviewsParams) {
	if !s.requireAvailability(w, r) {
		return
	}
	if _, _, ok := s.pageParams(w, r, params.Cursor, params.Limit); !ok {
		return
	}
	_, err := s.availability.GetPublicProvider(r.Context(), slug)
	s.respond(w, r, http.StatusOK, map[string]any{"items": []any{}, "next_cursor": nil}, err)
}

// ListAttendees handles GET /v1/me/attendees.
func (s *Server) ListAttendees(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.ListAttendees(r.Context(), c.UserID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

// ClaimAttendee handles POST /v1/attendee-claims.
func (s *Server) ClaimAttendee(w http.ResponseWriter, r *http.Request, _ ClaimAttendeeParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	var b ClaimAttendeeRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.bookings.Claim(r.Context(), c.UserID, b.Code)
	s.respond(w, r, http.StatusOK, out, err)
}

// CreateQuote handles POST /v1/quotes.
func (s *Server) CreateQuote(w http.ResponseWriter, r *http.Request, _ CreateQuoteParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	var b QuoteRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.bookings.Quote(r.Context(), c.UserID, usecase.BookingRequest{
		ProviderID: b.ProviderId, ServiceID: b.ServiceId, AddedServiceIDs: derefStrings(b.AddedServiceIds), OptionIDs: derefStrings(b.OptionIds),
		StaffID: derefString(b.StaffId), Start: b.Start, AttendeeID: b.AttendeeId,
	})
	s.respond(w, r, http.StatusOK, out, err)
}

// CreateBooking handles POST /v1/bookings.
func (s *Server) CreateBooking(w http.ResponseWriter, r *http.Request, _ CreateBookingParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	limits, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
		var b CreateBookingRequest
		if err := json.Unmarshal(body, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := s.bookings.Create(ctx, tx, c, usecase.BookingRequest{
			ProviderID: b.ProviderId, ServiceID: b.ServiceId, AddedServiceIDs: derefStrings(b.AddedServiceIds), OptionIDs: derefStrings(b.OptionIds),
			StaffID: derefString(b.StaffId), Start: b.Start, AttendeeID: b.AttendeeId,
		}, usecase.AcceptedTerms{PolicyVersionID: b.PolicyVersionId, TotalMinor: b.AcceptedTotalMinor}, limits)
		return http.StatusCreated, out, err
	})
}

// GetRescheduleTimes handles GET /v1/bookings/{booking_id}/availability.
func (s *Server) GetRescheduleTimes(w http.ResponseWriter, r *http.Request, bookingID string, params GetRescheduleTimesParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	q := rescheduleTimesQuery(params.FromDate, params.Days)
	q.StaffID = derefString(params.StaffId)
	out, err := s.bookings.RescheduleTimes(r.Context(), c.UserID, bookingID, q)
	s.respond(w, r, http.StatusOK, out, err)
}

func rescheduleTimesQuery(fromDate string, days *int) usecase.RescheduleTimesQuery {
	q := usecase.RescheduleTimesQuery{FromDate: fromDate}
	if days != nil {
		q.Days = *days
		if q.Days == 0 {
			q.Days = -1 // asking for no days is an error, not the default
		}
	}
	return q
}

// RescheduleBooking handles POST /v1/bookings/{booking_id}/reschedule.
func (s *Server) RescheduleBooking(w http.ResponseWriter, r *http.Request, bookingID string, _ RescheduleBookingParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	limits, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
		var b RescheduleBookingRequest
		if err := json.Unmarshal(body, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := s.bookings.Reschedule(ctx, tx, c, bookingID, rescheduleRequest(b), limits)
		return http.StatusOK, out, err
	})
}

func rescheduleRequest(b RescheduleBookingRequest) usecase.RescheduleRequest {
	return usecase.RescheduleRequest{ExpectedVersion: b.ExpectedVersion, Start: b.Start, StaffID: derefString(b.StaffId)}
}

// ListBookings handles GET /v1/bookings.
func (s *Server) ListBookings(w http.ResponseWriter, r *http.Request, params ListBookingsParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	out, err := s.bookings.ListBookings(r.Context(), c.UserID, string(params.Scope), cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// GetBooking handles GET /v1/bookings/{booking_id}.
func (s *Server) GetBooking(w http.ResponseWriter, r *http.Request, bookingID string) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.GetBooking(r.Context(), c.UserID, bookingID)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListBookingHistory handles GET /v1/bookings/{booking_id}/history.
func (s *Server) ListBookingHistory(w http.ResponseWriter, r *http.Request, bookingID string, params ListBookingHistoryParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	out, err := s.bookings.ListHistory(r.Context(), c.UserID, bookingID, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// PreviewCancellation handles GET /v1/bookings/{booking_id}/cancellation-preview.
func (s *Server) PreviewCancellation(w http.ResponseWriter, r *http.Request, bookingID string) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.PreviewCancel(r.Context(), c.UserID, bookingID)
	s.respond(w, r, http.StatusOK, out, err)
}

// CancelBooking handles POST /v1/bookings/{booking_id}/cancel.
func (s *Server) CancelBooking(w http.ResponseWriter, r *http.Request, bookingID string, _ CancelBookingParams) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
		var b CancelBookingRequest
		if err := json.Unmarshal(body, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := s.bookings.Cancel(ctx, tx, c, bookingID, usecase.CancelRequest{
			ExpectedVersion: b.ExpectedVersion, Reason: derefString(b.Reason), Acknowledged: b.AcknowledgeConsequence,
		})
		return http.StatusOK, out, err
	})
}

func derefStrings(v *[]string) []string {
	if v == nil {
		return nil
	}
	return *v
}
