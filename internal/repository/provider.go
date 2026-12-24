package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// NarrowToStaff sets app.staff_id for the rest of a provider-scoped
// transaction, after the membership resolver finds a staff-role caller. RLS
// then limits tables with a staff column to that calendar (TSP §6.1).
func NarrowToStaff(ctx context.Context, tx pgx.Tx, staffID string) error {
	if _, err := tx.Exec(ctx, `SELECT set_config('app.staff_id', $1, true)`, staffID); err != nil {
		return fmt.Errorf("narrow scope to staff: %w", err)
	}
	return nil
}

// MemberInviteRef is what an invite token resolves to before any scope is set.
type MemberInviteRef struct {
	InviteID   pgtype.UUID
	ProviderID string
}

// LookupMemberInvite resolves a hashed invite token through the SECURITY
// DEFINER helper. A wrong token returns ErrNotFound.
func LookupMemberInvite(ctx context.Context, tx pgx.Tx, tokenHash []byte) (MemberInviteRef, error) {
	var out MemberInviteRef
	err := tx.QueryRow(ctx,
		`SELECT invite_id, provider_id FROM member_invite_lookup($1)`, tokenHash,
	).Scan(&out.InviteID, &out.ProviderID)
	if err != nil {
		return MemberInviteRef{}, MapError(err)
	}
	return out, nil
}

// InProviderScope runs fn with the transaction's scope switched to
// providerID, then restores the customer scope. A customer's booking works on
// the business's calendar: it locks staff, expires other customers' overdue
// holds and inserts the row, none of which the customer scope may touch.
// When fn fails the caller rolls back, which also restores the settings.
func InProviderScope(ctx context.Context, tx pgx.Tx, userID, providerID string, fn func() error) error {
	set := func(kind ScopeKind, provider string) error {
		if _, err := tx.Exec(ctx,
			`SELECT set_config('app.scope', $1, true), set_config('app.user_id', $2, true),
			        set_config('app.provider_id', $3, true), set_config('app.staff_id', '', true)`,
			string(kind), userID, provider); err != nil {
			return fmt.Errorf("switch scope to %s: %w", kind, err)
		}
		return nil
	}
	if err := set(ScopeProvider, providerID); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	return set(ScopeCustomer, "")
}

// BusyRange is one stretch of blocked staff time.
type BusyRange struct {
	StaffID    string
	Start, End time.Time
}

// ActiveBookingRanges returns the blocked ranges of active bookings through
// the SECURITY DEFINER availability function, the only view public and
// customer scopes have of other people's bookings (TSP §6.1).
func ActiveBookingRanges(ctx context.Context, tx pgx.Tx, providerID string, staffIDs []string, from, to, now time.Time) ([]BusyRange, error) {
	rows, err := tx.Query(ctx,
		`SELECT staff_id, start_at, end_at FROM availability_booking_ranges($1, $2, $3, $4, $5)`,
		providerID, staffIDs, from.UTC(), to.UTC(), now.UTC())
	if err != nil {
		return nil, fmt.Errorf("active booking ranges: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[BusyRange])
	if err != nil {
		return nil, fmt.Errorf("active booking ranges: %w", err)
	}
	return out, nil
}
