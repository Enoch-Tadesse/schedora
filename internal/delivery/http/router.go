// Package http provides the HTTP router, middleware, and OpenAPI handlers.
package http

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// Server implements the generated OpenAPI ServerInterface.
type Server struct{}

// NewServer constructs an HTTP Server.
func NewServer() *Server {
	return &Server{}
}

// GetHealthz handles GET /healthz and returns the standard success envelope.
func (s *Server) GetHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(HealthSuccessEnvelope{
		Success: HealthSuccessEnvelopeSuccessTrue,
		Data: HealthData{
			Status: Ok,
		},
	})
}

// NewRouter creates a chi router wired to the OpenAPI handlers.
func NewRouter(server ServerInterface) chi.Router {
	r := chi.NewRouter()
	HandlerFromMux(server, r)
	return r
}
