package repository

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// SQLSTATE codes the application reacts to (TSP §5.6).
const (
	SQLStateExclusion     = "23P01"
	SQLStateUnique        = "23505"
	SQLStateForeignKey    = "23503"
	SQLStateDeadlock      = "40P01"
	SQLStateSerialization = "40001"
)

// Kind classifies a mapped PostgreSQL error.
type Kind int

// Kinds of database errors.
const (
	KindExclusion Kind = iota + 1
	KindUnique
	KindForeignKey
	KindDeadlock
	KindSerialization
)

func (k Kind) String() string {
	switch k {
	case KindExclusion:
		return "exclusion"
	case KindUnique:
		return "unique"
	case KindForeignKey:
		return "foreign_key"
	case KindDeadlock:
		return "deadlock"
	case KindSerialization:
		return "serialization"
	default:
		return "unknown"
	}
}

// Error is a PostgreSQL error the application handles. Use case code turns
// Kind and Constraint into a route-specific error code.
type Error struct {
	Kind       Kind
	SQLState   string
	Constraint string
	Err        error
}

func (e *Error) Error() string {
	return fmt.Sprintf("database %s violation (%s, constraint %q): %v", e.Kind, e.SQLState, e.Constraint, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

// Retryable reports whether the whole transaction should run again.
func (e *Error) Retryable() bool { return e.Kind == KindDeadlock || e.Kind == KindSerialization }

// ErrNotFound is returned when a query that expects one row finds none.
var ErrNotFound = errors.New("repository: not found")

// MapError classifies err by SQLSTATE, never by message text. Errors that are
// not handled are returned unchanged; pgx.ErrNoRows becomes ErrNotFound.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	var already *Error
	if errors.As(err, &already) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	var kind Kind
	switch pgErr.Code {
	case SQLStateExclusion:
		kind = KindExclusion
	case SQLStateUnique:
		kind = KindUnique
	case SQLStateForeignKey:
		kind = KindForeignKey
	case SQLStateDeadlock:
		kind = KindDeadlock
	case SQLStateSerialization:
		kind = KindSerialization
	default:
		return err
	}
	return &Error{Kind: kind, SQLState: pgErr.Code, Constraint: pgErr.ConstraintName, Err: err}
}

// IsKind reports whether err is a mapped database error of kind k and returns
// its constraint name.
func IsKind(err error, k Kind) (string, bool) {
	var e *Error
	if errors.As(MapError(err), &e) && e.Kind == k {
		return e.Constraint, true
	}
	return "", false
}
