-- +goose Up
-- A business asks to be verified with its documents, and an admin decides
-- (TSP §3.2 provider_applications). One question at a time is open.
CREATE TABLE provider_applications (
    id                      text        PRIMARY KEY CHECK (id LIKE 'pap\_%'),
    provider_id             text        NOT NULL REFERENCES providers (id),
    document_attachment_ids text[]      NOT NULL CHECK (cardinality(document_attachment_ids) BETWEEN 1 AND 5),
    submitted_at            timestamptz NOT NULL,
    status                  text        NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted', 'approved', 'rejected')),
    reviewer_user_id        text        REFERENCES users (id),
    reason                  text,
    missing_items           text[]      NOT NULL DEFAULT '{}',
    decided_at              timestamptz,
    CONSTRAINT provider_applications_decided_by_someone CHECK (
        status = 'submitted' OR (reviewer_user_id IS NOT NULL AND reason IS NOT NULL AND decided_at IS NOT NULL)
    )
);

CREATE UNIQUE INDEX provider_applications_one_submitted ON provider_applications (provider_id) WHERE status = 'submitted';
CREATE INDEX provider_applications_provider_idx ON provider_applications (provider_id, submitted_at);
CREATE INDEX provider_applications_queue_idx ON provider_applications (status, submitted_at, id);

-- The admin queue lists open cases, oldest first.
CREATE INDEX disputes_queue_idx ON disputes (created_at, id) WHERE status = 'open';
CREATE INDEX provider_failure_reports_queue_idx ON provider_failure_reports (created_at, id) WHERE status = 'open';

SELECT app_grant_read_write('provider_applications');

ALTER TABLE provider_applications ENABLE ROW LEVEL SECURITY;
CREATE POLICY provider_applications_read ON provider_applications FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    );
CREATE POLICY provider_applications_submit ON provider_applications FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL
        AND status = 'submitted'
    );
CREATE POLICY provider_applications_decide ON provider_applications FOR UPDATE TO schedora_app
    USING (app_scope() = 'admin') WITH CHECK (app_scope() = 'admin');

-- +goose Down
DROP INDEX IF EXISTS provider_failure_reports_queue_idx;
DROP INDEX IF EXISTS disputes_queue_idx;
DROP TABLE IF EXISTS provider_applications;
