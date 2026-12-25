package http

import (
	"context"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/usecase"
)

// PreviewScheduleChanges handles POST /v1/providers/{provider_id}/schedule-changes/preview.
func (s *Server) PreviewScheduleChanges(w http.ResponseWriter, r *http.Request, providerID string, _ PreviewScheduleChangesParams) {
	c, ok := s.providerCaller(w, r)
	if !ok {
		return
	}
	var b struct {
		Changes []usecase.ScheduleChange `json:"changes"`
	}
	if !s.decodeJSON(w, r, &b) {
		return
	}
	out, err := s.bookings.PreviewScheduleChanges(r.Context(), c, providerID, b.Changes)
	s.respond(w, r, http.StatusOK, out, err)
}

// ApplyScheduleChanges handles POST /v1/providers/{provider_id}/schedule-changes.
func (s *Server) ApplyScheduleChanges(w http.ResponseWriter, r *http.Request, providerID string, _ ApplyScheduleChangesParams) {
	c, ok := s.deskCaller(w, r, providerID)
	if !ok {
		return
	}
	lim, err := s.bookings.Limits(r.Context())
	if err != nil {
		WriteError(w, r, s.logger, err)
		return
	}
	serveDesk(s, w, r, c, providerID, http.StatusOK, func(ctx context.Context, tx pgx.Tx, c usecase.Caller, b usecase.ScheduleCommit) (usecase.ScheduleApplied, error) {
		if b.PreviewHash == "" {
			return usecase.ScheduleApplied{}, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
				"fields": map[string]string{"preview_hash": "is required"},
			})
		}
		return s.bookings.ApplyScheduleChanges(ctx, tx, c, providerID, b, lim)
	})
}
