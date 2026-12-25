package http

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/repository"
	"github.com/schedora/schedora/internal/usecase"
)

// Evidence, disputes, reports and strikes (TSP §4.9).

const attachmentsPath = "/v1/attachments"

// CaseRateLimits limits uploads to 20 per hour, and disputes and reports
// together to 5 per day, per account (TSP §6.3).
func CaseRateLimits() RouteLimits {
	cases := RouteLimit{
		Limit:   ratelimit.Limit{Name: "case_open", Capacity: 5, Window: 24 * time.Hour},
		Subject: accountSubject,
	}
	return RouteLimits{
		"POST /v1/bookings/{booking_id}/disputes":                 cases,
		"POST /v1/bookings/{booking_id}/provider-failure-reports": cases,
		"POST " + attachmentsPath: {
			Limit:   ratelimit.Limit{Name: "attachment_upload", Capacity: 20, Window: time.Hour},
			Subject: accountSubject,
		},
	}
}

func (s *Server) attachmentCaller(w http.ResponseWriter, r *http.Request) (usecase.Caller, bool) {
	c, ok := s.bookingCaller(w, r)
	if ok && s.attachments == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return c, false
	}
	return c, ok
}

// UploadAttachment handles POST /v1/attachments.
func (s *Server) UploadAttachment(w http.ResponseWriter, r *http.Request, _ UploadAttachmentParams) {
	c, ok := s.attachmentCaller(w, r)
	if !ok {
		return
	}
	purpose, data, err := readUpload(r)
	if err != nil {
		if IsBodyTooLarge(err) {
			err = errs.New(errs.PayloadTooLarge)
		}
		WriteError(w, r, s.logger, err)
		return
	}
	out, err := s.attachments.Upload(r.Context(), c.UserID, purpose, data)
	s.respond(w, r, http.StatusCreated, out, err)
}

// readUpload reads the two fields of an upload form in either order. The file
// name and the declared type are ignored: the content decides.
func readUpload(r *http.Request) (purpose string, data []byte, err error) {
	form, err := r.MultipartReader()
	if err != nil {
		return "", nil, errs.New(errs.ValidationFailed).Wrap(err)
	}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return purpose, data, nil
		}
		if err != nil {
			return "", nil, uploadError(err)
		}
		switch part.FormName() {
		case "purpose":
			raw, err := io.ReadAll(io.LimitReader(part, 64))
			if err != nil {
				return "", nil, uploadError(err)
			}
			purpose = string(raw)
		case "file":
			if data != nil {
				return "", nil, errs.New(errs.ValidationFailed).WithDetails(map[string]any{"fields": map[string]string{"file": "must be one file"}})
			}
			if data, err = io.ReadAll(io.LimitReader(part, usecase.MaxAttachmentBytes+1)); err != nil {
				return "", nil, uploadError(err)
			}
			if len(data) > usecase.MaxAttachmentBytes {
				return "", nil, errs.New(errs.PayloadTooLarge)
			}
		}
	}
}

func uploadError(err error) error {
	if IsBodyTooLarge(err) {
		return errs.New(errs.PayloadTooLarge)
	}
	return errs.New(errs.ValidationFailed).Wrap(err)
}

// GetAttachment handles GET /v1/attachments/{attachment_id}.
func (s *Server) GetAttachment(w http.ResponseWriter, r *http.Request, attachmentID string) {
	c, ok := s.attachmentCaller(w, r)
	if !ok {
		return
	}
	url, err := s.attachments.DownloadURL(r.Context(), c, attachmentID)
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Location", url)
	w.WriteHeader(http.StatusFound)
}

// customerCase runs an idempotent write that opens a case on the caller's own
// booking.
func customerCase[T, V any](s *Server, w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, tx pgx.Tx, c usecase.Caller, body T) (V, error)) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	scope := repository.Scope{Kind: repository.ScopeCustomer, UserID: c.UserID}
	s.idempotency.Serve(w, r, c.UserID, scope, func(ctx context.Context, tx pgx.Tx, raw []byte) (int, any, error) {
		var body T
		if err := json.Unmarshal(raw, &body); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := fn(ctx, tx, c, body)
		return http.StatusCreated, out, err
	})
}

// CreateDispute handles POST /v1/bookings/{booking_id}/disputes.
func (s *Server) CreateDispute(w http.ResponseWriter, r *http.Request, bookingID string, _ CreateDisputeParams) {
	customerCase(s, w, r, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b CreateDisputeRequest) (usecase.DisputeView, error) {
		return s.bookings.OpenDispute(ctx, tx, c, bookingID, usecase.DisputeRequest{
			ClaimType: string(b.ClaimType), Reason: b.Reason, AttachmentIDs: derefStrings(b.AttachmentIds),
		})
	})
}

// ListProviderFailureReports handles GET /v1/bookings/{booking_id}/provider-failure-reports.
func (s *Server) ListProviderFailureReports(w http.ResponseWriter, r *http.Request, bookingID string) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.ListReports(r.Context(), c.UserID, bookingID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

// ListDisputes handles GET /v1/bookings/{booking_id}/disputes.
func (s *Server) ListDisputes(w http.ResponseWriter, r *http.Request, bookingID string) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.ListDisputes(r.Context(), c.UserID, bookingID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

// CreateProviderFailureReport handles POST /v1/bookings/{booking_id}/provider-failure-reports.
func (s *Server) CreateProviderFailureReport(w http.ResponseWriter, r *http.Request, bookingID string, _ CreateProviderFailureReportParams) {
	customerCase(s, w, r, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b CreateProviderFailureReportRequest) (usecase.ReportView, error) {
		return s.bookings.ReportFailure(ctx, tx, c, bookingID, b.Description, derefStrings(b.AttachmentIds))
	})
}

// ListStrikes handles GET /v1/me/strikes.
func (s *Server) ListStrikes(w http.ResponseWriter, r *http.Request) {
	c, ok := s.bookingCaller(w, r)
	if !ok {
		return
	}
	out, err := s.bookings.Strikes(r.Context(), c.UserID)
	s.respond(w, r, http.StatusOK, out, err)
}
