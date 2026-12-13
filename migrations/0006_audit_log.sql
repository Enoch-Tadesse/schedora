-- +goose Up
CREATE TABLE audit_log (
    id            text        PRIMARY KEY CHECK (id LIKE 'aud\_%'),
    actor_user_id text,
    actor_role    text        NOT NULL,
    provider_id   text,
    action        text        NOT NULL,
    target_type   text        NOT NULL,
    target_id     text        NOT NULL,
    before        jsonb,
    after         jsonb,
    request_id    text,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX audit_actor_idx ON audit_log (actor_user_id, created_at);
CREATE INDEX audit_target_idx ON audit_log (target_type, target_id, created_at);

-- Append-only: INSERT and SELECT only, for every non-owner role.
SELECT app_grant_append_only('audit_log');

ALTER TABLE audit_log ENABLE ROW LEVEL SECURITY;

CREATE POLICY audit_log_insert ON audit_log FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'admin'
        OR provider_id IS NULL
        OR provider_id = app_current_provider_id()
    );

CREATE POLICY audit_log_select ON audit_log FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

-- +goose Down
DROP TABLE IF EXISTS audit_log;
