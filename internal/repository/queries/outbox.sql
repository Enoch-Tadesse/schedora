-- name: InsertOutboxEvent :exec
INSERT INTO outbox_events (
    id, aggregate_type, aggregate_id, aggregate_version, event_type, payload, next_attempt_at, created_at
) VALUES (
    sqlc.arg(id), sqlc.arg(aggregate_type), sqlc.arg(aggregate_id), sqlc.narg(aggregate_version),
    sqlc.arg(event_type), sqlc.arg(payload), sqlc.arg(now), sqlc.arg(now)
);

-- name: ClaimOutboxEvents :many
SELECT id, aggregate_type, aggregate_id, aggregate_version, event_type, payload, attempts
FROM outbox_events
WHERE status = 'pending' AND next_attempt_at <= sqlc.arg(now)
ORDER BY next_attempt_at, id
LIMIT sqlc.arg(batch_size)
FOR UPDATE SKIP LOCKED;

-- name: MarkOutboxProcessed :exec
UPDATE outbox_events
SET status = 'processed', attempts = attempts + 1, processed_at = sqlc.arg(now), last_error = NULL
WHERE id = sqlc.arg(id);

-- name: MarkOutboxRetry :exec
UPDATE outbox_events
SET attempts = attempts + 1, next_attempt_at = sqlc.arg(next_attempt_at), last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id);

-- name: MarkOutboxFailed :exec
UPDATE outbox_events
SET status = 'failed', attempts = attempts + 1, last_error = sqlc.arg(last_error)
WHERE id = sqlc.arg(id);

-- name: OutboxLagSeconds :one
SELECT coalesce(extract(epoch FROM (sqlc.arg(now)::timestamptz - min(next_attempt_at))), 0)::float8 AS lag_seconds
FROM outbox_events
WHERE status = 'pending' AND next_attempt_at <= sqlc.arg(now)::timestamptz;
