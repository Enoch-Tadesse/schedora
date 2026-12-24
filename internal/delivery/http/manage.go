package http

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/usecase"
)

// Manage links (TSP §4.7): one booking, no sign-in. The token in the path is
// the credential; access logs redact it.

// manageTokenSubject counts per token without writing the token to Redis.
func manageTokenSubject(r *http.Request) string {
	sum := sha256.Sum256([]byte(chi.URLParam(r, "token")))
	return hex.EncodeToString(sum[:16])
}

// manageLink resolves the token, or writes the error.
func (s *Server) manageLink(w http.ResponseWriter, r *http.Request, token string) (usecase.ManageLink, bool) {
	if s.bookings == nil || s.idempotency == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return usecase.ManageLink{}, false
	}
	l, err := s.bookings.ResolveManageLink(r.Context(), token)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return l, false
	}
	return l, true
}

// GetManagedBooking handles GET /v1/manage/{token}.
func (s *Server) GetManagedBooking(w http.ResponseWriter, r *http.Request, token string) {
	l, ok := s.manageLink(w, r, token)
	if !ok {
		return
	}
	out, err := s.bookings.ManagedBooking(r.Context(), l)
	s.respond(w, r, http.StatusOK, out, err)
}

// GetManagedAvailability handles GET /v1/manage/{token}/availability.
func (s *Server) GetManagedAvailability(w http.ResponseWriter, r *http.Request, token string, params GetManagedAvailabilityParams) {
	l, ok := s.manageLink(w, r, token)
	if !ok || !s.requireAvailability(w, r) {
		return
	}
	q, err := s.bookings.ManagedAvailability(r.Context(), l, params.Staff != nil && *params.Staff == "any")
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	q.FromDate = params.FromDate
	if params.Days != nil {
		q.Days = *params.Days
	}
	out, err := s.availability.GetAvailability(r.Context(), q)
	if e, known := errs.As(err); known && e.Code == errs.NotFound {
		// The service or staff member is no longer offered. That is not a wrong
		// link, so it must not look like one.
		out, err = usecase.AvailabilityView{TimeZone: "UTC", Days: []usecase.AvailabilityDayView{}}, nil
	}
	s.respond(w, r, http.StatusOK, out, err)
}

// PreviewManagedCancellation handles GET /v1/manage/{token}/cancellation-preview.
func (s *Server) PreviewManagedCancellation(w http.ResponseWriter, r *http.Request, token string) {
	l, ok := s.manageLink(w, r, token)
	if !ok {
		return
	}
	out, err := s.bookings.ManagedPreviewCancel(r.Context(), l)
	s.respond(w, r, http.StatusOK, out, err)
}

// CancelManagedBooking handles POST /v1/manage/{token}/cancel.
func (s *Server) CancelManagedBooking(w http.ResponseWriter, r *http.Request, token string, _ CancelManagedBookingParams) {
	l, ok := s.manageLink(w, r, token)
	if !ok {
		return
	}
	s.idempotency.Serve(w, r, l.ActorID(), l.Scope(), func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
		var b CancelManagedBookingRequest
		if err := json.Unmarshal(body, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := s.bookings.CancelByLink(ctx, tx, l, RequestIDFrom(ctx), usecase.CancelRequest{
			ExpectedVersion: b.ExpectedVersion, Acknowledged: b.AcknowledgeConsequence,
		})
		return http.StatusOK, out, err
	})
}

// RescheduleManagedBooking handles POST /v1/manage/{token}/reschedule.
func (s *Server) RescheduleManagedBooking(w http.ResponseWriter, r *http.Request, token string, params RescheduleManagedBookingParams) {
	l, ok := s.manageLink(w, r, token)
	if !ok {
		return
	}
	limits, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	s.idempotency.ServeThen(w, r, l.ActorID(), l.Scope(), func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error) {
		var b RescheduleBookingRequest
		if err := json.Unmarshal(body, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := s.bookings.RescheduleByLink(ctx, tx, l, RequestIDFrom(ctx), key, rescheduleRequest(b), limits)
		return http.StatusOK, out, err
	}, func(body []byte) ([]byte, error) {
		// The stored answer holds no link; see auth.NextOpaqueToken.
		var env struct {
			Data usecase.ManagedBookingView `json:"data"`
		}
		if err := json.Unmarshal(body, &env); err != nil {
			return nil, fmt.Errorf("read stored managed booking: %w", err)
		}
		env.Data.NewManageURL = s.bookings.NextURL(l, key)
		return RenderSuccess(env.Data)
	})
}
