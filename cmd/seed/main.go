// Command seed fills a local database with two verified providers for
// development and end-to-end tests (S04-T11). It is development-only: it
// refuses to run unless APP_ENV is development or test.
//
// The owner is the fake sign-in service's default Telegram persona, so
// signing in locally with "Continue" lands in the seeded provider area. The
// second provider answers each request by hand; its receptionist signs in with
// the subject tg_100002 and needs no two-step verification.
// Running it twice changes nothing.
//
// "seed start-booking <booking ID>" makes a confirmed booking start 20 minutes
// ago. "seed manage-link <booking ID>" instead gives a booking a new manage link and
// prints it: only hashes are stored, so tests can't read the link that a
// customer was sent.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	// Embedded zone database: provider zones must load in minimal images.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
)

// Fixed IDs keep the seed idempotent and easy to reference from tests.
const (
	ownerSubject   = "tg_100001"
	ownerName      = "Abebe Kebede"
	ownerPhone     = "+251911234567"
	providerID     = "prv_seed0000000000000001"
	providerSlug   = "bole-hair-studio"
	staffHanaID    = "stf_seed0000000000000001"
	staffDawitID   = "stf_seed0000000000000002"
	serviceCutID   = "svc_seed0000000000000001"
	serviceBraidID = "svc_seed0000000000000002"
	serviceBeardID = "svc_seed0000000000000003"
	optionWashID   = "opt_seed0000000000000001"
	policyID       = "pol_seed0000000000000001"
	membershipID   = "mbr_seed0000000000000001"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	env := os.Getenv("APP_ENV")
	if env == "" {
		env = platform.EnvDevelopment
	}
	if env != platform.EnvDevelopment && env != platform.EnvTest {
		return fmt.Errorf("refusing to seed with APP_ENV=%s; the seed is development-only", env)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(ctx) }()

	if len(os.Args) == 3 && os.Args[1] == "manage-link" {
		return printManageLink(ctx, conn, os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == "start-booking" {
		return startBooking(ctx, conn, os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == "verify-provider" {
		return verifyProvider(ctx, conn, os.Args[2])
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// The seed writes as the database owner; admin scope keeps RLS-aware
	// triggers and defaults consistent if the role ever changes.
	if _, err := tx.Exec(ctx, `SELECT set_config('app.scope', 'admin', true)`); err != nil {
		return fmt.Errorf("set scope: %w", err)
	}

	ownerID, err := ensureUser(ctx, tx, ownerSubject, ownerName, ownerPhone)
	if err != nil {
		return err
	}
	if err := seedProvider(ctx, tx, ownerID); err != nil {
		return err
	}
	if err := seedSchedules(ctx, tx, ownerID); err != nil {
		return err
	}
	deskID, err := ensureUser(ctx, tx, deskSubject, deskName, deskPhone)
	if err != nil {
		return err
	}
	if err := seedApprovalProvider(ctx, tx, ownerID, deskID); err != nil {
		return err
	}
	year := time.Now().In(addisAbaba()).Year()
	if err := seedHolidays(ctx, tx, year); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	fmt.Printf("seeded provider %s (%s), owner %s signs in as Telegram %s\n", providerID, providerSlug, ownerID, ownerSubject)
	fmt.Printf("seeded provider %s (%s), receptionist signs in as Telegram %s\n", approvalProviderID, approvalProviderSlug, deskSubject)
	fmt.Printf("seeded schedules for Hana and Dawit and the %d public holidays (movable ones tentative)\n", year)
	return nil
}

func printManageLink(ctx context.Context, conn *pgx.Conn, bookingID string) error {
	token, hash, err := auth.GenerateOpaqueToken()
	if err != nil {
		return err
	}
	tag, err := conn.Exec(ctx, `UPDATE manage_tokens SET token_hash = $2 WHERE booking_id = $1 AND consumed_at IS NULL`, bookingID, hash)
	if err != nil {
		return fmt.Errorf("replace manage link: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("booking %s has no live manage link", bookingID)
	}
	fmt.Println("/m/" + token)
	return nil
}

// startBooking moves a confirmed booking so that it began 20 minutes ago,
// which is past the grace period.
func startBooking(ctx context.Context, conn *pgx.Conn, bookingID string) error {
	tag, err := conn.Exec(ctx, `
		UPDATE bookings b
		SET appointment_during = tstzrange(lower(appointment_during) - s.by, upper(appointment_during) - s.by, '[)'),
		    staff_blocked_during = tstzrange(lower(staff_blocked_during) - s.by, upper(staff_blocked_during) - s.by, '[)')
		FROM (SELECT id, lower(appointment_during) - (date_trunc('minute', now()) - interval '20 minutes') AS by FROM bookings) s
		WHERE b.id = $1 AND s.id = b.id AND b.status = 'confirmed'`, bookingID)
	if err != nil {
		return fmt.Errorf("start booking: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("no confirmed booking %s", bookingID)
	}
	return nil
}

// verifyProvider lets a business that registered in the app take bookings,
// as an approved application would.
func verifyProvider(ctx context.Context, conn *pgx.Conn, slug string) error {
	tag, err := conn.Exec(ctx, `UPDATE providers SET status = 'verified', updated_at = now() WHERE slug = $1 AND status = 'applied'`, slug)
	if err != nil {
		return fmt.Errorf("verify provider: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("no provider %s waiting for verification", slug)
	}
	return nil
}

// ensureUser reuses the user behind a Telegram identity, or creates it.
func ensureUser(ctx context.Context, tx pgx.Tx, subject, name, phone string) (string, error) {
	var userID string
	err := tx.QueryRow(ctx,
		`SELECT user_id FROM identities WHERE provider = 'telegram' AND subject = $1`, subject).Scan(&userID)
	if err == nil {
		return userID, ensureSelfAttendee(ctx, tx, userID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("find identity: %w", err)
	}
	userID = id.New(id.User)
	now := time.Now().UTC()
	if _, err := tx.Exec(ctx,
		`INSERT INTO users (id, display_name, phone_e164, phone_verified, created_at, updated_at, last_active_at)
		 VALUES ($1, $2, $3, true, $4, $4, $4)`,
		userID, name, phone, now); err != nil {
		return "", fmt.Errorf("insert user: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO identities (id, user_id, provider, subject, last_sign_in_at) VALUES ($1, $2, 'telegram', $3, $4)`,
		id.New(id.Identity), userID, subject, now); err != nil {
		return "", fmt.Errorf("insert identity: %w", err)
	}
	return userID, ensureSelfAttendee(ctx, tx, userID)
}

// ensureSelfAttendee gives the account the self profile that sign-in creates.
func ensureSelfAttendee(ctx context.Context, tx pgx.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `INSERT INTO attendee_profiles (id, kind, display_name, phone_e164, phone_verified, owner_user_id)
		SELECT $1, 'self', display_name, phone_e164, phone_verified, id FROM users WHERE id = $2
		ON CONFLICT (owner_user_id) WHERE kind = 'self' DO NOTHING`,
		id.New(id.AttendeeProfile), userID); err != nil {
		return fmt.Errorf("insert self attendee: %w", err)
	}
	return nil
}

func seedProvider(ctx context.Context, tx pgx.Tx, ownerID string) error {
	now := time.Now().UTC()
	steps := []struct {
		what string
		sql  string
		args []any
	}{
		{"provider", `INSERT INTO providers (
				id, slug, name, category, description, business_phone_e164, location,
				landmark, sub_city, woreda, region, status, payment_instructions, verified_at, created_at, updated_at
			) VALUES ($1, $2, 'Bole Hair Studio', 'salon', 'Cuts, braids and beard care near Edna Mall.', '+251911000123',
				ST_SetSRID(ST_MakePoint(38.7891, 8.9965), 4326)::geography,
				'Second floor above the Edna Mall pharmacy', 'Bole', '03', 'Addis Ababa', 'verified',
				'Send the deposit with telebirr to 0911 000 123 and keep the reference.', $3, $3, $3)
			ON CONFLICT (id) DO NOTHING`, []any{providerID, providerSlug, now}},
		{"owner membership", `INSERT INTO memberships (id, provider_id, user_id, role, created_at)
			SELECT $1, $2, $3, 'owner', $4
			WHERE NOT EXISTS (SELECT 1 FROM memberships WHERE provider_id = $2 AND user_id = $3 AND removed_at IS NULL)
			ON CONFLICT (id) DO NOTHING`, []any{membershipID, providerID, ownerID, now}},
		{"staff", `INSERT INTO staff (id, provider_id, display_name, created_at, updated_at)
			VALUES ($1, $3, 'Hana', $4, $4), ($2, $3, 'Dawit', $4, $4)
			ON CONFLICT (id) DO NOTHING`, []any{staffHanaID, staffDawitID, providerID, now}},
		{"policy", `INSERT INTO policy_versions (
				id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
				deposit_type, deposit_value, created_by_user_id, created_at
			) VALUES ($1, $2, 24, 'strike', 2, 'none', 0, $3, $4)
			ON CONFLICT (id) DO NOTHING`, []any{policyID, providerID, ownerID, now}},
		{"default policy", `UPDATE providers SET default_policy_version_id = $2
			WHERE id = $1 AND default_policy_version_id IS NULL`, []any{providerID, policyID}},
		{"services", `INSERT INTO services (
				id, provider_id, name, description, duration_minutes, buffer_before_minutes,
				buffer_after_minutes, price_minor, currency, sensitive, created_at, updated_at
			) VALUES
				($1, $4, 'Haircut', 'Wash-free cut and style.', 45, 0, 10, 50000, 'ETB', false, $5, $5),
				($2, $4, 'Box braids', 'Medium braids, hair included.', 240, 0, 15, 250000, 'ETB', false, $5, $5),
				($3, $4, 'Beard trim', NULL, 20, 0, 5, 20000, 'ETB', false, $5, $5)
			ON CONFLICT (id) DO NOTHING`, []any{serviceCutID, serviceBraidID, serviceBeardID, providerID, now}},
		{"option", `INSERT INTO service_options (id, provider_id, service_id, name, extra_minutes, extra_price_minor, created_at, updated_at)
			VALUES ($1, $2, $3, 'Hair wash', 15, 10000, $4, $4)
			ON CONFLICT (id) DO NOTHING`, []any{optionWashID, providerID, serviceCutID, now}},
	}
	for _, s := range steps {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("seed %s: %w", s.what, err)
		}
	}
	pairs := [][2]string{
		{staffHanaID, serviceCutID}, {staffHanaID, serviceBraidID},
		{staffDawitID, serviceCutID}, {staffDawitID, serviceBeardID},
	}
	for _, p := range pairs {
		if _, err := tx.Exec(ctx, `INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT (staff_id, service_id) DO NOTHING`,
			id.NewUUID(), providerID, p[0], p[1], now); err != nil {
			return fmt.Errorf("seed eligibility: %w", err)
		}
	}
	return nil
}
