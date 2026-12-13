-- name: ClaimIdempotencyKey :one
-- Inserts the key, or takes over an expired one. A live conflicting row returns
-- no row; the statement waits until a concurrent first use commits or rolls back.
INSERT INTO idempotency_keys (id, actor_id, operation, key, payload_hash, created_at, expires_at)
VALUES (
    sqlc.arg(id), sqlc.arg(actor_id), sqlc.arg(operation), sqlc.arg(key),
    sqlc.arg(payload_hash), sqlc.arg(now), sqlc.arg(expires_at)
)
ON CONFLICT (actor_id, operation, key) DO UPDATE
SET id = excluded.id,
    payload_hash = excluded.payload_hash,
    status_code = NULL,
    response_body = NULL,
    created_at = excluded.created_at,
    expires_at = excluded.expires_at
WHERE idempotency_keys.expires_at <= sqlc.arg(now)
RETURNING id;

-- name: GetIdempotencyKey :one
SELECT id, payload_hash, status_code, response_body
FROM idempotency_keys
WHERE actor_id = sqlc.arg(actor_id) AND operation = sqlc.arg(operation) AND key = sqlc.arg(key);

-- name: StoreIdempotencyResponse :one
-- Returns the body as stored (jsonb normalizes it), so the first response and
-- every replay are byte-identical.
UPDATE idempotency_keys
SET status_code = sqlc.arg(status_code), response_body = sqlc.arg(response_body)
WHERE id = sqlc.arg(id)
RETURNING response_body;

-- name: DeleteExpiredIdempotencyKeys :execrows
DELETE FROM idempotency_keys WHERE expires_at <= sqlc.arg(now);
