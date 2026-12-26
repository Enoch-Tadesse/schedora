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
// The admin signs in with the subject tg_100003. "seed make-admin <subject>"
// makes another one.
//
// "seed demo" adds more businesses with pictures, a busy calendar, a customer
// and cases for the admin; run it after the plain seed.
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
	"strconv"
	"time"

	// Embedded zone database: provider zones must load in minimal images.
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"

	"github.com/schedora/schedora/internal/platform"
	"github.com/schedora/schedora/internal/platform/auth"
	"github.com/schedora/schedora/internal/platform/id"
	"github.com/schedora/schedora/internal/usecase"
)

// Fixed IDs keep the seed idempotent and easy to reference from tests.
const (
	providerID     = "prv_seed0000000000000001"
	providerSlug   = "juniper-hair-studio"
	staffHannahID  = "stf_seed0000000000000001"
	staffDavidID   = "stf_seed0000000000000002"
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
	if len(os.Args) == 2 && os.Args[1] == "demo" {
		return runDemo(ctx, conn)
	}
	if len(os.Args) == 3 && os.Args[1] == "make-admin" {
		return makeAdmin(ctx, conn, os.Args[2])
	}
	if len(os.Args) == 3 && os.Args[1] == "search-load" {
		return seedSearchLoad(ctx, conn, os.Args[2])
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

	ownerID, err := ensureUser(ctx, tx, usecase.DemoOwner.Subject, usecase.DemoOwner.DisplayName, usecase.DemoOwner.Phone)
	if err != nil {
		return err
	}
	if err := seedProvider(ctx, tx, ownerID); err != nil {
		return err
	}
	if err := seedSchedules(ctx, tx, ownerID); err != nil {
		return err
	}
	deskID, err := ensureUser(ctx, tx, usecase.DemoFrontDesk.Subject, usecase.DemoFrontDesk.DisplayName, usecase.DemoFrontDesk.Phone)
	if err != nil {
		return err
	}
	if err := seedApprovalProvider(ctx, tx, ownerID, deskID); err != nil {
		return err
	}
	if err := ensureAdmin(ctx, tx, usecase.DemoAdmin.Subject, usecase.DemoAdmin.DisplayName); err != nil {
		return err
	}
	year := time.Now().In(newYork()).Year()
	if err := seedHolidays(ctx, tx, year); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	fmt.Printf("seeded provider %s (%s), owner %s signs in as Telegram %s\n", providerID, providerSlug, ownerID, usecase.DemoOwner.Subject)
	fmt.Printf("seeded provider %s (%s), receptionist signs in as Telegram %s\n", approvalProviderID, approvalProviderSlug, usecase.DemoFrontDesk.Subject)
	fmt.Printf("seeded admin %s, signs in as Telegram %s\n", usecase.DemoAdmin.DisplayName, usecase.DemoAdmin.Subject)
	fmt.Printf("seeded schedules for Hannah and David and the %d public holidays\n", year)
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

// makeAdmin gives the account behind a Telegram subject the admin role, and
// creates it if it has never signed in. Admins are made nowhere else.
func makeAdmin(ctx context.Context, conn *pgx.Conn, subject string) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := ensureAdmin(ctx, tx, subject, usecase.DemoAdmin.DisplayName); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ensureAdmin(ctx context.Context, tx pgx.Tx, subject, name string) error {
	userID, err := ensureUser(ctx, tx, subject, name, "")
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET platform_role = 'admin' WHERE id = $1`, userID); err != nil {
		return fmt.Errorf("make admin: %w", err)
	}
	return nil
}

// seedSearchLoad adds count synthetic businesses around Manhattan, each with
// three services and next open slots, for tests/load/search.js.
func seedSearchLoad(ctx context.Context, conn *pgx.Conn, count string) error {
	n, err := strconv.Atoi(count)
	if err != nil || n < 1 || n > 99_999 {
		return fmt.Errorf("%q is not a number from 1 to 99999", count)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	for _, s := range []struct {
		what string
		sql  string
		args []any
	}{
		// The golden angle spreads the businesses evenly over 25 km.
		{"providers", `INSERT INTO providers (id, slug, name, category, business_phone_e164, location, landmark, sub_city, region, status,
				review_count, rating_sum, reliability_score, verified_at, created_at, updated_at)
			SELECT 'prv_1' || lpad(i::text, 19, '0'), 'load-' || i, (ARRAY['Willow', 'Harbor', 'Maple', 'Union', 'Lucy'])[1 + i % 5] || ' Studio ' || i,
				(ARRAY['salon', 'barber', 'clinic', 'tutor', 'spa', 'other'])[1 + i % 6], '+12125550123',
				ST_Project(ST_SetSRID(ST_MakePoint(-73.9857, 40.7484), 4326)::geography, 25000 * sqrt(i::float8 / $1::int), i * 2.39996),
				'Behind the market', 'SoHo', 'New York', 'verified', i % 40, (i % 40) * (3 + i % 3), 100 - i % 41, now(), now(), now()
			FROM generate_series(1, $1::int) i ON CONFLICT DO NOTHING`, []any{n}},
		{"policies", `INSERT INTO policy_versions (id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
				deposit_type, deposit_value, created_by_user_id, created_at)
			SELECT 'pol_1' || right(p.id, 19), p.id, 24, 'strike', 2, 'none', 0, (SELECT user_id FROM identities WHERE subject = $1), now()
			FROM providers p WHERE p.slug LIKE 'load-%' ON CONFLICT DO NOTHING`, []any{usecase.DemoOwner.Subject}},
		{"default policies", `UPDATE providers SET default_policy_version_id = 'pol_1' || right(id, 19) WHERE slug LIKE 'load-%'`, nil},
		{"staff", `INSERT INTO staff (id, provider_id, display_name, created_at, updated_at)
			SELECT 'stf_1' || right(p.id, 19), p.id, 'Hannah', now(), now() FROM providers p WHERE p.slug LIKE 'load-%' ON CONFLICT DO NOTHING`, nil},
		{"services", `INSERT INTO services (id, provider_id, name, duration_minutes, price_minor, currency, created_at, updated_at)
			SELECT 'svc_' || k || right(p.id, 19), p.id, (ARRAY['Haircut', 'Massage', 'Consultation'])[k], 30 * k, 4000 * k + 100 * (right(p.id, 3)::int % 90), 'USD', now(), now()
			FROM providers p, generate_series(1, 3) k WHERE p.slug LIKE 'load-%' ON CONFLICT DO NOTHING`, nil},
		{"eligibility", `INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at)
			SELECT gen_random_uuid(), s.provider_id, 'stf_1' || right(s.provider_id, 19), s.id, now()
			FROM services s JOIN providers p ON p.id = s.provider_id WHERE p.slug LIKE 'load-%' ON CONFLICT DO NOTHING`, nil},
		{"slots", `INSERT INTO next_open_slots (provider_id, service_id, slot_start, staff_id, computed_at)
			SELECT s.provider_id, s.id, date_trunc('hour', now()) + (24 + right(s.id, 3)::int % 72) * interval '1 hour', 'stf_1' || right(s.provider_id, 19), now()
			FROM services s JOIN providers p ON p.id = s.provider_id WHERE p.slug LIKE 'load-%' ON CONFLICT DO NOTHING`, nil},
	} {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("seed %s: %w", s.what, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	if _, err := conn.Exec(ctx, `ANALYZE providers, services, staff_services, next_open_slots`); err != nil {
		return fmt.Errorf("analyze: %w", err)
	}
	fmt.Printf("seeded %d businesses to search\n", n)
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
		 VALUES ($1, $2, NULLIF($3, ''), $3 <> '', $4, $4, $4)`,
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
				landmark, sub_city, region, status, payment_instructions, verified_at, created_at, updated_at
			) VALUES ($1, $2, 'Juniper Hair Studio', 'salon', 'Cuts, braids and beard care just off Prince Street.', '+12125550123',
				ST_SetSRID(ST_MakePoint(-74.0008, 40.7252), 4326)::geography,
				'Second floor above the corner pharmacy', 'SoHo', 'New York', 'verified',
				'Send the deposit with Zelle to 212 555 0123 and keep the reference.', $3, $3, $3)
			ON CONFLICT (id) DO NOTHING`, []any{providerID, providerSlug, now}},
		{"owner membership", `INSERT INTO memberships (id, provider_id, user_id, role, created_at)
			SELECT $1, $2, $3, 'owner', $4
			WHERE NOT EXISTS (SELECT 1 FROM memberships WHERE provider_id = $2 AND user_id = $3 AND removed_at IS NULL)
			ON CONFLICT (id) DO NOTHING`, []any{membershipID, providerID, ownerID, now}},
		{"staff", `INSERT INTO staff (id, provider_id, display_name, created_at, updated_at)
			VALUES ($1, $3, 'Hannah', $4, $4), ($2, $3, 'David', $4, $4)
			ON CONFLICT (id) DO NOTHING`, []any{staffHannahID, staffDavidID, providerID, now}},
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
				($1, $4, 'Haircut', 'Wash-free cut and style.', 45, 0, 10, 6500, 'USD', false, $5, $5),
				($2, $4, 'Box braids', 'Medium braids, hair included.', 240, 0, 15, 24000, 'USD', false, $5, $5),
				($3, $4, 'Beard trim', NULL, 20, 0, 5, 2500, 'USD', false, $5, $5)
			ON CONFLICT (id) DO NOTHING`, []any{serviceCutID, serviceBraidID, serviceBeardID, providerID, now}},
		{"option", `INSERT INTO service_options (id, provider_id, service_id, name, extra_minutes, extra_price_minor, created_at, updated_at)
			VALUES ($1, $2, $3, 'Hair wash', 15, 1500, $4, $4)
			ON CONFLICT (id) DO NOTHING`, []any{optionWashID, providerID, serviceCutID, now}},
	}
	for _, s := range steps {
		if _, err := tx.Exec(ctx, s.sql, s.args...); err != nil {
			return fmt.Errorf("seed %s: %w", s.what, err)
		}
	}
	pairs := [][2]string{
		{staffHannahID, serviceCutID}, {staffHannahID, serviceBraidID},
		{staffDavidID, serviceCutID}, {staffDavidID, serviceBeardID},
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
