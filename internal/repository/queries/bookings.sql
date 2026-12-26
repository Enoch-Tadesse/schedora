-- Attendees, bookings and the rows written with them (TSP §3.2, §5.4, S06).

-- name: CreateSelfAttendee :exec
INSERT INTO attendee_profiles (id, kind, display_name, phone_e164, phone_verified, owner_user_id, created_at, updated_at)
VALUES (@id, 'self', @display_name, sqlc.narg('phone_e164'), @phone_verified, @owner_user_id, @now, @now);

-- name: SyncSelfAttendee :exec
-- The self profile repeats the account's name and phone.
UPDATE attendee_profiles a
SET display_name   = u.display_name,
    phone_e164     = u.phone_e164,
    phone_verified = u.phone_verified,
    updated_at     = @now
FROM users u
WHERE u.id = @user_id AND a.owner_user_id = u.id AND a.kind = 'self';

-- name: ListBookableAttendees :many
-- Self first, then the walk-in profiles this account claimed.
SELECT id, kind, display_name, relationship, phone_e164, phone_verified, created_at
FROM attendee_profiles
WHERE deleted_at IS NULL AND (owner_user_id = @user_id::text OR claimed_by_user_id = @user_id::text)
ORDER BY (kind = 'self') DESC, display_name, id;

-- name: GetBookableAttendee :one
SELECT id, kind, display_name, overlap_key
FROM attendee_profiles
WHERE id = @id AND deleted_at IS NULL
  AND (owner_user_id = @user_id::text OR claimed_by_user_id = @user_id::text);

-- name: LockCustomer :exec
-- Serializes one customer's booking requests so that caps hold (FR-008).
SELECT pg_advisory_xact_lock(1001, hashtext(@customer_id::text));

-- name: GetCustomerStanding :one
SELECT
    u.account_status, u.phone_verified,
    (SELECT count(*) FROM strikes s
     WHERE s.user_id = u.id AND s.status = 'active' AND s.expires_at > @now) AS active_strikes
FROM users u
WHERE u.id = @id;

-- name: CountCustomerBookings :one
-- Bookings the customer made themselves; pending ones past expires_at are
-- already expired.
SELECT
    count(*) FILTER (WHERE status = 'pending') AS pending,
    count(*) FILTER (WHERE provider_id = @provider_id AND lower(appointment_during) > @now::timestamptz) AS future_at_provider,
    count(*) FILTER (WHERE appointment_during && tstzrange(@day_start::timestamptz, @day_end::timestamptz)
                       AND lower(appointment_during) >= @day_start::timestamptz) AS on_day
FROM bookings
WHERE booking_account_id = @customer_id::text
  AND created_by_role = 'customer'
  AND (status = 'confirmed' OR (status = 'pending' AND expires_at > @now::timestamptz));

-- name: LockBookingProvider :one
-- FOR SHARE: settings cannot change under a booking.
SELECT id FROM providers
WHERE id = @id AND deleted_at IS NULL
FOR SHARE;

-- name: GetBookingProvider :one
SELECT
    id, slug, name, status, business_phone_e164,
    ST_Y(location::geometry)::float8 AS lat,
    ST_X(location::geometry)::float8 AS lng,
    landmark, sub_city, woreda, time_zone, booking_mode, response_window_minutes,
    approval_cutoff_minutes, deposit_window_minutes, min_notice_minutes, max_advance_days,
    max_future_bookings_per_customer, require_verified_phone, payment_instructions,
    default_policy_version_id, grace_minutes
FROM providers
WHERE id = @id AND deleted_at IS NULL;

-- name: GetBookingService :one
SELECT
    id, name, arrival_notes, duration_minutes, buffer_before_minutes, buffer_after_minutes,
    price_minor, currency, sensitive, policy_version_id
FROM services
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ListBookingOptions :many
SELECT id, name, extra_minutes, extra_price_minor
FROM service_options
WHERE provider_id = @provider_id AND service_id = ANY(@service_ids::text[]) AND deleted_at IS NULL
ORDER BY created_at, id;

-- name: GetBookingPolicy :one
SELECT id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit, deposit_type, deposit_value
FROM policy_versions
WHERE id = @id AND provider_id = @provider_id;

-- name: LockBookingStaff :one
-- One booking at a time per staff member. With FOR SHARE, requests that wait for
-- the same time inside the exclusion check deadlock on each other when the
-- booking they wait for is abandoned. Schedule changes take FOR UPDATE.
SELECT id, display_name FROM staff
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL
FOR NO KEY UPDATE;

-- name: RankEligibleStaff :many
-- Any-staff order: fewest active bookings that day, then ID (FR-010). Only
-- staff who do every one of the services; the IDs must be distinct.
SELECT s.id AS staff_id
FROM staff s
LEFT JOIN bookings b
    ON b.staff_id = s.id
   AND b.provider_id = s.provider_id
   AND b.appointment_during && tstzrange(@day_start::timestamptz, @day_end::timestamptz)
   AND (b.status = 'confirmed' OR (b.status = 'pending' AND b.expires_at > @now))
WHERE s.provider_id = @provider_id AND s.deleted_at IS NULL
  AND cardinality(@service_ids::text[]) = (
      SELECT count(*) FROM staff_services ss
      WHERE ss.provider_id = s.provider_id AND ss.staff_id = s.id AND ss.service_id = ANY(@service_ids::text[])
  )
GROUP BY s.id
ORDER BY count(b.id), s.id;

-- name: LockOverdueStaffBookings :many
-- Pending bookings past expires_at that still hold a staff member's time.
SELECT id, provider_id, staff_id, version, payment_status, expires_at, snapshot
FROM bookings
WHERE staff_id = @staff_id
  AND status = 'pending' AND expires_at <= @now
  AND staff_blocked_during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
ORDER BY id
FOR UPDATE;

-- name: LockOverdueAttendeeBookings :many
-- The same for the attendee's own overdue requests, at any provider.
SELECT id, provider_id, staff_id, version, payment_status, expires_at, snapshot
FROM bookings
WHERE overlap_key = @overlap_key::text
  AND status = 'pending' AND expires_at <= @now
  AND appointment_during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
ORDER BY id
FOR UPDATE;

-- name: ClaimOverdueBookings :many
-- A batch for the expiry job. SKIP LOCKED: a booking being approved or
-- cancelled right now is left to that request.
SELECT id, provider_id, staff_id, version, payment_status, expires_at, snapshot
FROM bookings
WHERE status = 'pending' AND expires_at <= @now
ORDER BY expires_at, id
LIMIT @row_limit
FOR UPDATE SKIP LOCKED;

-- name: LockBooking :one
-- The booking as a transition sees it.
SELECT
    b.id, b.provider_id, b.staff_id, b.service_id, b.added_service_ids, b.booking_account_id, b.overlap_key, b.status, b.version,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.payment_status, b.snapshot, b.operational, b.created_at,
    b.arrived_at, b.penalty_applied_at,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved
FROM bookings b
WHERE b.id = @id
FOR UPDATE OF b;

-- name: MoveBooking :one
-- Every status change goes through this statement (TSP §5.5).
UPDATE bookings
SET status             = @to_status,
    payment_status     = @payment_status,
    expires_at         = sqlc.narg('expires_at'),
    status_reason      = sqlc.narg('status_reason'),
    penalty_applied_at = sqlc.narg('penalty_applied_at'),
    completed_at       = sqlc.narg('completed_at'),
    version            = version + 1,
    updated_at         = @now
WHERE id = @id AND status = @from_status AND version = @version
RETURNING version;

-- name: RecordArrival :one
UPDATE bookings
SET arrived_at = @now, version = version + 1, updated_at = @now
WHERE id = @id AND status = 'confirmed' AND version = @version AND arrived_at IS NULL
RETURNING version;

-- name: ShortenBooking :one
-- Both ranges end earlier by the same amount, so the cleanup time stays.
UPDATE bookings
SET appointment_during   = tstzrange(lower(appointment_during), @new_end::timestamptz, '[)'),
    staff_blocked_during = tstzrange(
        lower(staff_blocked_during),
        upper(staff_blocked_during) - (upper(appointment_during) - @new_end::timestamptz), '[)'),
    version              = version + 1,
    updated_at           = @now
WHERE id = @id AND status = 'confirmed' AND version = @version
RETURNING version;

-- name: GetBookingPlace :one
-- Where a booking is, read before its provider and staff rows are locked.
SELECT id, provider_id, staff_id, booking_account_id
FROM bookings
WHERE id = @id;

-- name: RescheduleBooking :one
-- An arrival recorded for the old time says nothing about the new one.
UPDATE bookings
SET staff_id             = @staff_id,
    arrived_at           = NULL,
    appointment_during   = tstzrange(@start_at::timestamptz, @end_at::timestamptz, '[)'),
    staff_blocked_during = tstzrange(@blocked_start::timestamptz, @blocked_end::timestamptz, '[)'),
    operational          = @operational,
    reschedule_count     = @reschedule_count,
    free_cancel_until    = sqlc.narg('free_cancel_until'),
    override_reason      = sqlc.narg('override_reason'),
    version              = version + 1,
    updated_at           = @now
WHERE id = @id AND status = 'confirmed' AND version = @version
RETURNING version;

-- name: CancelBookingReminders :exec
UPDATE reminders SET status = 'cancelled'
WHERE booking_id = @booking_id AND status = 'scheduled';

-- name: ConsumeManageToken :exec
UPDATE manage_tokens SET consumed_at = @now
WHERE booking_id = @booking_id AND consumed_at IS NULL;

-- name: GetManageToken :one
SELECT consumed_at, expires_at FROM manage_tokens WHERE id = @id;

-- name: GetManagedBooking :one
-- What a manage link shows. No phone number, payment detail or ID (TSP §4.7).
SELECT
    b.version, b.status, a.display_name AS attendee_name,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.snapshot, b.operational
FROM bookings b
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.id = @id;

-- name: InsertPenaltyStrike :exec
INSERT INTO strikes (id, user_id, booking_id, status, activates_at, expires_at, created_at, updated_at)
VALUES (@id, @user_id, @booking_id::text, 'pending', @activates_at, @expires_at, @now, @now);

-- name: InsertBooking :exec
INSERT INTO bookings (
    id, provider_id, staff_id, service_id, added_service_ids, attendee_id, booking_account_id,
    created_by_user_id, created_by_role, status, appointment_during, staff_blocked_during,
    overlap_key, expires_at, policy_version_id, snapshot, operational,
    deposit_required, payment_status, override_reason, created_at, updated_at
) VALUES (
    @id, @provider_id, @staff_id, @service_id, @added_service_ids::text[], @attendee_id, sqlc.narg('booking_account_id'),
    @created_by_user_id, @created_by_role, @status,
    tstzrange(@start_at::timestamptz, @end_at::timestamptz, '[)'),
    tstzrange(@blocked_start::timestamptz, @blocked_end::timestamptz, '[)'),
    sqlc.narg('overlap_key'), sqlc.narg('expires_at'), @policy_version_id, @snapshot, @operational,
    @deposit_required, @payment_status, sqlc.narg('override_reason'), @now, @now
);

-- name: InsertBookingHistory :exec
INSERT INTO booking_history (
    id, booking_id, provider_id, actor_user_id, actor_role, action, reason, before, after, request_id, created_at
) VALUES (
    @id, @booking_id, @provider_id, sqlc.narg('actor_user_id'), @actor_role, @action,
    sqlc.narg('reason'), sqlc.narg('before'), @after, sqlc.narg('request_id'), @now
);

-- name: InsertLedgerEntry :exec
INSERT INTO ledger_entries (id, provider_id, booking_id, entry_type, amount_minor, currency, created_at)
VALUES (@id, @provider_id, @booking_id, @entry_type, @amount_minor, @currency, @now);

-- name: InsertReminder :exec
-- A booking moved back to an earlier time revives that time's cancelled
-- reminder; one already sent for the same time is not sent again.
INSERT INTO reminders (id, booking_id, appointment_start, kind, send_at, status)
VALUES (@id, @booking_id, @appointment_start, @kind, @send_at, @status)
ON CONFLICT (booking_id, appointment_start, kind)
    DO UPDATE SET send_at = excluded.send_at, status = excluded.status
    WHERE reminders.status = 'cancelled';

-- name: InsertManageToken :exec
INSERT INTO manage_tokens (id, booking_id, token_hash, issued_at, expires_at)
VALUES (@id, @booking_id, @token_hash, @now, @expires_at);

-- name: InsertCarriedOverStrike :exec
INSERT INTO strikes (id, user_id, carried_over, status, activates_at, expires_at, created_at, updated_at)
VALUES (@id, @user_id, true, 'active', @now, @expires_at, @now, @now);

-- name: FindOverlappingAttendeeBooking :one
-- The customer's own booking behind an ATTENDEE_OVERLAP, for its link.
SELECT id FROM bookings
WHERE overlap_key = @overlap_key::text
  AND booking_account_id = @customer_id::text
  AND id <> @except_id::text
  AND (status = 'confirmed' OR (status = 'pending' AND expires_at > @now))
  AND appointment_during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
ORDER BY lower(appointment_during), id
LIMIT 1;

-- name: GetBooking :one
SELECT
    b.id, b.version, b.status, b.provider_id, p.slug AS provider_slug, p.business_phone_e164,
    b.staff_id, b.service_id, b.added_service_ids, b.attendee_id, a.display_name AS attendee_name,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.policy_version_id, b.snapshot, b.operational,
    b.payment_status, b.status_reason, b.created_at, b.updated_at,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved,
    b.arrived_at, b.penalty_applied_at,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS open_report,
    EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.status = 'open') AS open_dispute
FROM bookings b
JOIN providers p ON p.id = b.provider_id
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.id = @id;

-- name: ListUpcomingBookings :many
-- Active bookings that have not ended, soonest first.
SELECT
    b.id, b.version, b.status, b.provider_id, p.slug AS provider_slug, p.business_phone_e164,
    b.staff_id, b.service_id, b.added_service_ids, b.attendee_id, a.display_name AS attendee_name,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.policy_version_id, b.snapshot, b.operational,
    b.payment_status, b.status_reason, b.created_at, b.updated_at,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved,
    b.arrived_at, b.penalty_applied_at,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS open_report,
    EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.status = 'open') AS open_dispute
FROM bookings b
JOIN providers p ON p.id = b.provider_id
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.booking_account_id = @customer_id::text
  AND (b.status = 'confirmed' OR (b.status = 'pending' AND b.expires_at > @now))
  AND upper(b.appointment_during) > @now
  AND (sqlc.narg('after_start')::timestamptz IS NULL
       OR (lower(b.appointment_during), b.id) > (sqlc.narg('after_start')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY lower(b.appointment_during), b.id
LIMIT @row_limit;

-- name: ListPastBookings :many
-- Everything else, latest first.
SELECT
    b.id, b.version, b.status, b.provider_id, p.slug AS provider_slug, p.business_phone_e164,
    b.staff_id, b.service_id, b.added_service_ids, b.attendee_id, a.display_name AS attendee_name,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.policy_version_id, b.snapshot, b.operational,
    b.payment_status, b.status_reason, b.created_at, b.updated_at,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved,
    b.arrived_at, b.penalty_applied_at,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS open_report,
    EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.status = 'open') AS open_dispute
FROM bookings b
JOIN providers p ON p.id = b.provider_id
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.booking_account_id = @customer_id::text
  AND NOT (
      (b.status = 'confirmed' OR (b.status = 'pending' AND b.expires_at > @now))
      AND upper(b.appointment_during) > @now
  )
  AND (sqlc.narg('after_start')::timestamptz IS NULL
       OR (lower(b.appointment_during), b.id) < (sqlc.narg('after_start')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY lower(b.appointment_during) DESC, b.id DESC
LIMIT @row_limit;

-- name: ListApprovalRequests :many
-- Requests waiting for the business's answer, oldest deadline first (PRV-08).
-- The approval test is booking.AwaitingApproval.
SELECT
    b.id, b.version, b.status, b.provider_id, p.slug AS provider_slug, p.business_phone_e164,
    b.staff_id, b.service_id, b.added_service_ids, b.attendee_id, a.display_name AS attendee_name,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.free_cancel_until, b.reschedule_count, b.policy_version_id, b.snapshot, b.operational,
    b.payment_status, b.status_reason, b.created_at, b.updated_at,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved,
    b.arrived_at, b.penalty_applied_at,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS open_report,
    EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.status = 'open') AS open_dispute
FROM bookings b
JOIN providers p ON p.id = b.provider_id
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.provider_id = @provider_id
  AND b.status = 'pending' AND b.expires_at > @now
  AND (b.payment_status <> 'awaiting' OR (b.snapshot ->> 'approval_required')::boolean)
  AND NOT EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved')
  AND (sqlc.narg('after_expires')::timestamptz IS NULL
       OR (b.expires_at, b.id) > (sqlc.narg('after_expires')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY b.expires_at, b.id
LIMIT @row_limit;

-- name: ListBookingHistory :many
SELECT id, action, actor_user_id, actor_role, reason, before, after, created_at
FROM booking_history
WHERE booking_id = @booking_id
  AND (sqlc.narg('after_created')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('after_created')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: GetPublicProvider :one
SELECT
    id, slug, name, category, description, business_phone_e164,
    ST_Y(location::geometry)::float8 AS lat,
    ST_X(location::geometry)::float8 AS lng,
    landmark, sub_city, woreda, time_zone, status, booking_mode,
    payment_instructions, review_count, rating_sum,
    reliability_score::float8 AS reliability_score, photo_attachment_id
FROM providers
WHERE slug = @slug AND status IN ('verified', 'suspended') AND deleted_at IS NULL;

-- name: ListPublicServices :many
-- Non-deleted services with their effective policy's deposit and live staff.
SELECT
    s.id, s.name, s.description, s.duration_minutes, s.price_minor, s.currency,
    pol.id AS policy_version_id, pol.deposit_type, pol.deposit_value,
    ARRAY(
        SELECT ss.staff_id
        FROM staff_services ss
        JOIN staff st ON st.id = ss.staff_id AND st.deleted_at IS NULL
        WHERE ss.service_id = s.id AND ss.provider_id = s.provider_id
        ORDER BY ss.staff_id
    )::text[] AS eligible_staff_ids
FROM services s
JOIN providers p ON p.id = s.provider_id
JOIN policy_versions pol
    ON pol.provider_id = s.provider_id AND pol.id = COALESCE(s.policy_version_id, p.default_policy_version_id)
WHERE s.provider_id = @provider_id AND s.deleted_at IS NULL
ORDER BY s.created_at, s.id;

-- name: ListPublicOptions :many
SELECT id, service_id, name, extra_minutes, extra_price_minor
FROM service_options
WHERE provider_id = @provider_id AND deleted_at IS NULL
ORDER BY created_at, id;

-- name: ListPublicStaff :many
SELECT id, display_name
FROM staff
WHERE provider_id = @provider_id AND deleted_at IS NULL
ORDER BY created_at, id;

-- name: IsStaffEligible :one
-- Read after the staff row is locked: eligibility may have changed while the
-- request waited for a schedule change.
SELECT (count(*) = cardinality(@service_ids::text[]))::boolean AS eligible FROM staff_services
WHERE provider_id = @provider_id AND staff_id = @staff_id AND service_id = ANY(@service_ids::text[]);
