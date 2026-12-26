-- name: InsertProvider :exec
INSERT INTO providers (
    id, slug, name, category, business_phone_e164, location,
    landmark, sub_city, woreda, region, created_at, updated_at
) VALUES (
    @id, @slug, @name, @category, @business_phone_e164,
    ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography,
    @landmark, @sub_city, @woreda, @region, @now, @now
);

-- name: GetProvider :one
SELECT
    id, slug, name, category, description, business_phone_e164,
    ST_Y(location::geometry)::float8 AS lat,
    ST_X(location::geometry)::float8 AS lng,
    landmark, sub_city, woreda, region, time_zone, status, booking_mode,
    response_window_minutes, approval_cutoff_minutes, deposit_window_minutes,
    min_notice_minutes, max_advance_days, grace_minutes, max_future_bookings_per_customer,
    require_verified_phone, closed_on_public_holidays, payment_instructions,
    baseline_no_show_rate,
    schedule_version, default_policy_version_id,
    reliability_score::float8 AS reliability_score,
    review_count, rating_sum, photo_attachment_id, suspended_at, verified_at, created_at, updated_at
FROM providers
WHERE id = @id AND deleted_at IS NULL;

-- name: LockProvider :one
SELECT id FROM providers
WHERE id = @id AND deleted_at IS NULL
FOR UPDATE;

-- name: UpdateProviderSettings :exec
UPDATE providers
SET name                             = @name,
    category                         = @category,
    description                      = sqlc.narg('description'),
    business_phone_e164              = @business_phone_e164,
    location                         = ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography,
    landmark                         = @landmark,
    sub_city                         = @sub_city,
    woreda                           = sqlc.narg('woreda'),
    payment_instructions             = sqlc.narg('payment_instructions'),
    booking_mode                     = @booking_mode,
    response_window_minutes          = @response_window_minutes,
    approval_cutoff_minutes          = @approval_cutoff_minutes,
    deposit_window_minutes           = @deposit_window_minutes,
    min_notice_minutes               = @min_notice_minutes,
    max_advance_days                 = @max_advance_days,
    grace_minutes                    = @grace_minutes,
    max_future_bookings_per_customer = @max_future_bookings_per_customer,
    require_verified_phone           = @require_verified_phone,
    updated_at                       = @now
WHERE id = @id AND deleted_at IS NULL;

-- name: SetProviderDefaultPolicy :exec
UPDATE providers
SET default_policy_version_id = @policy_version_id,
    updated_at                = @now
WHERE id = @id AND deleted_at IS NULL;

-- name: SetProviderStatus :exec
UPDATE providers
SET status      = @status,
    verified_at = sqlc.narg('verified_at'),
    updated_at  = @now
WHERE id = @id;
