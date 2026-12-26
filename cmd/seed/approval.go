package main

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform/id"
)

const (
	deskSubject = "tg_100002"
	deskName    = "Meron Alemu"
	deskPhone   = "+251911234568"

	approvalProviderID   = "prv_seed0000000000000002"
	approvalProviderSlug = "piassa-barbers"
	staffSamuelID        = "stf_seed0000000000000003"
	staffLiyaID          = "stf_seed0000000000000004"
	serviceShaveID       = "svc_seed0000000000000004"
	serviceColourID      = "svc_seed0000000000000005"
	policyFreeID         = "pol_seed0000000000000002"
	policyStrictID       = "pol_seed0000000000000003"
)

// seedApprovalProvider adds a business that approves each request by hand and
// is open every day. Shave can be cancelled free until it starts; hair colour
// needs three days' notice, so the next free times are always late to cancel.
func seedApprovalProvider(ctx context.Context, tx pgx.Tx, ownerID, deskID string) error {
	now := time.Now().UTC()
	steps := []struct {
		what string
		sql  string
		args []any
	}{
		{"provider", `INSERT INTO providers (
				id, slug, name, category, description, business_phone_e164, location, landmark, sub_city, region,
				status, booking_mode, max_future_bookings_per_customer, verified_at, created_at, updated_at
			) VALUES ($1, $2, 'Piassa Barbers', 'barber', 'Shaves and hair colour, by request.', '+251911000124',
				ST_SetSRID(ST_MakePoint(38.7525, 9.0370), 4326)::geography,
				'Behind the Piassa post office', 'Arada', 'Addis Ababa', 'verified', 'approval', 5, $3, $3, $3)
			ON CONFLICT (id) DO NOTHING`, []any{approvalProviderID, approvalProviderSlug, now}},
		{"memberships", `INSERT INTO memberships (id, provider_id, user_id, role, created_at)
			VALUES ('mbr_seed0000000000000002', $1, $2, 'owner', $4), ('mbr_seed0000000000000003', $1, $3, 'receptionist', $4)
			ON CONFLICT DO NOTHING`, []any{approvalProviderID, ownerID, deskID, now}},
		{"staff", `INSERT INTO staff (id, provider_id, display_name, created_at, updated_at)
			VALUES ($1, $3, 'Samuel', $4, $4), ($2, $3, 'Liya', $4, $4)
			ON CONFLICT (id) DO NOTHING`, []any{staffSamuelID, staffLiyaID, approvalProviderID, now}},
		{"policies", `INSERT INTO policy_versions (
				id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
				deposit_type, deposit_value, created_by_user_id, created_at
			) VALUES ($1, $3, 0, 'none', 2, 'none', 0, $4, $5), ($2, $3, 72, 'strike', 2, 'none', 0, $4, $5)
			ON CONFLICT (id) DO NOTHING`, []any{policyFreeID, policyStrictID, approvalProviderID, ownerID, now}},
		{"default policy", `UPDATE providers SET default_policy_version_id = $2
			WHERE id = $1 AND default_policy_version_id IS NULL`, []any{approvalProviderID, policyFreeID}},
		{"services", `INSERT INTO services (
				id, provider_id, name, duration_minutes, price_minor, currency, policy_version_id, created_at, updated_at
			) VALUES ($1, $3, 'Shave', 20, 15000, 'ETB', NULL, $5, $5), ($2, $3, 'Hair colour', 60, 120000, 'ETB', $4, $5, $5)
			ON CONFLICT (id) DO NOTHING`, []any{serviceShaveID, serviceColourID, approvalProviderID, policyStrictID, now}},
	}
	for _, s := range steps {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("seed approval %s: %w", s.what, err)
		}
	}
	for i, staff := range []any{nil, staffSamuelID, staffLiyaID} { // nil: opening hours
		for wd := range 7 {
			if _, err := tx.Exec(ctx, `INSERT INTO schedule_rules (id, provider_id, staff_id, weekday, start_local, end_local, effective_from)
				VALUES ($1, $2, $3, $4, '08:00', '20:00', '2026-01-01') ON CONFLICT (id) DO NOTHING`,
				fmt.Sprintf("srl_seed%016d", 101+7*i+wd), approvalProviderID, staff, wd); err != nil {
				return fmt.Errorf("seed approval schedule: %w", err)
			}
		}
		if staff == nil {
			continue
		}
		for _, service := range []string{serviceShaveID, serviceColourID} {
			if _, err := tx.Exec(ctx, `INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at)
				VALUES ($1, $2, $3, $4, $5) ON CONFLICT (staff_id, service_id) DO NOTHING`,
				id.NewUUID(), approvalProviderID, staff, service, now); err != nil {
				return fmt.Errorf("seed approval eligibility: %w", err)
			}
		}
	}
	return nil
}
