package repository

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// PushSubscription is a browser to save.
type PushSubscription struct {
	ID, UserID, SessionID, Endpoint, P256dh, Auth, Platform string
}

// SavePushSubscription saves a browser, or moves a known one to its new
// account, and returns its ID.
func SavePushSubscription(ctx context.Context, tx pgx.Tx, s PushSubscription, now time.Time) (subscriptionID string, created bool, err error) {
	err = tx.QueryRow(ctx, `SELECT subscription_id, created FROM push_subscription_save($1, $2, $3, $4, $5, $6, $7, $8)`,
		s.ID, s.UserID, s.SessionID, s.Endpoint, s.P256dh, s.Auth, s.Platform, now.UTC()).Scan(&subscriptionID, &created)
	return subscriptionID, created, MapError(err)
}

// RecordPushReceipt marks a delivery as shown. An unknown ID changes nothing.
func RecordPushReceipt(ctx context.Context, tx pgx.Tx, deliveryID string, now time.Time) error {
	_, err := tx.Exec(ctx, `SELECT push_receipt($1, $2)`, deliveryID, now.UTC())
	return MapError(err)
}

// ActionTokenRef is what the token of a notification button resolves to.
type ActionTokenRef struct {
	TokenID         pgtype.UUID
	UserID          string
	BookingID       string
	ProviderID      string
	AllowedActions  []string
	ExpectedVersion int32
	ExpiresAt       pgtype.Timestamptz
	UsedAt          pgtype.Timestamptz
	// MFAVerifiedAt is the latest two-step check in the person's live sessions.
	MFAVerifiedAt pgtype.Timestamptz
}

// LookupActionToken resolves the hash of a button token before any scope is
// set. Used and expired tokens resolve too.
func LookupActionToken(ctx context.Context, tx pgx.Tx, hash []byte) (ActionTokenRef, error) {
	rows, err := tx.Query(ctx, `SELECT token_id, user_id, booking_id, provider_id, allowed_actions, expected_version,
		expires_at, used_at, mfa_verified_at FROM action_token_lookup($1)`, hash)
	if err != nil {
		return ActionTokenRef{}, MapError(err)
	}
	ref, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[ActionTokenRef])
	return ref, MapError(err)
}
