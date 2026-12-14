package repository

import (
	"context"
	"fmt"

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
