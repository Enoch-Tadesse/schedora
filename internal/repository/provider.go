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
	return switchScope(ctx, tx, Scope{Kind: ScopeProvider, UserID: userID, ProviderID: providerID},
		Scope{Kind: ScopeCustomer, UserID: userID}, fn)
}

// InCustomerScope is the reverse: the front desk's booking for a customer ends
// that customer's own lapsed requests, which may be at other businesses. It
// restores the scope back afterwards.
func InCustomerScope(ctx context.Context, tx pgx.Tx, customerID string, back Scope, fn func() error) error {
	return switchScope(ctx, tx, Scope{Kind: ScopeCustomer, UserID: customerID}, back, fn)
}

// InScope runs fn in the scope to, then returns to the scope back.
func InScope(ctx context.Context, tx pgx.Tx, to, back Scope, fn func() error) error {
	return switchScope(ctx, tx, to, back, fn)
}

// ManageTokenRef is what a manage link resolves to.
type ManageTokenRef struct {
	TokenID    pgtype.UUID
	BookingID  string
	ProviderID string
	// AccountID is the customer account of the booking, if it has one.
	AccountID pgtype.Text
}

// LookupManageToken resolves the hash of a manage-link token before any scope
// is set. Used and expired tokens resolve too.
func LookupManageToken(ctx context.Context, tx pgx.Tx, hash []byte) (ManageTokenRef, error) {
	rows, err := tx.Query(ctx, `SELECT token_id, booking_id, provider_id, booking_account_id FROM manage_token_lookup($1)`, hash)
	if err != nil {
		return ManageTokenRef{}, MapError(err)
	}
	ref, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[ManageTokenRef])
	return ref, MapError(err)
}

func switchScope(ctx context.Context, tx pgx.Tx, to, back Scope, fn func() error) error {
	if err := applyScope(ctx, tx, to); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	return applyScope(ctx, tx, back)
}

// ClaimCodeRef is what a typed claim code resolves to.
type ClaimCodeRef struct {
	ClaimID    pgtype.UUID
	AttendeeID string
	ProviderID string
}

// LookupClaimCode finds the live code a customer typed. A wrong or expired
// code, or the same digits live at two businesses, returns ErrNotFound.
func LookupClaimCode(ctx context.Context, tx pgx.Tx, code string, now time.Time) (ClaimCodeRef, error) {
	rows, err := tx.Query(ctx, `SELECT claim_id, attendee_id, provider_id FROM claim_code_lookup($1, $2)`, code, now.UTC())
	if err != nil {
		return ClaimCodeRef{}, MapError(err)
	}
	refs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ClaimCodeRef])
	if err != nil {
		return ClaimCodeRef{}, MapError(err)
	}
	if len(refs) != 1 {
		return ClaimCodeRef{}, MapError(pgx.ErrNoRows)
	}
	return refs[0], nil
}

// ClaimCodeLive reports whether the digits are in use, so that no two live
// codes are the same.
func ClaimCodeLive(ctx context.Context, tx pgx.Tx, code string, now time.Time) (bool, error) {
	var live bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM claim_code_lookup($1, $2))`, code, now.UTC()).Scan(&live)
	return live, MapError(err)
}

// CheckStaffFeedKey reports whether keyHash opens the staff calendar's feed. A
// wrong key returns ErrNotFound.
func CheckStaffFeedKey(ctx context.Context, tx pgx.Tx, staffID string, keyHash []byte) error {
	var got string
	return MapError(tx.QueryRow(ctx, `SELECT staff_id FROM staff_feed_lookup($1, $2)`, staffID, keyHash).Scan(&got))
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
