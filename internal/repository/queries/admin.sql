-- Verification of businesses and the admin area (TSP §4.12, §4.18, S17).

-- name: CountOwnDocuments :one
SELECT count(*) FROM attachments
WHERE id = ANY(@ids::text[]) AND owner_user_id = @user_id AND purpose = 'verification_document' AND deleted_at IS NULL;

-- name: InsertApplication :exec
INSERT INTO provider_applications (id, provider_id, document_attachment_ids, submitted_at)
VALUES (@id, @provider_id, @document_attachment_ids::text[], @now);

-- name: GetLatestApplication :one
SELECT id, provider_id, document_attachment_ids, submitted_at, status, reason, missing_items, decided_at
FROM provider_applications
WHERE provider_id = @provider_id
ORDER BY submitted_at DESC, id DESC
LIMIT 1;

-- name: GetApplication :one
SELECT id, provider_id, document_attachment_ids, submitted_at, status, reason, missing_items, decided_at
FROM provider_applications
WHERE id = @id;

-- name: LockApplication :one
SELECT status FROM provider_applications WHERE id = @id FOR UPDATE;

-- name: DecideApplication :exec
UPDATE provider_applications
SET status = @status, reviewer_user_id = @reviewer_user_id::text, reason = @reason::text,
    missing_items = @missing_items::text[], decided_at = @now
WHERE id = @id AND status = 'submitted';

-- name: ListApplications :many
-- Oldest first: the queue is worked from the front.
SELECT a.id, a.provider_id, a.document_attachment_ids, a.submitted_at, a.status, a.reason, a.missing_items, a.decided_at,
       p.slug, p.name, p.category, p.sub_city, p.region, p.status AS provider_status
FROM provider_applications a
JOIN providers p ON p.id = a.provider_id
WHERE a.status = @status AND p.deleted_at IS NULL
  AND (sqlc.narg('after_submitted')::timestamptz IS NULL
       OR (a.submitted_at, a.id) > (sqlc.narg('after_submitted')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY a.submitted_at, a.id
LIMIT @row_limit;

-- name: ListDocuments :many
SELECT id, content_type, size_bytes
FROM attachments
WHERE id = ANY(@ids::text[]) AND deleted_at IS NULL
ORDER BY array_position(@ids::text[], id);

-- name: SetBaselineNoShowRate :exec
UPDATE providers SET baseline_no_show_rate = @rate::float8, updated_at = @now WHERE id = @id;

-- name: SetProviderPlacing :exec
UPDATE providers SET category = @category, region = @region, updated_at = @now WHERE id = @id;

-- name: GetSetupState :one
-- What a business still needs before customers can book it.
SELECT
    p.status,
    (p.default_policy_version_id IS NOT NULL)::boolean AS has_policy,
    (p.payment_instructions IS NOT NULL)::boolean AS has_payment_instructions,
    EXISTS (
        SELECT 1 FROM schedule_rules r JOIN staff s ON s.id = r.staff_id
        WHERE r.provider_id = p.id AND s.deleted_at IS NULL
          AND (r.effective_to IS NULL OR r.effective_to >= CAST(CAST(@now AS timestamptz) AT TIME ZONE p.time_zone AS date))
    ) AS has_working_hours,
    EXISTS (
        SELECT 1 FROM schedule_rules r
        WHERE r.provider_id = p.id AND r.staff_id IS NULL
          AND (r.effective_to IS NULL OR r.effective_to >= CAST(CAST(@now AS timestamptz) AT TIME ZONE p.time_zone AS date))
    ) AS has_opening_hours,
    EXISTS (SELECT 1 FROM services sv WHERE sv.provider_id = p.id AND sv.deleted_at IS NULL) AS has_services,
    EXISTS (
        SELECT 1 FROM services sv
        WHERE sv.provider_id = p.id AND sv.deleted_at IS NULL
          AND NOT EXISTS (
              SELECT 1 FROM staff_services ss JOIN staff s ON s.id = ss.staff_id
              WHERE ss.service_id = sv.id AND s.deleted_at IS NULL
          )
    ) AS has_unstaffed_service,
    EXISTS (
        SELECT 1 FROM services sv
        JOIN policy_versions pv ON pv.id = COALESCE(sv.policy_version_id, p.default_policy_version_id)
        WHERE sv.provider_id = p.id AND sv.deleted_at IS NULL AND pv.deposit_type <> 'none'
    ) AS takes_deposit
FROM providers p
WHERE p.id = @provider_id AND p.deleted_at IS NULL;

-- name: HasLiveSubscription :one
SELECT EXISTS (SELECT 1 FROM push_subscriptions WHERE user_id = @user_id AND deleted_at IS NULL);

-- name: ListProviderOwners :many
SELECT user_id FROM memberships
WHERE provider_id = @provider_id AND role = 'owner' AND removed_at IS NULL
ORDER BY id;

-- name: CountQueues :one
SELECT
    (SELECT count(*) FROM provider_applications a JOIN providers p ON p.id = a.provider_id
     WHERE a.status = 'submitted' AND p.deleted_at IS NULL) AS applications,
    (SELECT count(*) FROM disputes WHERE status = 'open') AS disputes,
    (SELECT count(*) FROM provider_failure_reports WHERE status = 'open') AS reports;

-- name: ListCases :many
SELECT c.id, c.case_type, c.status, c.booking_id, c.opened_at, c.user_id,
       u.display_name AS customer_name, p.id AS provider_id, p.name AS provider_name
FROM (
    SELECT d.id, 'dispute'::text AS case_type, d.status, d.booking_id, d.created_at AS opened_at, d.user_id
    FROM disputes d
    WHERE @case_type::text = 'dispute' AND (d.status = 'open') = @open::boolean
    UNION ALL
    SELECT r.id, 'provider_failure_report'::text, r.status, r.booking_id, r.created_at, r.user_id
    FROM provider_failure_reports r
    WHERE @case_type::text = 'provider_failure_report' AND (r.status = 'open') = @open::boolean
) c
JOIN bookings b ON b.id = c.booking_id
JOIN providers p ON p.id = b.provider_id
JOIN users u ON u.id = c.user_id
WHERE (sqlc.narg('after_opened')::timestamptz IS NULL
       OR (c.opened_at, c.id) > (sqlc.narg('after_opened')::timestamptz, sqlc.narg('after_id')::text))
ORDER BY c.opened_at, c.id
LIMIT @row_limit;

-- name: GetDispute :one
SELECT id, booking_id, claim_type, reason, attachment_ids, status, outcome, resolution_note, created_at, resolved_at
FROM disputes
WHERE id = @id;

-- name: LockDispute :one
SELECT status FROM disputes WHERE id = @id FOR UPDATE;

-- name: ResolveDispute :exec
UPDATE disputes
SET status = 'resolved', outcome = @outcome::text, resolution_note = @note::text, resolved_by_user_id = @user_id::text, resolved_at = @now
WHERE id = @id AND status = 'open';

-- name: GetOpenDispute :one
SELECT id FROM disputes WHERE booking_id = @booking_id AND status = 'open' FOR UPDATE;

-- name: GetReport :one
SELECT id, booking_id, description, attachment_ids, status, resolution_note, created_at, resolved_at
FROM provider_failure_reports
WHERE id = @id;

-- name: LockReport :one
SELECT status FROM provider_failure_reports WHERE id = @id FOR UPDATE;

-- name: ResolveReport :exec
UPDATE provider_failure_reports
SET status = @status, resolution_note = @note::text, resolved_by_user_id = @user_id::text, resolved_at = @now
WHERE id = @id AND status = 'open';

-- name: VoidStrike :exec
UPDATE strikes SET status = 'voided', voided_reason = @reason::text, updated_at = @now
WHERE booking_id = @booking_id::text AND status IN ('pending', 'active');

-- name: RemovePenalty :one
UPDATE bookings
SET penalty_applied_at = NULL, payment_status = @payment_status, version = version + 1, updated_at = @now
WHERE id = @id
RETURNING version;

-- name: GetCaseParties :one
SELECT u.id AS customer_id, u.display_name AS customer_name, u.phone_e164 AS customer_phone, p.id AS provider_id, p.name AS provider_name
FROM bookings b
JOIN providers p ON p.id = b.provider_id
LEFT JOIN users u ON u.id = b.booking_account_id
WHERE b.id = @booking_id;
