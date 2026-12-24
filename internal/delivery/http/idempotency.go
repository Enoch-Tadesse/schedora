package http

import (
	"context"
	"io"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/repository"
)

// IdempotentHandler does the work of an Idempotency-Key route inside the
// transaction. Return (status, data, nil) on success, or an *errs.Error for a
// domain failure (its 409 or 422 is stored and replayed). Any other error is
// a 5xx: the transaction and the key are rolled back.
type IdempotentHandler func(ctx context.Context, tx pgx.Tx, body []byte) (int, any, error)

// IdempotencyRunner wraps writes that require Idempotency-Key (TSP §5.6).
type IdempotencyRunner struct {
	store  *repository.IdempotencyStore
	logger *slog.Logger
}

// NewIdempotencyRunner returns a runner.
func NewIdempotencyRunner(store *repository.IdempotencyStore, logger *slog.Logger) *IdempotencyRunner {
	return &IdempotencyRunner{store: store, logger: logger}
}

// Serve reads the body, runs h at most once per key and writes the original
// or replayed response. actorID is the caller's user ID (or "mlt:" plus the
// manage-token ID); scope is the caller's RLS scope.
func (ir *IdempotencyRunner) Serve(w http.ResponseWriter, r *http.Request, actorID string, scope repository.Scope, h IdempotentHandler) {
	ir.ServeThen(w, r, actorID, scope, h, nil)
}

// ServeThen is Serve with a last step for a 2xx answer, new or replayed: finish
// adds what must not be stored with the key, such as a live link.
func (ir *IdempotencyRunner) ServeThen(w http.ResponseWriter, r *http.Request, actorID string, scope repository.Scope, h IdempotentHandler, finish func(body []byte) ([]byte, error)) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if IsBodyTooLarge(err) {
			WriteError(w, r, ir.logger, errs.New(errs.PayloadTooLarge))
			return
		}
		WriteError(w, r, ir.logger, errs.New(errs.ValidationFailed).Wrap(err))
		return
	}
	path := r.URL.EscapedPath()
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	req := repository.IdempotencyRequest{
		ActorID:   actorID,
		Operation: r.Method + " " + chi.RouteContext(r.Context()).RoutePattern(),
		Key:       r.Header.Get("Idempotency-Key"),
		Method:    r.Method,
		Path:      path,
		Body:      body,
	}
	resp, replayed, err := ir.store.Execute(r.Context(), scope, req, func(ctx context.Context, tx pgx.Tx) (repository.Response, error) {
		status, data, err := h(ctx, tx, body)
		if err != nil {
			if de, ok := errs.As(err); ok {
				if entry, known := Catalog[de.Code]; known && entry.Status < 500 {
					st, b := RenderError(de)
					return repository.Response{Status: st, Body: b}, nil
				}
			}
			return repository.Response{}, err
		}
		b, err := RenderSuccess(data)
		if err != nil {
			return repository.Response{}, err
		}
		return repository.Response{Status: status, Body: b}, nil
	})
	if err != nil {
		WriteError(w, r, ir.logger, err)
		return
	}
	if finish != nil && resp.Status < 300 {
		if resp.Body, err = finish(resp.Body); err != nil {
			WriteError(w, r, ir.logger, err)
			return
		}
	}
	if replayed {
		w.Header().Set("Idempotent-Replayed", "true")
	}
	WriteJSON(w, resp.Status, resp.Body)
}
