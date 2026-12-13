package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/schedora/schedora/internal/repository/sqlcgen"
)

// RefreshSessionLookup holds the pre-auth result of looking up a session by token hash.
type RefreshSessionLookup struct {
	SessionID       pgtype.UUID
	UserID          string
	MatchedPrevious bool
}

// TombstoneMatch is a non-expired identity tombstone matched at first sign-in.
type TombstoneMatch struct {
	ID             pgtype.UUID
	ActiveStrikes  int16
	WasUnderReview bool
	ExpiresAt      time.Time
}

// LookupIdentityUserID calls the SECURITY DEFINER helper to resolve an existing
// user_id for (provider, subject) before opening a customer-scoped transaction.
func LookupIdentityUserID(ctx context.Context, tx pgx.Tx, provider, subject string) (string, error) {
	var userID pgtype.Text
	err := tx.QueryRow(ctx, `SELECT auth_lookup_identity($1, $2)`, provider, subject).Scan(&userID)
	if err != nil {
		return "", fmt.Errorf("lookup identity: %w", err)
	}
	if !userID.Valid {
		return "", ErrNotFound
	}
	return userID.String, nil
}

// LookupSessionByRefreshHash calls the SECURITY DEFINER helper to resolve a session
// by either its active refresh_token_hash or previous_token_hash.
func LookupSessionByRefreshHash(ctx context.Context, tx pgx.Tx, tokenHash []byte) (RefreshSessionLookup, error) {
	var out RefreshSessionLookup
	err := tx.QueryRow(ctx,
		`SELECT session_id, user_id, matched_previous FROM auth_lookup_session_by_refresh_hash($1)`,
		tokenHash,
	).Scan(&out.SessionID, &out.UserID, &out.MatchedPrevious)
	if err != nil {
		return RefreshSessionLookup{}, MapError(err)
	}
	return out, nil
}

// LookupTombstones calls the SECURITY DEFINER helper to check unexpired tombstones
// matching identityHMAC or phoneHMAC.
func LookupTombstones(ctx context.Context, tx pgx.Tx, identityHMAC, phoneHMAC []byte, now time.Time) ([]TombstoneMatch, error) {
	var phoneArg any
	if len(phoneHMAC) > 0 {
		phoneArg = phoneHMAC
	}
	rows, err := tx.Query(ctx,
		`SELECT id, active_strikes, was_under_review, expires_at FROM auth_lookup_tombstones($1, $2, $3)`,
		identityHMAC, phoneArg, now.UTC(),
	)
	if err != nil {
		return nil, fmt.Errorf("lookup tombstones: %w", err)
	}
	defer rows.Close()

	var out []TombstoneMatch
	for rows.Next() {
		var m TombstoneMatch
		var exp pgtype.Timestamptz
		if err := rows.Scan(&m.ID, &m.ActiveStrikes, &m.WasUnderReview, &exp); err != nil {
			return nil, fmt.Errorf("scan tombstone: %w", err)
		}
		m.ExpiresAt = exp.Time.UTC()
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tombstones: %w", err)
	}
	return out, nil
}

// Queries returns a sqlc Queries bound to tx.
func Queries(tx pgx.Tx) *sqlcgen.Queries {
	return sqlcgen.New(tx)
}

// ParseUUID converts a UUID string into pgtype.UUID.
func ParseUUID(s string) (pgtype.UUID, error) {
	var u pgtype.UUID
	if err := u.Scan(s); err != nil {
		return pgtype.UUID{}, fmt.Errorf("parse uuid: %w", err)
	}
	return u, nil
}

// MustUUIDBytes wraps a 16-byte UUID array into pgtype.UUID.
func MustUUIDBytes(b [16]byte) pgtype.UUID {
	return pgtype.UUID{Bytes: b, Valid: true}
}

// OptionalText converts a string to pgtype.Text (NULL when empty).
func OptionalText(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

// OptionalTimestamptz converts a *time.Time to pgtype.Timestamptz.
func OptionalTimestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}

// Timestamptz wraps a non-zero time.Time in UTC.
func Timestamptz(t time.Time) pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: t.UTC(), Valid: true}
}
