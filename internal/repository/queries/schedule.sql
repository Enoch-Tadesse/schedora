-- Schedules, time off, holidays and next open slots (TSP §3.2, §5.3, S05).

-- name: GetAvailabilityProvider :one
SELECT
    id, time_zone, booking_mode, response_window_minutes, approval_cutoff_minutes,
    deposit_window_minutes, min_notice_minutes, max_advance_days,
    default_policy_version_id, payment_instructions
FROM providers
WHERE id = @id AND status = 'verified' AND deleted_at IS NULL;

-- name: GetAvailabilityService :one
SELECT id, duration_minutes, buffer_before_minutes, buffer_after_minutes, policy_version_id
FROM services
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: ListServiceOptionMinutes :many
SELECT id, extra_minutes
FROM service_options
WHERE provider_id = @provider_id AND service_id = @service_id AND deleted_at IS NULL
ORDER BY id;

-- name: ListEligibleLiveStaff :many
SELECT ss.staff_id
FROM staff_services ss
JOIN staff s ON s.id = ss.staff_id AND s.provider_id = ss.provider_id
WHERE ss.provider_id = @provider_id AND ss.service_id = @service_id AND s.deleted_at IS NULL
ORDER BY ss.staff_id;

-- name: GetPolicyDepositType :one
SELECT deposit_type
FROM policy_versions
WHERE id = @id AND provider_id = @provider_id;

-- name: ListScheduleRules :many
-- Opening hours (staff_id NULL) and the rules of the given staff that are in
-- effect on any date of [from_date, to_date].
SELECT id, staff_id, weekday, start_local, end_local, effective_from, effective_to
FROM schedule_rules
WHERE provider_id = @provider_id
  AND (staff_id IS NULL OR staff_id = ANY(@staff_ids::text[]))
  AND effective_from <= @to_date
  AND (effective_to IS NULL OR effective_to >= @from_date)
ORDER BY staff_id NULLS FIRST, weekday, start_local, id;

-- name: ListScheduleBreaks :many
SELECT id, staff_id, rule_id, start_local, end_local
FROM schedule_breaks
WHERE provider_id = @provider_id AND rule_id = ANY(@rule_ids::text[])
ORDER BY rule_id, start_local, id;

-- name: ListTimeOff :many
-- Provider-wide time off and that of the given staff overlapping a UTC range.
SELECT
    id, staff_id, kind, holiday_id, reason,
    lower(during)::timestamptz AS start_at,
    upper(during)::timestamptz AS end_at
FROM time_off
WHERE provider_id = @provider_id
  AND deleted_at IS NULL
  AND (staff_id IS NULL OR staff_id = ANY(@staff_ids::text[]))
  AND during && tstzrange(@range_start::timestamptz, @range_end::timestamptz)
ORDER BY lower(during), id;

-- name: GetStaffInProvider :one
SELECT id FROM staff
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: GetProviderTimeZone :one
SELECT time_zone FROM providers
WHERE id = @id AND deleted_at IS NULL;

-- name: ListPublicHolidays :many
SELECT id, name, local_date, tentative
FROM public_holidays
WHERE local_date >= @from_date AND local_date <= @to_date
ORDER BY local_date, name;

-- name: UpsertNextOpenSlot :exec
INSERT INTO next_open_slots (provider_id, service_id, slot_start, staff_id, computed_at)
VALUES (@provider_id, @service_id, sqlc.narg('slot_start'), sqlc.narg('staff_id'), @computed_at)
ON CONFLICT (provider_id, service_id) DO UPDATE
SET slot_start  = EXCLUDED.slot_start,
    staff_id    = EXCLUDED.staff_id,
    computed_at = EXCLUDED.computed_at;

-- name: GetNextOpenSlot :one
SELECT provider_id, service_id, slot_start, staff_id, computed_at
FROM next_open_slots
WHERE provider_id = @provider_id AND service_id = @service_id;

-- name: ListServicesForSlotRefresh :many
-- The services of a provider whose next open slot is refreshed; an empty
-- service_ids array means all of them.
SELECT s.id
FROM services s
WHERE s.provider_id = @provider_id
  AND s.deleted_at IS NULL
  AND (cardinality(@service_ids::text[]) = 0 OR s.id = ANY(@service_ids::text[]))
ORDER BY s.id;

-- name: ListSlotSweepPairs :many
-- Every non-deleted service of a verified provider (hourly sweep).
SELECT s.provider_id, s.id AS service_id
FROM services s
JOIN providers p ON p.id = s.provider_id
WHERE p.status = 'verified' AND p.deleted_at IS NULL AND s.deleted_at IS NULL
ORDER BY s.provider_id, s.id;

-- name: DeleteNextOpenSlotsForDeletedServices :execrows
-- Drops rows of deleted services and of providers that are no longer bookable.
DELETE FROM next_open_slots n
USING services s, providers p
WHERE s.id = n.service_id AND p.id = n.provider_id
  AND (s.deleted_at IS NOT NULL OR p.status <> 'verified' OR p.deleted_at IS NOT NULL);
