-- name: InsertService :exec
INSERT INTO services (
    id, provider_id, name, description, arrival_notes, duration_minutes,
    buffer_before_minutes, buffer_after_minutes, price_minor, currency, sensitive,
    policy_version_id, created_at, updated_at
) VALUES (
    @id, @provider_id, @name, sqlc.narg('description'), sqlc.narg('arrival_notes'), @duration_minutes,
    @buffer_before_minutes, @buffer_after_minutes, @price_minor, @currency, @sensitive,
    sqlc.narg('policy_version_id'), @now, @now
);

-- name: GetServiceForUpdate :one
SELECT
    id, provider_id, name, description, arrival_notes, duration_minutes,
    buffer_before_minutes, buffer_after_minutes, price_minor, currency, sensitive,
    policy_version_id, created_at, updated_at, deleted_at
FROM services
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL
FOR UPDATE;

-- name: UpdateService :exec
UPDATE services
SET name                  = @name,
    description           = sqlc.narg('description'),
    arrival_notes         = sqlc.narg('arrival_notes'),
    duration_minutes      = @duration_minutes,
    buffer_before_minutes = @buffer_before_minutes,
    buffer_after_minutes  = @buffer_after_minutes,
    price_minor           = @price_minor,
    sensitive             = @sensitive,
    policy_version_id     = sqlc.narg('policy_version_id'),
    updated_at            = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: SoftDeleteService :execrows
UPDATE services
SET deleted_at = @now,
    updated_at = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ListServices :many
SELECT
    id, provider_id, name, description, arrival_notes, duration_minutes,
    buffer_before_minutes, buffer_after_minutes, price_minor, currency, sensitive,
    policy_version_id, created_at, updated_at, deleted_at
FROM services
WHERE provider_id = @provider_id
  AND (@include_deleted::boolean OR deleted_at IS NULL)
ORDER BY created_at, id;

-- name: ListServiceOptions :many
SELECT id, service_id, name, extra_minutes, extra_price_minor, created_at
FROM service_options
WHERE provider_id = @provider_id AND deleted_at IS NULL
ORDER BY service_id, created_at, id;

-- name: InsertServiceOption :exec
INSERT INTO service_options (id, provider_id, service_id, name, extra_minutes, extra_price_minor, created_at, updated_at)
VALUES (@id, @provider_id, @service_id, @name, @extra_minutes, @extra_price_minor, @now, @now);

-- name: GetServiceOptionForUpdate :one
SELECT id, service_id, name, extra_minutes, extra_price_minor, created_at
FROM service_options
WHERE id = @id AND service_id = @service_id AND provider_id = @provider_id AND deleted_at IS NULL
FOR UPDATE;

-- name: UpdateServiceOption :exec
UPDATE service_options
SET name              = @name,
    extra_minutes     = @extra_minutes,
    extra_price_minor = @extra_price_minor,
    updated_at        = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: SoftDeleteServiceOption :execrows
UPDATE service_options
SET deleted_at = @now,
    updated_at = @now
WHERE id = @id AND service_id = @service_id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ListLiveStaffIDs :many
SELECT id FROM staff
WHERE provider_id = @provider_id AND deleted_at IS NULL
ORDER BY id;

-- name: ListEligibleStaffForService :many
SELECT staff_id FROM staff_services
WHERE provider_id = @provider_id AND service_id = @service_id
ORDER BY staff_id;

-- name: DeleteStaffServicesForService :exec
DELETE FROM staff_services
WHERE provider_id = @provider_id AND service_id = @service_id;

-- name: InsertStaffService :exec
INSERT INTO staff_services (id, provider_id, staff_id, service_id, created_at)
VALUES (@id, @provider_id, @staff_id, @service_id, @now);

-- name: InsertPolicyVersion :exec
INSERT INTO policy_versions (
    id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
    deposit_type, deposit_value, created_by_user_id, created_at
) VALUES (
    @id, @provider_id, @cancellation_cutoff_hours, @late_cancel_consequence, @reschedule_limit,
    @deposit_type, @deposit_value, @created_by_user_id, @now
);

-- name: GetPolicyVersion :one
SELECT
    id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
    deposit_type, deposit_value, created_by_user_id, created_at
FROM policy_versions
WHERE id = @id AND provider_id = @provider_id;

-- name: ListPolicyVersionsFirst :many
SELECT
    id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
    deposit_type, deposit_value, created_by_user_id, created_at
FROM policy_versions
WHERE provider_id = @provider_id
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: ListPolicyVersionsAfter :many
SELECT
    id, provider_id, cancellation_cutoff_hours, late_cancel_consequence, reschedule_limit,
    deposit_type, deposit_value, created_by_user_id, created_at
FROM policy_versions
WHERE provider_id = @provider_id
  AND (created_at, id) < (@cursor_created_at::timestamptz, @cursor_id::text)
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: ListPolicyOverrides :many
SELECT id, policy_version_id
FROM services
WHERE provider_id = @provider_id
  AND deleted_at IS NULL
  AND policy_version_id IS NOT NULL
ORDER BY id;
