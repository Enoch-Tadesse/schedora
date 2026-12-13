-- +goose Up
CREATE TABLE outbox_events (
    id                text        PRIMARY KEY CHECK (id LIKE 'evt\_%'),
    aggregate_type    text        NOT NULL,
    aggregate_id      text        NOT NULL,
    aggregate_version integer,
    event_type        text        NOT NULL,
    payload           jsonb       NOT NULL,
    status            text        NOT NULL DEFAULT 'pending'
                                  CHECK (status IN ('pending', 'processed', 'failed')),
    attempts          smallint    NOT NULL DEFAULT 0,
    next_attempt_at   timestamptz NOT NULL DEFAULT now(),
    last_error        text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    processed_at      timestamptz
);

CREATE INDEX outbox_pending_idx ON outbox_events (next_attempt_at) WHERE status = 'pending';

-- Requests only write events; the worker claims and updates them.
REVOKE ALL ON outbox_events FROM schedora_app, schedora_worker;
GRANT INSERT ON outbox_events TO schedora_app;
GRANT SELECT, INSERT, UPDATE ON outbox_events TO schedora_worker;

-- +goose Down
DROP TABLE IF EXISTS outbox_events;
