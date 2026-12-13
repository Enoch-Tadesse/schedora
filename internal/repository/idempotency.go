package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/domain/errs"
	"github.com/schedora/schedora/internal/domain/idempotency"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// IdempotencyRequest identifies one use of an Idempotency-Key.
type IdempotencyRequest struct {
	ActorID   string // user ID, or "mlt:" plus manage-token ID
	Operation string // route template, e.g. "POST /v1/bookings/{booking_id}/cancel"
	Key       string
	Method    string
	Path      string // full request path with IDs (and query, if any)
	Body      []byte
}

// Response is an HTTP outcome as stored in idempotency_keys.
type Response struct {
	Status int
	Body   []byte // the JSON envelope
}

// IdempotentFunc runs the write. Domain failures must come back as a Response
// with their 4xx status; a returned error means a 5xx and rolls everything back.
type IdempotentFunc func(ctx context.Context, tx pgx.Tx) (Response, error)

// IdempotencyStore implements TSP §5.6 key handling.
type IdempotencyStore struct {
	db *DB
}

// NewIdempotencyStore returns a store using db.
func NewIdempotencyStore(db *DB) *IdempotencyStore { return &IdempotencyStore{db: db} }

// notStored carries a response that must not be stored (4xx other than 409
// and 422): the transaction rolls back, which also releases the key.
type notStored struct{ resp Response }

func (notStored) Error() string { return "idempotency: response not stored" }

// Execute runs fn at most once per (actor, operation, key) within the key's
// lifetime. The key row is the first lock taken in the transaction. fn runs
// inside a savepoint: 2xx keeps its writes, 409 and 422 discard them but store
// the response, anything else stores nothing.
//
// It returns the response and whether it was replayed from storage.
func (s *IdempotencyStore) Execute(ctx context.Context, scope Scope, req IdempotencyRequest, fn IdempotentFunc) (Response, bool, error) {
	if req.Key == "" {
		return Response{}, false, errs.New(errs.IdempotencyKeyRequired)
	}
	if !idempotency.ValidKey(req.Key) {
		return Response{}, false, errs.New(errs.ValidationFailed).WithDetails(map[string]any{
			"fields": []map[string]string{{"field": "Idempotency-Key", "rule": "length 8 to 128"}},
		})
	}
	hash, err := idempotency.PayloadHash(req.Method, req.Path, req.Body)
	if err != nil {
		return Response{}, false, errs.New(errs.ValidationFailed).Wrap(err)
	}

	var (
		out      Response
		replayed bool
	)
	err = s.db.InTx(ctx, scope, func(ctx context.Context, tx pgx.Tx) error {
		replayed = false
		q := sqlcgen.New(tx)
		now := s.db.clock.Now()
		keyID, err := q.ClaimIdempotencyKey(ctx, sqlcgen.ClaimIdempotencyKeyParams{
			ID:          pgtype.UUID{Bytes: id.NewUUIDBytes(), Valid: true},
			ActorID:     req.ActorID,
			Operation:   req.Operation,
			Key:         req.Key,
			PayloadHash: hash,
			Now:         timestamptz(now),
			ExpiresAt:   timestamptz(now.Add(idempotency.TTL)),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			row, err := q.GetIdempotencyKey(ctx, sqlcgen.GetIdempotencyKeyParams{
				ActorID: req.ActorID, Operation: req.Operation, Key: req.Key,
			})
			if err != nil {
				return fmt.Errorf("read idempotency key: %w", err)
			}
			if !bytes.Equal(row.PayloadHash, hash) {
				return errs.New(errs.IdempotencyKeyReused)
			}
			if !row.StatusCode.Valid {
				return errors.New("idempotency key committed without a response")
			}
			out = Response{Status: int(row.StatusCode.Int16), Body: row.ResponseBody}
			replayed = true
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim idempotency key: %w", err)
		}

		sp, err := tx.Begin(ctx)
		if err != nil {
			return fmt.Errorf("idempotency savepoint: %w", err)
		}
		resp, err := fn(ctx, sp)
		if err != nil {
			_ = sp.Rollback(ctx)
			return err
		}
		switch {
		case !idempotency.Storable(resp.Status):
			_ = sp.Rollback(ctx)
			return notStored{resp: resp}
		case resp.Status >= 300:
			if err := sp.Rollback(ctx); err != nil {
				return fmt.Errorf("roll back to idempotency savepoint: %w", err)
			}
		default:
			if err := sp.Commit(ctx); err != nil {
				return fmt.Errorf("release idempotency savepoint: %w", err)
			}
		}
		stored, err := q.StoreIdempotencyResponse(ctx, sqlcgen.StoreIdempotencyResponseParams{
			ID:           keyID,
			StatusCode:   pgtype.Int2{Int16: int16(resp.Status), Valid: true}, // #nosec G115 -- HTTP status fits int16
			ResponseBody: resp.Body,
		})
		if err != nil {
			return fmt.Errorf("store idempotent response: %w", err)
		}
		out = Response{Status: resp.Status, Body: stored}
		return nil
	})
	var ns notStored
	if errors.As(err, &ns) {
		return ns.resp, false, nil
	}
	if err != nil {
		return Response{}, false, err
	}
	return out, replayed, nil
}
