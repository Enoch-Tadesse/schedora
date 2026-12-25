-- Notifications: the outbox handler, the push sender, reminders and the inbox
-- (TSP §4.11, §5.9, S12).

-- name: GetNotifyBooking :one
-- Everything a message says about a booking, as it is now.
SELECT
    b.id, b.provider_id, b.staff_id, b.booking_account_id, b.created_by_user_id, b.created_by_role, b.status, b.version,
    lower(b.appointment_during)::timestamptz AS start_at,
    upper(b.appointment_during)::timestamptz AS end_at,
    b.expires_at, b.penalty_applied_at, b.status_reason, b.snapshot, b.operational, b.payment_status,
    a.display_name AS attendee_name, p.time_zone,
    EXISTS (SELECT 1 FROM booking_history h WHERE h.booking_id = b.id AND h.action = 'approved') AS approved
FROM bookings b
JOIN attendee_profiles a ON a.id = b.attendee_id
JOIN providers p ON p.id = b.provider_id
WHERE b.id = @id;

-- name: LastBookingAction :one
-- Who last did this to the booking, and why.
SELECT actor_user_id, actor_role, reason
FROM booking_history
WHERE booking_id = @booking_id AND action = ANY(@actions::text[])
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: HasNewerEvent :one
-- Whether a newer event of these types has overtaken one about the same
-- booking. Events that failed for good overtake nothing.
SELECT EXISTS (
    SELECT 1 FROM outbox_events e
    WHERE e.aggregate_id = @booking_id::text AND e.aggregate_version > @version::integer
      AND e.event_type = ANY(@event_types::text[]) AND e.status <> 'failed'
);

-- name: ListNotifyMembers :many
-- Owners and receptionists of a business, and the staff member's own login.
SELECT m.user_id, m.role
FROM memberships m
WHERE m.provider_id = @provider_id AND m.removed_at IS NULL
  AND (m.role IN ('owner', 'receptionist') OR (m.role = 'staff' AND m.staff_id = @staff_id::text))
ORDER BY m.id;

-- name: InsertNotification :execrows
INSERT INTO notifications (
    id, recipient_user_id, event_id, booking_id, type, title, body, deep_link, urgent, delivery_status, delivery_status_at, created_at
) VALUES (
    @id, @recipient_user_id, @event_id, sqlc.narg('booking_id'), @type, @title, @body, @deep_link, @urgent, 'pending', @now, @now
)
ON CONFLICT (event_id, recipient_user_id) DO NOTHING;

-- name: ListLiveSubscriptions :many
SELECT id FROM push_subscriptions
WHERE user_id = @user_id AND deleted_at IS NULL
ORDER BY id
FOR SHARE;

-- name: InsertPushDelivery :exec
INSERT INTO push_deliveries (id, notification_id, subscription_id, status, next_attempt_at, created_at, updated_at)
VALUES (@id, @notification_id, @subscription_id, 'pending', @next_attempt_at, @now, @now);

-- name: SetNoSubscription :exec
UPDATE notifications SET delivery_status = 'no_subscription', delivery_status_at = @now WHERE id = @id;

-- name: ClaimDueDeliveries :many
-- Takes deliveries that are due and hides them for the lease. A worker that
-- dies while sending leaves them to be sent again when the lease ends.
UPDATE push_deliveries d
SET next_attempt_at = @lease_until, updated_at = @now
WHERE d.id IN (
    SELECT p.id FROM push_deliveries p
    WHERE p.status = 'pending' AND p.next_attempt_at <= @now
    ORDER BY p.next_attempt_at, p.id
    LIMIT @row_limit
    FOR UPDATE SKIP LOCKED
)
RETURNING d.id;

-- name: GetDelivery :one
-- One claimed delivery with what the push needs.
SELECT
    d.id, d.attempts, d.notification_id, d.subscription_id, n.type, n.title, n.body, n.deep_link, n.urgent, n.booking_id, n.recipient_user_id,
    s.endpoint, s.p256dh, s.auth_secret,
    -- Whoever signs in on a browser takes its subscription over.
    (s.deleted_at IS NOT NULL OR s.user_id <> n.recipient_user_id)::boolean AS subscription_gone,
    e.event_type, e.aggregate_version, lower(b.appointment_during)::timestamptz AS start_at, b.version AS booking_version, p.time_zone,
    (b.status IS NOT DISTINCT FROM 'confirmed')::boolean AS booking_confirmed
FROM push_deliveries d
JOIN notifications n ON n.id = d.notification_id
JOIN push_subscriptions s ON s.id = d.subscription_id
JOIN outbox_events e ON e.id = n.event_id
LEFT JOIN bookings b ON b.id = n.booking_id
LEFT JOIN providers p ON p.id = b.provider_id
WHERE d.id = @id AND d.status = 'pending';

-- name: LockNotification :exec
SELECT 1 FROM notifications WHERE id = @id FOR UPDATE;

-- name: RecordDelivery :execrows
-- A receipt that arrived before the push service's answer stands.
UPDATE push_deliveries
SET status = @status, attempts = @attempts, next_attempt_at = sqlc.narg('next_attempt_at'), updated_at = @now
WHERE id = @id AND status = 'pending';

-- name: InsertPushAttempt :exec
INSERT INTO push_attempts (id, delivery_id, attempt_no, http_status, outcome, created_at)
VALUES (@id, @delivery_id, @attempt_no, sqlc.narg('http_status'), @outcome, @now);

-- name: RollUpDeliveries :one
-- Recomputes a notification from its deliveries (TSP §3.2).
UPDATE notifications n
SET delivery_status = r.status,
    delivery_status_at = CASE WHEN n.delivery_status = r.status THEN n.delivery_status_at ELSE @now END
FROM (
    SELECT CASE
        WHEN count(*) = 0 THEN 'no_subscription'
        WHEN bool_or(d.status = 'displayed') THEN 'displayed'
        WHEN bool_or(d.status = 'accepted') THEN 'delivered'
        WHEN bool_or(d.status = 'pending') THEN 'pending'
        WHEN bool_or(d.status = 'overtaken') THEN 'overtaken'
        ELSE 'failed'
    END AS status
    FROM push_deliveries d WHERE d.notification_id = @id
) r
WHERE n.id = @id
RETURNING n.delivery_status;

-- name: MarkSubscriptionUsed :exec
UPDATE push_subscriptions SET last_success_at = @now WHERE id = @id;

-- name: DeleteGoneSubscription :exec
UPDATE push_subscriptions SET deleted_at = @now WHERE id = @id AND user_id = @user_id AND deleted_at IS NULL;

-- name: LockBookingToken :one
-- The booking of a reminder, locked so that its manage token can be replaced.
SELECT status, version, lower(appointment_during)::timestamptz AS start_at FROM bookings WHERE id = @id FOR UPDATE;

-- name: HasManageToken :one
SELECT EXISTS (SELECT 1 FROM manage_tokens WHERE token_hash = @token_hash);

-- name: InsertActionToken :exec
INSERT INTO action_tokens (id, user_id, booking_id, allowed_actions, expected_version, token_hash, expires_at)
VALUES (@id, @user_id, @booking_id, @allowed_actions, @expected_version, @token_hash, @expires_at);

-- name: UseActionToken :execrows
UPDATE action_tokens SET used_at = @now WHERE id = @id AND used_at IS NULL AND expires_at > @now;

-- name: ClaimDueReminders :many
SELECT r.id, r.booking_id, r.kind, r.appointment_start,
       b.provider_id, b.status, b.version, lower(b.appointment_during)::timestamptz AS start_at,
       (b.booking_account_id IS NOT NULL)::boolean AS has_account
FROM reminders r
JOIN bookings b ON b.id = r.booking_id
WHERE r.status = 'scheduled' AND r.send_at <= @now
ORDER BY r.send_at, r.id
LIMIT @row_limit
FOR UPDATE OF r SKIP LOCKED;

-- name: SetReminderStatus :exec
UPDATE reminders
SET status = @status, queued_at = coalesce(sqlc.narg('queued_at'), queued_at)
WHERE id = @id;

-- name: SetReminderNotification :exec
UPDATE reminders SET notification_id = @notification_id WHERE id = @id;

-- name: ClaimUnconfirmedReminders :many
-- Reminders sent before the cutoff that no device has shown.
SELECT r.id, r.booking_id, r.appointment_start, b.provider_id, b.status, b.version,
       lower(b.appointment_during)::timestamptz AS start_at
FROM reminders r
JOIN bookings b ON b.id = r.booking_id
WHERE r.status = 'queued' AND r.queued_at <= @cutoff
ORDER BY r.queued_at, r.id
LIMIT @row_limit
FOR UPDATE OF r SKIP LOCKED;

-- name: ListInbox :many
SELECT id, type, title, body, deep_link, booking_id, urgent, read_at, created_at
FROM notifications
WHERE recipient_user_id = @user_id
  AND (NOT @unread_only::boolean OR read_at IS NULL)
  AND (sqlc.narg('before_created')::timestamptz IS NULL
       OR (created_at, id) < (sqlc.narg('before_created')::timestamptz, sqlc.narg('before_id')::text))
ORDER BY created_at DESC, id DESC
LIMIT @row_limit;

-- name: CountUnread :one
SELECT count(*) FROM notifications WHERE recipient_user_id = @user_id AND read_at IS NULL;

-- name: MarkNotificationRead :execrows
UPDATE notifications SET read_at = coalesce(read_at, @now) WHERE id = @id AND recipient_user_id = @user_id;

-- name: MarkAllNotificationsRead :execrows
UPDATE notifications SET read_at = @now WHERE recipient_user_id = @user_id AND read_at IS NULL;

-- name: DeletePushSubscription :execrows
UPDATE push_subscriptions SET deleted_at = @now WHERE id = @id AND user_id = @user_id AND deleted_at IS NULL;

-- name: ListNotificationFailures :many
-- The latest message about each booking that did not reach its customer
-- (PRV-37). A later message that did arrive takes the booking off the list.
SELECT
    n.id, n.booking_id, n.type, a.display_name AS attendee_name, a.phone_e164, n.created_at,
    lower(b.appointment_during)::timestamptz AS start_at, b.snapshot,
    (CASE WHEN r.id IS NOT NULL AND n.delivery_status NOT IN ('failed', 'no_subscription')
          THEN r.queued_at + interval '30 minutes' ELSE n.delivery_status_at END)::timestamptz AS failed_at
FROM notifications n
JOIN bookings b ON b.id = n.booking_id
JOIN attendee_profiles a ON a.id = b.attendee_id
LEFT JOIN reminders r ON r.notification_id = n.id AND r.status = 'undelivered'
WHERE b.provider_id = @provider_id AND n.recipient_user_id = b.booking_account_id
  AND (n.delivery_status IN ('failed', 'no_subscription') OR r.id IS NOT NULL)
  AND NOT EXISTS (
      SELECT 1 FROM notifications later
      WHERE later.booking_id = n.booking_id AND later.recipient_user_id = n.recipient_user_id
        AND (later.created_at, later.id) > (n.created_at, n.id)
  )
  AND (sqlc.narg('before_created')::timestamptz IS NULL
       OR (n.created_at, n.id) < (sqlc.narg('before_created')::timestamptz, sqlc.narg('before_id')::text))
ORDER BY n.created_at DESC, n.id DESC
LIMIT @row_limit;
