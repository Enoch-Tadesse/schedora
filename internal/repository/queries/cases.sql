-- Evidence, disputes, reports, strikes and their settlement (TSP §4.9, §5.8, S10).

-- name: InsertAttachment :exec
INSERT INTO attachments (id, owner_user_id, purpose, object_key, content_type, size_bytes, sha256, created_at)
VALUES (@id, @owner_user_id, @purpose, @object_key, @content_type, @size_bytes, @sha256, @now);

-- name: LookupAttachment :one
SELECT object_key::text AS object_key, is_uploader::boolean AS is_uploader
FROM attachment_lookup(@id::text, @user_id::text);

-- name: CountOwnEvidence :one
SELECT count(*) FROM attachments
WHERE id = ANY(@ids::text[]) AND owner_user_id = @user_id AND purpose = 'evidence' AND deleted_at IS NULL;

-- name: InsertDispute :exec
INSERT INTO disputes (id, booking_id, strike_id, user_id, claim_type, window_ends_at, reason, attachment_ids, status, created_at)
VALUES (
    @id, @booking_id, (SELECT s.id FROM strikes s WHERE s.booking_id = @booking_id::text), @user_id, @claim_type,
    @window_ends_at, @reason, @attachment_ids::text[], 'open', @now
);

-- name: ListBookingDisputes :many
SELECT id, booking_id, claim_type, reason, attachment_ids, status, outcome, resolution_note, created_at, resolved_at
FROM disputes
WHERE booking_id = @booking_id
ORDER BY created_at DESC, id;

-- name: InsertProviderFailureReport :exec
INSERT INTO provider_failure_reports (id, booking_id, user_id, description, attachment_ids, status, created_at)
VALUES (@id, @booking_id, @user_id, @description, @attachment_ids::text[], 'open', @now);

-- name: GetBookingReport :one
SELECT id, booking_id, description, attachment_ids, status, resolution_note, created_at, resolved_at
FROM provider_failure_reports
WHERE booking_id = @booking_id;

-- name: InsertReliabilityEvent :exec
INSERT INTO reliability_events (id, provider_id, booking_id, kind, weight, created_at)
VALUES (@id, @provider_id, sqlc.narg('booking_id'), @kind, @weight::int, @now);

-- name: ListOwnStrikes :many
-- Newest first. Strikes past expires_at no longer count, even before the
-- expiry job has run.
SELECT id, booking_id, activates_at, expires_at, voided_reason,
    (CASE WHEN status = 'active' AND expires_at <= @now THEN 'expired' ELSE status END)::text AS status
FROM strikes
WHERE user_id = @user_id
ORDER BY created_at DESC, id
LIMIT 100;

-- name: ClaimDueCompletions :many
-- Confirmed bookings whose time to record an outcome has passed.
SELECT b.id
FROM bookings b
WHERE b.status = 'confirmed' AND upper(b.appointment_during) <= @ended_before::timestamptz
  AND NOT EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open')
  AND NOT EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.status = 'open')
ORDER BY upper(b.appointment_during), b.id
LIMIT @row_limit
FOR UPDATE OF b SKIP LOCKED;

-- name: ListDuePenalties :many
-- Penalties that may be final. LockPenalty decides, once the customer is locked.
SELECT b.id, b.booking_account_id, b.penalty_applied_at
FROM bookings b
WHERE b.penalty_applied_at IS NOT NULL
  AND b.status IN ('no_show', 'cancelled')
  AND (b.payment_status = 'paid' OR EXISTS (SELECT 1 FROM strikes s WHERE s.booking_id = b.id AND s.status = 'pending'))
  AND (
      b.penalty_applied_at <= @applied_before::timestamptz
      OR EXISTS (SELECT 1 FROM disputes d WHERE d.booking_id = b.id AND d.outcome = 'upheld_no_show')
  )
  AND NOT EXISTS (
      SELECT 1 FROM disputes d
      WHERE d.booking_id = b.id AND (d.status = 'open' OR d.outcome <> 'upheld_no_show')
  )
  AND NOT EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open')
  AND (b.penalty_applied_at, b.id) > (@after_applied::timestamptz, @after_id::text)
ORDER BY b.penalty_applied_at, b.id
LIMIT @row_limit;

-- name: LockPenalty :one
SELECT
    b.id, b.provider_id, b.staff_id, b.booking_account_id, b.status, b.version, b.payment_status, b.snapshot, b.penalty_applied_at,
    COALESCE((SELECT s.id FROM strikes s WHERE s.booking_id = b.id AND s.status = 'pending'), '')::text AS pending_strike_id,
    COALESCE((SELECT d.status FROM disputes d WHERE d.booking_id = b.id), '')::text AS dispute_status,
    COALESCE((SELECT d.outcome FROM disputes d WHERE d.booking_id = b.id), '')::text AS dispute_outcome,
    EXISTS (SELECT 1 FROM provider_failure_reports r WHERE r.booking_id = b.id AND r.status = 'open') AS report_open
FROM bookings b
WHERE b.id = @id
FOR UPDATE OF b;

-- name: ActivateStrike :exec
UPDATE strikes SET status = 'active', updated_at = @now
WHERE id = @id AND status = 'pending';

-- name: ForfeitDeposit :exec
UPDATE bookings SET payment_status = 'forfeited', version = version + 1, updated_at = @now
WHERE id = @id AND payment_status = 'paid';

-- name: ReviewStrikingCustomer :execrows
-- Blocks new bookings at the threshold of active strikes (TSP §5.8).
UPDATE users u SET account_status = 'under_review', updated_at = @now
WHERE u.id = @user_id AND u.account_status = 'active'
  AND (SELECT count(*) FROM strikes s WHERE s.user_id = u.id AND s.status = 'active' AND s.expires_at > @now) >= @threshold::int;

-- name: ExpireStrikes :execrows
UPDATE strikes SET status = 'expired', updated_at = @now
WHERE status = 'active' AND expires_at <= @now;

-- name: HasOpenReport :one
SELECT EXISTS (SELECT 1 FROM provider_failure_reports WHERE booking_id = @booking_id AND status = 'open') AS open;

-- name: HasFinalStrike :one
SELECT EXISTS (SELECT 1 FROM strikes WHERE booking_id = @booking_id::text AND status <> 'pending') AS final;
