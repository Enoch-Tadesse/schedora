// Package repository owns SQL access: transactions with RLS scope, PostgreSQL
// error mapping, and the stores built on sqlc queries.
package repository

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/schedora/schedora/internal/platform/clock"
	"github.com/schedora/schedora/internal/platform/metrics"
)

// MaxRetries is how many times a transaction is retried after 40P01 or 40001.
const MaxRetries = 3

// ScopeKind is the value of app.scope (TSP §6.1).
type ScopeKind string

// Scopes. Worker is used only by background jobs on the BYPASSRLS role.
const (
	ScopePublic   ScopeKind = "public"
	ScopeCustomer ScopeKind = "customer"
	ScopeProvider ScopeKind = "provider"
	ScopeToken    ScopeKind = "token"
	ScopeAdmin    ScopeKind = "admin"
	ScopeWorker   ScopeKind = "worker"
)

// Scope is set with SET LOCAL at the start of every transaction.
type Scope struct {
	Kind       ScopeKind
	UserID     string
	ProviderID string
	StaffID    string
	BookingID  string
}

// Validate checks that the scope carries the variables its kind requires.
func (s Scope) Validate() error {
	switch s.Kind {
	case ScopePublic, ScopeWorker:
		return nil
	case ScopeCustomer, ScopeAdmin:
		if s.UserID == "" {
			return fmt.Errorf("repository: scope %s requires user_id", s.Kind)
		}
	case ScopeProvider:
		if s.UserID == "" || s.ProviderID == "" {
			return errors.New("repository: scope provider requires user_id and provider_id")
		}
	case ScopeToken:
		if s.BookingID == "" && s.StaffID == "" {
			return errors.New("repository: scope token requires booking_id or staff_id")
		}
	default:
		return fmt.Errorf("repository: unknown scope %q", s.Kind)
	}
	return nil
}

// DB runs scoped transactions with retries.
type DB struct {
	pool    *pgxpool.Pool
	clock   clock.Clock
	metrics *metrics.App
	// sleep waits between retries; tests replace it.
	sleep func(ctx context.Context, d time.Duration) error
}

// NewDB wraps a pool.
func NewDB(pool *pgxpool.Pool, c clock.Clock, m *metrics.App) *DB {
	return &DB{pool: pool, clock: c, metrics: metrics.OrNoop(m), sleep: sleepCtx}
}

// Pool returns the underlying pool for health checks.
func (db *DB) Pool() *pgxpool.Pool { return db.pool }

// Clock returns the injected clock.
func (db *DB) Clock() clock.Clock { return db.clock }

// One SQL statement may run this long, so that a stuck query gives its
// connection back. The worker's nightly jobs go through whole tables.
const (
	StatementTimeout = 5 * time.Second
	JobTimeout       = time.Minute
)

// NewPool connects to url. When role is not empty every connection switches to
// it with SET ROLE, so RLS and grants apply even when the login role is a
// superuser (local development and tests).
func NewPool(ctx context.Context, url, role string, statementTimeout time.Duration) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(statementTimeout.Milliseconds(), 10)
	if role != "" {
		stmt := "SET ROLE " + pgx.Identifier{role}.Sanitize()
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			if _, err := conn.Exec(ctx, stmt); err != nil {
				return fmt.Errorf("set role %s: %w", role, err)
			}
			return nil
		}
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}
	return pool, nil
}

// TxFunc is the body of a transaction. It may run more than once.
type TxFunc func(ctx context.Context, tx pgx.Tx) error

// InTx runs fn in a READ COMMITTED transaction with scope applied, retrying up
// to MaxRetries times on deadlock (40P01) or serialization failure (40001)
// with 20 to 200 ms jitter. Errors are mapped with MapError.
func (db *DB) InTx(ctx context.Context, scope Scope, fn TxFunc) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err := db.runOnce(ctx, scope, fn)
		if err == nil {
			return nil
		}
		mapped := MapError(err)
		var dbErr *Error
		if attempt < MaxRetries && errors.As(mapped, &dbErr) && dbErr.Retryable() {
			db.metrics.DBRetries.Inc(dbErr.SQLState)
			if serr := db.sleep(ctx, retryDelay()); serr != nil {
				return mapped
			}
			continue
		}
		if errors.As(mapped, &dbErr) && (dbErr.Kind == KindExclusion || dbErr.Kind == KindUnique) {
			db.metrics.DBConflicts.Inc(dbErr.SQLState)
		}
		return mapped
	}
}

func (db *DB) runOnce(ctx context.Context, scope Scope, fn TxFunc) (err error) {
	tx, err := db.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err = applyScope(ctx, tx, scope); err != nil {
		return err
	}
	if err = fn(ctx, tx); err != nil {
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// applyScope sets the RLS variables; set_config(..., true) is SET LOCAL with
// bind parameters.
func applyScope(ctx context.Context, tx pgx.Tx, scope Scope) error {
	if _, err := tx.Exec(ctx, `SELECT
		set_config('app.scope', $1, true),
		set_config('app.user_id', $2, true),
		set_config('app.provider_id', $3, true),
		set_config('app.staff_id', $4, true),
		set_config('app.booking_id', $5, true)`,
		string(scope.Kind), scope.UserID, scope.ProviderID, scope.StaffID, scope.BookingID,
	); err != nil {
		return fmt.Errorf("set scope: %w", err)
	}
	return nil
}

func retryDelay() time.Duration {
	// #nosec G404 -- jitter does not need a cryptographic source.
	return 20*time.Millisecond + time.Duration(rand.Int64N(int64(180*time.Millisecond)+1))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
