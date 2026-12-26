package http

import (
	"net/http"
	"time"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/platform/ratelimit"
	"github.com/schedora/schedora/internal/usecase"
)

// Availability and schedule read routes (TSP §4.5, §4.13).

// AvailabilityRateLimits are the per-IP limits of the public availability
// route: 120 per minute, and 10 per minute counted in process while Redis is
// down (NFR-030, plan decision OD-05).
func AvailabilityRateLimits() RouteLimits {
	return RouteLimits{
		"GET /v1/providers/{provider_id}/availability": {
			Limit: ratelimit.Limit{
				Name: "availability", Capacity: 120, Window: time.Minute,
				LocalFallback: &ratelimit.Limit{Name: "availability_local", Capacity: 10, Window: time.Minute},
			},
		},
	}
}

// Merge returns the union of limits; a route in both takes other's limit.
func (l RouteLimits) Merge(other RouteLimits) RouteLimits {
	out := make(RouteLimits, len(l)+len(other))
	for k, v := range l {
		out[k] = v
	}
	for k, v := range other {
		out[k] = v
	}
	return out
}

func (s *Server) requireAvailability(w http.ResponseWriter, r *http.Request) bool {
	if s.availability == nil {
		WriteError(w, r, s.logger, errs.New(errs.ServiceUnavailable))
		return false
	}
	return true
}

// GetAvailability handles GET /v1/providers/{provider_id}/availability.
func (s *Server) GetAvailability(w http.ResponseWriter, r *http.Request, providerID string, params GetAvailabilityParams) {
	if !s.requireAvailability(w, r) {
		return
	}
	q := usecase.AvailabilityQuery{
		ProviderID: providerID,
		ServiceID:  params.ServiceId,
		FromDate:   params.FromDate,
		StaffID:    derefString(params.StaffId),
	}
	if params.AddedServiceIds != nil {
		q.AddedServiceIDs = usecase.ParseIDs(*params.AddedServiceIds)
	}
	if params.OptionIds != nil {
		q.OptionIDs = usecase.ParseIDs(*params.OptionIds)
	}
	if params.Days != nil {
		if *params.Days == 0 {
			WriteError(w, r, s.logger, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
				"fields": map[string]string{"days": "must be between 1 and 14"},
			}))
			return
		}
		q.Days = *params.Days
	}
	out, err := s.availability.GetAvailability(r.Context(), q)
	s.respond(w, r, http.StatusOK, out, err)
}

// ListPublicHolidays handles GET /v1/public-holidays.
func (s *Server) ListPublicHolidays(w http.ResponseWriter, r *http.Request, params ListPublicHolidaysParams) {
	if !s.requireAvailability(w, r) {
		return
	}
	out, err := s.availability.ListPublicHolidays(r.Context(), params.Year)
	s.respond(w, r, http.StatusOK, map[string]any{"items": out}, err)
}

// GetProviderSchedule handles GET /v1/providers/{provider_id}/schedule.
func (s *Server) GetProviderSchedule(w http.ResponseWriter, r *http.Request, providerID string, params GetProviderScheduleParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.GetProviderSchedule(r.Context(), c, providerID,
		derefString(params.FromDate), derefString(params.ToDate))
	s.respond(w, r, http.StatusOK, out, err)
}

// GetStaffSchedule handles GET /v1/providers/{provider_id}/staff/{staff_id}/schedule.
func (s *Server) GetStaffSchedule(w http.ResponseWriter, r *http.Request, providerID, staffID string, params GetStaffScheduleParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	out, err := s.providers.GetStaffSchedule(r.Context(), c, providerID, staffID,
		derefString(params.FromDate), derefString(params.ToDate))
	s.respond(w, r, http.StatusOK, out, err)
}
