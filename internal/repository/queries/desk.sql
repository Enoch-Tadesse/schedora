-- The front desk: calendar, walk-ins, claim codes and feeds (TSP §4.17, S07).

-- name: ListCalendarBookings :many
-- Bookings that hold or held time in the range. Declined, cancelled and
-- expired ones, overdue requests included, are left out.
SELECT
    b.id, b.version, b.status, b.staff_id, b.payment_status, b.created_by_role, b.override_reason,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    lower(b.staff_blocked_during)::timestamptz AS blocked_start_at,
    upper(b.staff_blocked_during)::timestamptz AS blocked_end_at,
    b.snapshot, a.display_name AS attendee_name, a.phone_e164, a.phone_verified,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS open_report,
    EXISTS (
        SELECT 1 FROM reminders m
        WHERE m.booking_id = b.id AND m.status = 'undelivered' AND m.appointment_start = lower(b.appointment_during)
    ) AS reminder_undelivered,
    (b.booking_account_id IS NOT NULL AND b.status IN ('pending', 'confirmed') AND lower(b.appointment_during) > @now::timestamptz
        AND NOT user_has_push(b.booking_account_id))::boolean AS customer_unreachable
FROM bookings b
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.provider_id = @provider_id
  AND (sqlc.narg('staff_id')::text IS NULL OR b.staff_id = sqlc.narg('staff_id')::text)
  AND b.appointment_during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
  AND b.status NOT IN ('declined', 'cancelled', 'expired')
  AND (b.status <> 'pending' OR b.expires_at > @now::timestamptz)
ORDER BY lower(b.appointment_during), b.id;

-- name: ListCalendarStaff :many
-- Who has a column in the calendar: everyone who works here, and those who
-- left on the days they have bookings.
SELECT s.id, s.display_name, (s.deleted_at IS NOT NULL)::boolean AS removed
FROM staff s
WHERE s.provider_id = @provider_id
  AND (s.deleted_at IS NULL OR EXISTS (
    SELECT 1 FROM bookings b
    WHERE b.staff_id = s.id AND b.appointment_during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
      AND b.status NOT IN ('pending', 'declined', 'cancelled', 'expired')
  ))
ORDER BY s.created_at, s.id;

-- name: GetDeskBooking :one
-- What the business sees of a booking besides the Booking itself.
SELECT
    b.created_by_role, b.override_reason, a.kind, a.phone_e164, a.phone_verified,
    (a.kind = 'walk_in' AND a.claimed_by_user_id IS NULL)::boolean AS claimable,
    (b.booking_account_id IS NOT NULL)::boolean AS has_account, p.grace_minutes
FROM bookings b
JOIN providers p ON p.id = b.provider_id
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.id = @id AND b.provider_id = @provider_id;

-- name: SearchProviderAttendees :many
-- Walk-ins of this business and people it booked in the last 12 months.
SELECT a.id, a.kind, a.display_name, a.phone_e164, a.phone_verified
FROM attendee_profiles a
WHERE a.deleted_at IS NULL
  AND (
      (a.kind = 'walk_in' AND a.provider_id = @provider_id::text)
      OR EXISTS (
          SELECT 1 FROM bookings b
          WHERE b.attendee_id = a.id AND b.provider_id = @provider_id::text AND b.created_at > @since
      )
  )
  AND (
      strpos(lower(a.display_name), lower(@name::text)) > 0
      OR (@digits::text <> '' AND strpos(a.phone_e164, @digits::text) > 0)
  )
ORDER BY (a.phone_e164 IS NOT NULL AND a.phone_e164 = @phone::text) DESC, a.display_name, a.id
LIMIT @row_limit;

-- name: ProviderKnowsPhone :one
-- The duplicate warning of TSP §3.2.
SELECT (
    EXISTS (
        SELECT 1 FROM attendee_profiles w
        WHERE w.kind = 'walk_in' AND w.provider_id = @provider_id::text AND w.phone_e164 = @phone::text AND w.deleted_at IS NULL
    )
    OR EXISTS (
        SELECT 1 FROM attendee_profiles a
        JOIN bookings b ON b.attendee_id = a.id
        WHERE a.phone_e164 = @phone::text AND a.deleted_at IS NULL
          AND b.provider_id = @provider_id::text AND b.created_at > @since
    )
)::boolean AS known;

-- name: InsertWalkIn :exec
INSERT INTO attendee_profiles (id, kind, display_name, phone_e164, provider_id, created_at, updated_at)
VALUES (@id, 'walk_in', @display_name, sqlc.narg('phone_e164'), @provider_id::text, @now, @now);

-- name: ShareWalkIn :one
-- FOR SHARE: a claim cannot pass by while the desk books for the profile.
SELECT id FROM attendee_profiles
WHERE id = @id AND kind = 'walk_in' AND provider_id = @provider_id::text AND deleted_at IS NULL
FOR SHARE;

-- name: GetDeskAttendee :one
-- Someone the desk may book again, with the account that sees the booking.
SELECT a.id, a.kind, a.display_name, a.overlap_key,
    COALESCE(a.owner_user_id, a.claimed_by_user_id, (
        SELECT b.booking_account_id FROM bookings b
        WHERE b.attendee_id = a.id AND b.booking_account_id IS NOT NULL
        ORDER BY b.created_at DESC LIMIT 1
    ), '')::text AS account_id
FROM attendee_profiles a
WHERE a.id = @id AND a.deleted_at IS NULL
  AND (
      (a.kind = 'walk_in' AND a.provider_id = @provider_id::text)
      OR EXISTS (SELECT 1 FROM bookings b WHERE b.attendee_id = a.id AND b.provider_id = @provider_id::text)
  );

-- name: LockUnclaimedWalkIn :one
SELECT id FROM attendee_profiles
WHERE id = @id AND kind = 'walk_in' AND provider_id = @provider_id::text
  AND claimed_by_user_id IS NULL AND deleted_at IS NULL
FOR UPDATE;

-- name: EndClaimCodes :exec
-- A new code replaces the earlier ones.
UPDATE claim_codes SET expires_at = @now
WHERE attendee_id = @attendee_id AND used_at IS NULL AND expires_at > @now;

-- name: InsertClaimCode :exec
INSERT INTO claim_codes (id, attendee_id, provider_id, code_hash, salt, created_by_user_id, created_at, expires_at)
VALUES (@id, @attendee_id, @provider_id, @code_hash, @salt, @created_by_user_id, @now, @expires_at);

-- name: UseClaimCode :execrows
UPDATE claim_codes SET used_at = @now
WHERE id = @id AND used_at IS NULL AND expires_at > @now::timestamptz;

-- name: ClaimWalkIn :exec
UPDATE attendee_profiles SET claimed_by_user_id = @user_id::text, updated_at = @now
WHERE id = @id;

-- name: ClaimWalkInBookings :exec
-- The customer sees every booking of the profile; the coming ones join the
-- attendee exclusion constraint.
UPDATE bookings
SET booking_account_id = COALESCE(booking_account_id, @user_id::text),
    overlap_key = CASE
        WHEN status IN ('pending', 'confirmed') AND upper(appointment_during) > @now::timestamptz THEN attendee_id
        ELSE overlap_key
    END,
    updated_at = @now::timestamptz
WHERE attendee_id = @attendee_id;

-- name: FindClaimConflict :one
-- The customer's own appointment, under their self or another claimed profile,
-- at the time of one of the claimed profile's coming bookings.
SELECT o.id
FROM bookings w
JOIN bookings o ON o.appointment_during && w.appointment_during AND o.id <> w.id
JOIN attendee_profiles a ON a.id = o.attendee_id
WHERE w.attendee_id = @attendee_id
  AND w.status IN ('pending', 'confirmed') AND upper(w.appointment_during) > @now::timestamptz
  AND o.booking_account_id = @user_id::text
  AND o.attendee_id <> w.attendee_id
  AND (a.owner_user_id = @user_id::text OR a.claimed_by_user_id = @user_id::text)
  AND (o.status = 'confirmed' OR (o.status = 'pending' AND o.expires_at > @now::timestamptz))
ORDER BY lower(o.appointment_during), o.id
LIMIT 1;

-- name: CountClaimMisses :one
SELECT count(*) FROM claim_misses
WHERE user_id = @user_id AND created_at > @since;

-- name: InsertClaimMiss :exec
INSERT INTO claim_misses (id, user_id, created_at) VALUES (@id, @user_id, @now);

-- name: SetStaffFeedKey :execrows
UPDATE staff SET ics_key_hash = sqlc.narg('key_hash'), updated_at = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ClearProviderFeedKeys :exec
UPDATE staff SET ics_key_hash = NULL, updated_at = @now
WHERE provider_id = @provider_id AND ics_key_hash IS NOT NULL;

-- name: ListFeedBookings :many
-- Active bookings of one staff calendar for its ICS feed.
SELECT
    b.id, b.version, b.status, b.snapshot, b.operational, b.updated_at,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    a.display_name AS attendee_name
FROM bookings b
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.staff_id = @staff_id
  AND (b.status = 'confirmed' OR (b.status = 'pending' AND b.expires_at > @now))
  AND upper(b.appointment_during) > @since::timestamptz
ORDER BY lower(b.appointment_during), b.id
LIMIT 2000;
