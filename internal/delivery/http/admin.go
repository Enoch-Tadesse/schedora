package http

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

// Verification of businesses (TSP §4.12) and the admin area (TSP §4.18). Who
// is an admin is decided in AdminService; to anyone else these routes answer
// 404.

// AdminRateLimits allows each admin 120 requests per minute over all admin
// routes (TSP §6.3).
func AdminRateLimits() RouteLimits {
	limit := RouteLimit{
		Limit:   ratelimit.Limit{Name: "admin", Capacity: 120, Window: time.Minute},
		Subject: accountSubject,
	}
	out := RouteLimits{}
	for _, route := range []string{
		"GET /v1/admin/queues",
		"GET /v1/admin/provider-applications",
		"GET /v1/admin/provider-applications/{application_id}",
		"POST /v1/admin/provider-applications/{application_id}/decision",
		"GET /v1/admin/providers/{provider_id}",
		"PATCH /v1/admin/providers/{provider_id}",
		"GET /v1/admin/cases",
		"GET /v1/admin/cases/{case_type}/{case_id}",
		"POST /v1/admin/disputes/{dispute_id}/resolve",
		"POST /v1/admin/provider-failure-reports/{report_id}/resolve",
	} {
		out[route] = limit
	}
	return out
}

// SubmitApplication handles POST /v1/providers/{provider_id}/application.
func (s *Server) SubmitApplication(w http.ResponseWriter, r *http.Request, providerID string, _ SubmitApplicationParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b struct {
		DocumentAttachmentIDs []string `json:"document_attachment_ids"`
		BaselineNoShowRate    *float64 `json:"baseline_no_show_rate"`
	}
	if _, ok := s.decodeWithPresence(w, r, &b); !ok {
		return
	}
	out, err := s.providers.SubmitApplication(r.Context(), c, providerID, usecase.ApplicationInput{
		DocumentIDs: b.DocumentAttachmentIDs, BaselineNoShowRate: b.BaselineNoShowRate,
	})
	s.respond(w, r, http.StatusAccepted, out, err)
}

// GetApplication handles GET /v1/providers/{provider_id}/application.
func (s *Server) GetApplication(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.GetApplication(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, out, err)
}

// GetSetupChecklist handles GET /v1/providers/{provider_id}/setup-checklist.
func (s *Server) GetSetupChecklist(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	items, err := s.providers.SetupChecklist(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, err)
}

// GetBookingLink handles GET /v1/providers/{provider_id}/booking-link.
func (s *Server) GetBookingLink(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.BookingLink(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, out, err)
}

// adminCaller returns the signed-in caller, or writes 401 or 503.
func (s *Server) adminCaller(w http.ResponseWriter, r *http.Request) (usecase.Caller, bool) {
	if s.admin == nil || s.idempotency == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return usecase.Caller{}, false
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return usecase.Caller{}, false
	}
	return usecase.Caller{UserID: p.UserID, MFAVerifiedAt: p.MFAVerifiedAt, RequestID: RequestIDFrom(r.Context())}, true
}

// GetAdminQueues handles GET /v1/admin/queues.
func (s *Server) GetAdminQueues(w http.ResponseWriter, r *http.Request) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	out, err := s.admin.Queues(r.Context(), c)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListProviderApplications handles GET /v1/admin/provider-applications.
func (s *Server) ListProviderApplications(w http.ResponseWriter, r *http.Request, params ListProviderApplicationsParams) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	status := usecase.ApplicationSubmitted
	if params.Status != nil {
		status = string(*params.Status)
	}
	out, err := s.admin.ListApplications(r.Context(), c, status, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// GetProviderApplication handles GET /v1/admin/provider-applications/{application_id}.
func (s *Server) GetProviderApplication(w http.ResponseWriter, r *http.Request, applicationID string) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	out, err := s.admin.GetApplication(r.Context(), c, applicationID)
	s.respond(w, r, http.StatusOK, out, err)
}

// DecideProviderApplication handles POST /v1/admin/provider-applications/{application_id}/decision.
func (s *Server) DecideProviderApplication(w http.ResponseWriter, r *http.Request, applicationID string, _ DecideProviderApplicationParams) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	var b ApplicationDecisionRequest
	if _, ok := s.decodeWithPresence(w, r, &b); !ok {
		return
	}
	out, err := s.admin.DecideApplication(r.Context(), c, applicationID, usecase.ApplicationDecision{
		Status: string(b.Status), Reason: b.Reason, MissingItems: derefStrings(b.MissingItems),
	})
	s.respond(w, r, http.StatusOK, out, err)
}

// GetAdminProvider handles GET /v1/admin/providers/{provider_id}.
func (s *Server) GetAdminProvider(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	out, err := s.admin.GetProvider(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, out, err)
}

// CorrectProvider handles PATCH /v1/admin/providers/{provider_id}.
func (s *Server) CorrectProvider(w http.ResponseWriter, r *http.Request, providerID string, _ CorrectProviderParams) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	var b CorrectProviderRequest
	if _, ok := s.decodeWithPresence(w, r, &b); !ok {
		return
	}
	out, err := s.admin.CorrectProvider(r.Context(), c, providerID, usecase.PlacingInput{
		Category: b.Category, Region: b.Region, Reason: b.Reason,
	})
	s.respond(w, r, http.StatusOK, out, err)
}

// ListAdminCases handles GET /v1/admin/cases.
func (s *Server) ListAdminCases(w http.ResponseWriter, r *http.Request, params ListAdminCasesParams) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	cursor, limit, ok := s.pageParams(w, r, params.Cursor, params.Limit)
	if !ok {
		return
	}
	status := "open"
	if params.Status != nil {
		status = string(*params.Status)
	}
	out, err := s.admin.ListCases(r.Context(), c, string(params.Type), status, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// GetAdminCase handles GET /v1/admin/cases/{case_type}/{case_id}.
func (s *Server) GetAdminCase(w http.ResponseWriter, r *http.Request, caseType, caseID string) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	out, err := s.admin.GetCase(r.Context(), c, caseType, caseID)
	s.respond(w, r, http.StatusOK, out, err)
}

// ResolveDispute handles POST /v1/admin/disputes/{dispute_id}/resolve.
func (s *Server) ResolveDispute(w http.ResponseWriter, r *http.Request, disputeID string, _ ResolveDisputeParams) {
	s.resolveCase(w, r, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, d usecase.CaseDecision) (any, error) {
		return s.admin.ResolveDispute(ctx, tx, c, disputeID, d)
	})
}

// ResolveProviderFailureReport handles POST /v1/admin/provider-failure-reports/{report_id}/resolve.
func (s *Server) ResolveProviderFailureReport(w http.ResponseWriter, r *http.Request, reportID string, _ ResolveProviderFailureReportParams) {
	s.resolveCase(w, r, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, d usecase.CaseDecision) (any, error) {
		return s.admin.ResolveReport(ctx, tx, c, reportID, d)
	})
}

func (s *Server) resolveCase(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, tx pgx.Tx, c usecase.Caller, d usecase.CaseDecision) (any, error)) {
	c, ok := s.adminCaller(w, r)
	if !ok {
		return
	}
	if err := s.admin.CheckAdmin(r.Context(), c); err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	s.idempotency.Serve(w, r, c.UserID, usecase.AdminScope(c), func(ctx context.Context, tx pgx.Tx, raw []byte) (int, any, error) {
		var b struct {
			Outcome string `json:"outcome"`
			Note    string `json:"note"`
		}
		if err := json.Unmarshal(raw, &b); err != nil {
			return 0, nil, errs.New(errs.ValidationFailed).Wrap(err)
		}
		out, err := fn(ctx, tx, c, usecase.CaseDecision{Outcome: b.Outcome, Note: b.Note})
		return http.StatusOK, out, err
	})
}
