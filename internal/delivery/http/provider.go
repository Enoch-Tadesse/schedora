package http

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

// Provider setup routes (TSP §4.12, §4.13, §4.16). Handlers decode and shape
// requests; the membership resolver and every rule live in ProviderService.

// providerCaller returns the signed-in caller, or writes 401 or 503.
func (s *Server) providerCaller(w http.ResponseWriter, r *http.Request) (usecase.Caller, bool) {
	if s.providers == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return usecase.Caller{}, false
	}
	p, ok := s.requirePrincipal(w, r)
	if !ok {
		return usecase.Caller{}, false
	}
	return usecase.Caller{
		UserID:        p.UserID,
		MFAVerifiedAt: p.MFAVerifiedAt,
		RequestID:     RequestIDFrom(r.Context()),
	}, true
}

// decodeWithPresence decodes a JSON object into dst and reports which keys
// were sent, so a PATCH can tell an explicit null (clear) from a missing key.
func (s *Server) decodeWithPresence(w http.ResponseWriter, r *http.Request, dst any) (map[string]bool, bool) {
	body, ok := s.readBody(w, r)
	if !ok {
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed))
		return nil, false
	}
	if err := json.Unmarshal(body, dst); err != nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"body": "has a value of the wrong type"},
		}))
		return nil, false
	}
	present := make(map[string]bool, len(raw))
	for k := range raw {
		present[k] = true
	}
	return present, true
}

func (s *Server) respond(w http.ResponseWriter, r *http.Request, status int, data any, err error) {
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	WriteSuccess(w, r, s.logger, status, data)
}

type latLngBody struct {
	Lat *float64 `json:"lat"`
	Lng *float64 `json:"lng"`
}

func (b *latLngBody) value() *usecase.LatLng {
	if b == nil || b.Lat == nil || b.Lng == nil {
		return nil
	}
	return &usecase.LatLng{Lat: *b.Lat, Lng: *b.Lng}
}

type providerBody struct {
	Name                         *string     `json:"name"`
	Slug                         *string     `json:"slug"`
	Category                     *string     `json:"category"`
	Description                  *string     `json:"description"`
	BusinessPhoneE164            *string     `json:"business_phone_e164"`
	Location                     *latLngBody `json:"location"`
	Landmark                     *string     `json:"landmark"`
	SubCity                      *string     `json:"sub_city"`
	Woreda                       *string     `json:"woreda"`
	Region                       *string     `json:"region"`
	PaymentInstructions          *string     `json:"payment_instructions"`
	BookingMode                  *string     `json:"booking_mode"`
	ResponseWindowMinutes        *int        `json:"response_window_minutes"`
	ApprovalCutoffMinutes        *int        `json:"approval_cutoff_minutes"`
	DepositWindowMinutes         *int        `json:"deposit_window_minutes"`
	MinNoticeMinutes             *int        `json:"min_notice_minutes"`
	MaxAdvanceDays               *int        `json:"max_advance_days"`
	GraceMinutes                 *int        `json:"grace_minutes"`
	MaxFutureBookingsPerCustomer *int        `json:"max_future_bookings_per_customer"`
	RequireVerifiedPhone         *bool       `json:"require_verified_phone"`
}

// ProviderRateLimits allows an account 3 new businesses and 10 member invites
// per day (TSP §6.3).
func ProviderRateLimits() RouteLimits {
	return RouteLimits{
		"POST /v1/providers": {
			Limit:   ratelimit.Limit{Name: "provider_create", Capacity: 3, Window: 24 * time.Hour},
			Subject: accountSubject, SuccessOnly: true,
		},
		"POST /v1/providers/{provider_id}/member-invites": {
			Limit:   ratelimit.Limit{Name: "invite_create", Capacity: 10, Window: 24 * time.Hour},
			Subject: accountSubject, SuccessOnly: true,
		},
	}
}

// CreateProvider handles POST /v1/providers.
func (s *Server) CreateProvider(w http.ResponseWriter, r *http.Request, _ CreateProviderParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b providerBody
	if _, ok := s.decodeWithPresence(w, r, &b); !ok {
		return
	}
	in := usecase.CreateProviderInput{
		Name:              derefString(b.Name),
		Slug:              derefString(b.Slug),
		Category:          derefString(b.Category),
		BusinessPhoneE164: derefString(b.BusinessPhoneE164),
		Landmark:          derefString(b.Landmark),
		SubCity:           derefString(b.SubCity),
		Woreda:            b.Woreda,
		Region:            derefString(b.Region),
	}
	if loc := b.Location.value(); loc != nil {
		in.Location = *loc
	}
	out, err := s.providers.CreateProvider(r.Context(), c, in)
	s.respond(w, r, http.StatusCreated, out, err)
}

// GetProvider handles GET /v1/providers/{provider_id}.
func (s *Server) GetProvider(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.GetProvider(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, out, err)
}

// UpdateProvider handles PATCH /v1/providers/{provider_id}.
func (s *Server) UpdateProvider(w http.ResponseWriter, r *http.Request, providerID string, _ UpdateProviderParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b providerBody
	present, ok := s.decodeWithPresence(w, r, &b)
	if !ok {
		return
	}
	// region is set at creation and changed only by admins (TSP §4.12).
	for _, k := range []string{"region", "slug", "closed_on_public_holidays"} {
		if present[k] {
			WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
				"fields": map[string]string{k: "cannot be changed here"},
			}))
			return
		}
	}
	if present["location"] && b.Location.value() == nil {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"location": "must be a map position"},
		}))
		return
	}
	out, err := s.providers.UpdateProvider(r.Context(), c, providerID, usecase.UpdateProviderInput{
		Name:                         b.Name,
		Category:                     b.Category,
		DescriptionSet:               present["description"],
		Description:                  b.Description,
		BusinessPhoneE164:            b.BusinessPhoneE164,
		Location:                     b.Location.value(),
		Landmark:                     b.Landmark,
		SubCity:                      b.SubCity,
		WoredaSet:                    present["woreda"],
		Woreda:                       b.Woreda,
		PaymentInstructionsSet:       present["payment_instructions"],
		PaymentInstructions:          b.PaymentInstructions,
		BookingMode:                  b.BookingMode,
		ResponseWindowMinutes:        b.ResponseWindowMinutes,
		ApprovalCutoffMinutes:        b.ApprovalCutoffMinutes,
		DepositWindowMinutes:         b.DepositWindowMinutes,
		MinNoticeMinutes:             b.MinNoticeMinutes,
		MaxAdvanceDays:               b.MaxAdvanceDays,
		GraceMinutes:                 b.GraceMinutes,
		MaxFutureBookingsPerCustomer: b.MaxFutureBookingsPerCustomer,
		RequireVerifiedPhone:         b.RequireVerifiedPhone,
	})
	s.respond(w, r, http.StatusOK, out, err)
}

// SetDefaultPolicy handles PUT /v1/providers/{provider_id}/default-policy.
func (s *Server) SetDefaultPolicy(w http.ResponseWriter, r *http.Request, providerID string, _ SetDefaultPolicyParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b SetDefaultPolicyRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.SetDefaultPolicy(r.Context(), c, providerID, b.PolicyVersionId)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListMyMemberships handles GET /v1/me/memberships.
func (s *Server) ListMyMemberships(w http.ResponseWriter, r *http.Request) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	items, err := s.providers.ListMyMemberships(r.Context(), c.UserID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, err)
}

// ListMembers handles GET /v1/providers/{provider_id}/members.
func (s *Server) ListMembers(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	items, err := s.providers.ListMembers(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, err)
}

// RemoveMember handles DELETE /v1/providers/{provider_id}/members/{membership_id}.
func (s *Server) RemoveMember(w http.ResponseWriter, r *http.Request, providerID, membershipID string, _ RemoveMemberParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	err := s.providers.RemoveMember(r.Context(), c, providerID, membershipID)
	s.respond(w, r, http.StatusOK, map[string]any{}, err)
}

// CreateMemberInvite handles POST /v1/providers/{provider_id}/member-invites.
func (s *Server) CreateMemberInvite(w http.ResponseWriter, r *http.Request, providerID string, _ CreateMemberInviteParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b CreateMemberInviteRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.CreateMemberInvite(r.Context(), c, providerID, usecase.CreateInviteInput{
		Role: b.Role, StaffID: b.StaffId,
	})
	s.respond(w, r, http.StatusCreated, out, err)
}

// GetMemberInvite handles GET /v1/member-invites/{token}.
func (s *Server) GetMemberInvite(w http.ResponseWriter, r *http.Request, token string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.GetMemberInvite(r.Context(), c, token)
	s.respond(w, r, http.StatusOK, out, err)
}

// AcceptMemberInvite handles POST /v1/member-invites/{token}/accept.
func (s *Server) AcceptMemberInvite(w http.ResponseWriter, r *http.Request, token string, _ AcceptMemberInviteParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.AcceptMemberInvite(r.Context(), c, token)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListStaff handles GET /v1/providers/{provider_id}/staff.
func (s *Server) ListStaff(w http.ResponseWriter, r *http.Request, providerID string) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	items, err := s.providers.ListStaff(r.Context(), c, providerID)
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, err)
}

// CreateStaff handles POST /v1/providers/{provider_id}/staff.
func (s *Server) CreateStaff(w http.ResponseWriter, r *http.Request, providerID string, _ CreateStaffParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b StaffNameRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.CreateStaff(r.Context(), c, providerID, b.DisplayName)
	s.respond(w, r, http.StatusCreated, out, err)
}

// UpdateStaff handles PATCH /v1/providers/{provider_id}/staff/{staff_id}.
func (s *Server) UpdateStaff(w http.ResponseWriter, r *http.Request, providerID, staffID string, _ UpdateStaffParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b StaffNameRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.UpdateStaff(r.Context(), c, providerID, staffID, b.DisplayName)
	s.respond(w, r, http.StatusOK, out, err)
}

type serviceBody struct {
	Name                *string `json:"name"`
	Description         *string `json:"description"`
	ArrivalNotes        *string `json:"arrival_notes"`
	DurationMinutes     *int    `json:"duration_minutes"`
	BufferBeforeMinutes *int    `json:"buffer_before_minutes"`
	BufferAfterMinutes  *int    `json:"buffer_after_minutes"`
	PriceMinor          *int64  `json:"price_minor"`
	Sensitive           *bool   `json:"sensitive"`
	PolicyVersionID     *string `json:"policy_version_id"`
}

func (b serviceBody) input(present map[string]bool) usecase.ServiceInput {
	return usecase.ServiceInput{
		Name:                b.Name,
		DescriptionSet:      present["description"],
		Description:         b.Description,
		ArrivalNotesSet:     present["arrival_notes"],
		ArrivalNotes:        b.ArrivalNotes,
		DurationMinutes:     b.DurationMinutes,
		BufferBeforeMinutes: b.BufferBeforeMinutes,
		BufferAfterMinutes:  b.BufferAfterMinutes,
		PriceMinor:          b.PriceMinor,
		Sensitive:           b.Sensitive,
		PolicyVersionIDSet:  present["policy_version_id"],
		PolicyVersionID:     b.PolicyVersionID,
	}
}

// ListServices handles GET /v1/providers/{provider_id}/services.
func (s *Server) ListServices(w http.ResponseWriter, r *http.Request, providerID string, params ListServicesParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	includeDeleted := params.IncludeDeleted != nil && *params.IncludeDeleted
	items, err := s.providers.ListServices(r.Context(), c, providerID, includeDeleted)
	s.respond(w, r, http.StatusOK, map[string]any{"items": items}, err)
}

// CreateService handles POST /v1/providers/{provider_id}/services.
func (s *Server) CreateService(w http.ResponseWriter, r *http.Request, providerID string, _ CreateServiceParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b serviceBody
	present, ok := s.decodeWithPresence(w, r, &b)
	if !ok {
		return
	}
	out, err := s.providers.CreateService(r.Context(), c, providerID, b.input(present))
	s.respond(w, r, http.StatusCreated, out, err)
}

// UpdateService handles PATCH /v1/providers/{provider_id}/services/{service_id}.
func (s *Server) UpdateService(w http.ResponseWriter, r *http.Request, providerID, serviceID string, _ UpdateServiceParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b serviceBody
	present, ok := s.decodeWithPresence(w, r, &b)
	if !ok {
		return
	}
	out, err := s.providers.UpdateService(r.Context(), c, providerID, serviceID, b.input(present))
	s.respond(w, r, http.StatusOK, out, err)
}

// DeleteService handles DELETE /v1/providers/{provider_id}/services/{service_id}.
func (s *Server) DeleteService(w http.ResponseWriter, r *http.Request, providerID, serviceID string, _ DeleteServiceParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	err := s.providers.DeleteService(r.Context(), c, providerID, serviceID)
	s.respond(w, r, http.StatusOK, map[string]any{}, err)
}

type optionBody struct {
	Name            *string `json:"name"`
	ExtraMinutes    *int    `json:"extra_minutes"`
	ExtraPriceMinor *int64  `json:"extra_price_minor"`
}

func (b optionBody) input() usecase.OptionInput {
	return usecase.OptionInput{Name: b.Name, ExtraMinutes: b.ExtraMinutes, ExtraPriceMinor: b.ExtraPriceMinor}
}

// CreateServiceOption handles POST .../services/{service_id}/options.
func (s *Server) CreateServiceOption(w http.ResponseWriter, r *http.Request, providerID, serviceID string, _ CreateServiceOptionParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b optionBody
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.CreateOption(r.Context(), c, providerID, serviceID, b.input())
	s.respond(w, r, http.StatusCreated, out, err)
}

// UpdateServiceOption handles PATCH .../options/{option_id}.
func (s *Server) UpdateServiceOption(w http.ResponseWriter, r *http.Request, providerID, serviceID, optionID string, _ UpdateServiceOptionParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b optionBody
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.UpdateOption(r.Context(), c, providerID, serviceID, optionID, b.input())
	s.respond(w, r, http.StatusOK, out, err)
}

// DeleteServiceOption handles DELETE .../options/{option_id}.
func (s *Server) DeleteServiceOption(w http.ResponseWriter, r *http.Request, providerID, serviceID, optionID string, _ DeleteServiceOptionParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	err := s.providers.DeleteOption(r.Context(), c, providerID, serviceID, optionID)
	s.respond(w, r, http.StatusOK, map[string]any{}, err)
}

// ListPolicies handles GET /v1/providers/{provider_id}/policies.
func (s *Server) ListPolicies(w http.ResponseWriter, r *http.Request, providerID string, params ListPoliciesParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	limit := 20
	if params.Limit != nil {
		limit = *params.Limit
	}
	if limit < 1 || limit > 50 {
		WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": map[string]string{"limit": "must be between 1 and 50"},
		}))
		return
	}
	cursor := ""
	if params.Cursor != nil {
		cursor = *params.Cursor
	}
	out, err := s.providers.ListPolicies(r.Context(), c, providerID, cursor, limit)
	s.respond(w, r, http.StatusOK, out, err)
}

// CreatePolicy handles POST /v1/providers/{provider_id}/policies.
func (s *Server) CreatePolicy(w http.ResponseWriter, r *http.Request, providerID string, _ CreatePolicyParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b CreatePolicyRequest
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.providers.CreatePolicy(r.Context(), c, providerID, usecase.PolicyInput{
		CancellationCutoffHours: b.CancellationCutoffHours,
		LateCancelConsequence:   b.LateCancelConsequence,
		RescheduleLimit:         b.RescheduleLimit,
		DepositType:             b.DepositType,
		DepositValue:            b.DepositValue,
	})
	s.respond(w, r, http.StatusCreated, out, err)
}
