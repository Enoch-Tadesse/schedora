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

-- name: ListRulesInEffectFrom :many
-- The rules of one calendar (staff_id NULL: opening hours) that apply on or
-- after a date. New weekly hours replace them from that date.
SELECT id, weekday, start_local, end_local, effective_from, effective_to
FROM schedule_rules
WHERE provider_id = @provider_id
  AND staff_id IS NOT DISTINCT FROM sqlc.narg('staff_id')
  AND (effective_to IS NULL OR effective_to >= @from_date)
ORDER BY id;

-- name: DeleteRulesStartingFrom :exec
DELETE FROM schedule_rules
WHERE provider_id = @provider_id
  AND staff_id IS NOT DISTINCT FROM sqlc.narg('staff_id')
  AND effective_from >= @from_date;

-- name: EndRulesAfter :exec
-- Rules that end earlier keep their end.
UPDATE schedule_rules
SET effective_to = @last_date
WHERE provider_id = @provider_id
  AND staff_id IS NOT DISTINCT FROM sqlc.narg('staff_id')
  AND effective_from <= @last_date
  AND (effective_to IS NULL OR effective_to > @last_date);

-- name: InsertScheduleRule :exec
INSERT INTO schedule_rules (id, provider_id, staff_id, weekday, start_local, end_local, effective_from)
VALUES (@id, @provider_id, sqlc.narg('staff_id'), @weekday, @start_local, @end_local, @effective_from);

-- name: GetStaffRule :one
SELECT id, weekday, start_local, end_local, effective_from, effective_to
FROM schedule_rules
WHERE id = @id AND provider_id = @provider_id AND staff_id = @staff_id::text;

-- name: DeleteRuleBreaks :exec
DELETE FROM schedule_breaks WHERE provider_id = @provider_id AND rule_id = @rule_id;

-- name: InsertScheduleBreak :exec
INSERT INTO schedule_breaks (id, provider_id, staff_id, rule_id, start_local, end_local)
VALUES (@id, @provider_id, @staff_id, @rule_id, @start_local, @end_local);

-- name: InsertTimeOff :exec
INSERT INTO time_off (id, provider_id, staff_id, kind, during, reason, created_by_user_id, created_at)
VALUES (
    @id, @provider_id, sqlc.narg('staff_id'), @kind,
    tstzrange(@start_at::timestamptz, @end_at::timestamptz, '[)'), sqlc.narg('reason'), @created_by_user_id, @now
);

-- name: GetTimeOff :one
SELECT id, staff_id, kind FROM time_off
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: RemoveTimeOff :execrows
UPDATE time_off SET deleted_at = @now
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: BumpStaffScheduleVersions :many
UPDATE staff SET schedule_version = schedule_version + 1, updated_at = @now
WHERE provider_id = @provider_id AND id = ANY(@ids::text[])
RETURNING id, schedule_version;

-- name: BumpProviderScheduleVersion :exec
UPDATE providers SET schedule_version = schedule_version + 1, updated_at = @now
WHERE id = @provider_id;

-- name: DeleteStaffServicesForStaff :exec
-- Services no longer offered keep theirs: they may still have bookings.
DELETE FROM staff_services ss
USING services s
WHERE ss.provider_id = @provider_id AND ss.staff_id = @staff_id
  AND s.id = ss.service_id AND s.deleted_at IS NULL;

-- name: ListLiveServiceIDs :many
SELECT id FROM services
WHERE provider_id = @provider_id AND deleted_at IS NULL
ORDER BY id;

-- name: ListEligibility :many
-- Who does what, with every live staff calendar of the business.
SELECT s.id AS staff_id, s.display_name,
    coalesce(array_agg(ss.service_id ORDER BY ss.service_id) FILTER (WHERE ss.service_id IS NOT NULL), '{}')::text[] AS service_ids
FROM staff s
LEFT JOIN staff_services ss ON ss.staff_id = s.id AND ss.provider_id = s.provider_id
WHERE s.provider_id = @provider_id AND s.deleted_at IS NULL
GROUP BY s.id, s.display_name
ORDER BY s.id;

-- name: RemoveStaff :exec
-- The calendar goes, and its feed link with it.
UPDATE staff SET deleted_at = @now, updated_at = @now, ics_key_hash = NULL
WHERE id = @id AND provider_id = @provider_id AND deleted_at IS NULL;

-- name: EndStaffMemberships :execrows
-- Members of the staff role lose access with their calendar.
UPDATE memberships SET removed_at = @now
WHERE provider_id = @provider_id AND staff_id = @staff_id::text AND role = 'staff' AND removed_at IS NULL;

-- name: UnlinkStaffMemberships :exec
-- An owner who also served customers stays an owner.
UPDATE memberships SET staff_id = NULL
WHERE provider_id = @provider_id AND staff_id = @staff_id::text AND role <> 'staff' AND removed_at IS NULL;

-- name: ListBookingsAhead :many
-- Active bookings of the calendars that are not over: what a schedule change
-- may take the time from.
SELECT
    b.id, b.version, b.status, b.staff_id, b.service_id, b.snapshot,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    lower(b.staff_blocked_during)::timestamptz AS blocked_start,
    upper(b.staff_blocked_during)::timestamptz AS blocked_end,
    a.display_name AS attendee_name
FROM bookings b
JOIN attendee_profiles a ON a.id = b.attendee_id
WHERE b.provider_id = @provider_id
  AND b.staff_id = ANY(@staff_ids::text[])
  AND upper(b.appointment_during) > @now::timestamptz
  AND (b.status = 'confirmed' OR (b.status = 'pending' AND b.expires_at > @now::timestamptz))
ORDER BY lower(b.appointment_during), b.id;

-- name: CountBookingsAhead :one
SELECT count(*) FROM bookings
WHERE provider_id = @provider_id
  AND staff_id = @staff_id
  AND upper(appointment_during) > @now::timestamptz
  AND (status = 'confirmed' OR (status = 'pending' AND expires_at > @now::timestamptz));

-- name: LockFutureBookings :many
SELECT id FROM bookings
WHERE provider_id = @provider_id
  AND lower(appointment_during) > @now::timestamptz
  AND (status = 'confirmed' OR (status = 'pending' AND expires_at > @now::timestamptz))
ORDER BY id
FOR UPDATE;

-- name: RewriteBookingPlaces :many
-- The business has a new name or place. A move lets customers cancel for free
-- and is a change of the booking; a new name is not.
UPDATE bookings
SET operational = (operational - 'woreda') || @place::jsonb,
    free_cancel_until = CASE WHEN @moved::boolean THEN lower(appointment_during) ELSE free_cancel_until END,
    version = CASE WHEN @moved::boolean THEN version + 1 ELSE version END,
    updated_at = @now
WHERE id = ANY(@ids::text[])
RETURNING id, status, version;
