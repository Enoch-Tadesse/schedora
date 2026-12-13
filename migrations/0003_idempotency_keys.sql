-- +goose Up
CREATE TABLE idempotency_keys (
    id            uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    actor_id      text        NOT NULL,
    operation     text        NOT NULL,
    key           text        NOT NULL CHECK (char_length(key) BETWEEN 8 AND 128),
    payload_hash  bytea       NOT NULL,
    status_code   smallint,
    response_body jsonb,
    created_at    timestamptz NOT NULL DEFAULT now(),
    expires_at    timestamptz NOT NULL,
    CONSTRAINT idempotency_keys_actor_operation_key_key UNIQUE (actor_id, operation, key)
);

CREATE INDEX idempotency_expiry_idx ON idempotency_keys (expires_at);

SELECT app_grant_read_write('idempotency_keys');

-- +goose Down
DROP TABLE IF EXISTS idempotency_keys;
