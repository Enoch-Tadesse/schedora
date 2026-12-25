-- +goose Up
-- Day operations (TSP §3.2, §4.9, §5.8, S10): evidence files, disputes,
-- provider-failure reports and what counts against a business.

CREATE TABLE attachments (
    id            text        PRIMARY KEY CHECK (id LIKE 'atc\_%'),
    owner_user_id text        NOT NULL REFERENCES users (id),
    purpose       text        NOT NULL CHECK (purpose IN ('evidence', 'payment_proof', 'verification_document', 'provider_photo')),
    object_key    text        NOT NULL,
    content_type  text        NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'application/pdf')),
    size_bytes    integer     NOT NULL CHECK (size_bytes BETWEEN 1 AND 5242880),
    sha256        bytea       NOT NULL,
    created_at    timestamptz NOT NULL,
    deleted_at    timestamptz,
    CONSTRAINT attachments_object_key_unique UNIQUE (object_key)
);

CREATE INDEX attachments_owner_idx ON attachments (owner_user_id);

CREATE TABLE disputes (
    id                  text        PRIMARY KEY CHECK (id LIKE 'dsp\_%'),
    booking_id          text        NOT NULL REFERENCES bookings (id),
    strike_id           text        REFERENCES strikes (id),
    user_id             text        NOT NULL REFERENCES users (id),
    claim_type          text        NOT NULL CHECK (claim_type IN ('attended_served', 'attended_provider_absent', 'penalty_incorrect')),
    window_ends_at      timestamptz NOT NULL,
    reason              text        NOT NULL CHECK (char_length(reason) BETWEEN 10 AND 2000),
    attachment_ids      text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(attachment_ids) <= 5),
    status              text        NOT NULL CHECK (status IN ('open', 'resolved')),
    outcome             text        CHECK (outcome IN ('completed', 'provider_no_show', 'upheld_no_show', 'penalty_removed')),
    resolved_by_user_id text        REFERENCES users (id),
    resolution_note     text,
    created_at          timestamptz NOT NULL,
    resolved_at         timestamptz,
    CONSTRAINT disputes_booking_unique UNIQUE (booking_id),
    CONSTRAINT disputes_resolved_has_outcome CHECK (
        (status = 'resolved') = (outcome IS NOT NULL AND resolved_at IS NOT NULL AND resolution_note IS NOT NULL)
    )
);

CREATE INDEX disputes_attachments_idx ON disputes USING gin (attachment_ids);

CREATE TABLE provider_failure_reports (
    id                  text        PRIMARY KEY CHECK (id LIKE 'rpt\_%'),
    booking_id          text        NOT NULL REFERENCES bookings (id),
    user_id             text        NOT NULL REFERENCES users (id),
    description         text        NOT NULL CHECK (char_length(description) BETWEEN 10 AND 2000),
    attachment_ids      text[]      NOT NULL DEFAULT '{}' CHECK (cardinality(attachment_ids) <= 5),
    status              text        NOT NULL CHECK (status IN ('open', 'upheld', 'rejected')),
    resolved_by_user_id text        REFERENCES users (id),
    resolution_note     text,
    created_at          timestamptz NOT NULL,
    resolved_at         timestamptz,
    CONSTRAINT provider_failure_reports_booking_unique UNIQUE (booking_id),
    CONSTRAINT provider_failure_reports_closed_has_note CHECK (
        (status <> 'open') = (resolved_at IS NOT NULL AND resolution_note IS NOT NULL)
    )
);

CREATE INDEX reports_open_idx ON provider_failure_reports (booking_id) WHERE status = 'open';
CREATE INDEX reports_attachments_idx ON provider_failure_reports USING gin (attachment_ids);

CREATE TABLE reliability_events (
    id          text         PRIMARY KEY CHECK (id LIKE 'rel\_%'),
    provider_id text         NOT NULL REFERENCES providers (id),
    booking_id  text         REFERENCES bookings (id),
    kind        text         NOT NULL CHECK (kind IN ('provider_no_show', 'provider_cancellation', 'stale_refund')),
    weight      numeric(4,1) NOT NULL CHECK (weight > 0),
    created_at  timestamptz  NOT NULL,
    voided_at   timestamptz
);

CREATE INDEX reliability_events_provider_idx ON reliability_events (provider_id, created_at) WHERE voided_at IS NULL;
CREATE UNIQUE INDEX reliability_events_once ON reliability_events (booking_id, kind) WHERE kind <> 'stale_refund';

-- The settlement job looks for penalties whose dispute window has closed.
CREATE INDEX bookings_penalty_idx ON bookings (penalty_applied_at) WHERE penalty_applied_at IS NOT NULL;

-- Businesses have been cancelling bookings since S08, before this table.
INSERT INTO reliability_events (id, provider_id, booking_id, kind, weight, created_at)
SELECT DISTINCT ON (h.booking_id)
    'rel_' || (
        SELECT string_agg(substr('0123456789abcdefghjkmnpqrstvwxyz', 1 + floor(random() * 32)::int, 1), '')
        FROM generate_series(1, 20)
        WHERE h.id IS NOT NULL -- evaluated once per row
    ),
    h.provider_id, h.booking_id, 'provider_cancellation', 3, h.created_at
FROM booking_history h
WHERE h.action = 'cancelled' AND h.actor_role IN ('owner', 'receptionist')
ORDER BY h.booking_id, h.created_at;

SELECT app_grant_read_write('attachments');
SELECT app_grant_read_write('disputes');
SELECT app_grant_read_write('provider_failure_reports');
SELECT app_grant_read_write('reliability_events');

-- RLS (TSP §6.1). An uploader reads their own files; everyone else goes
-- through attachment_lookup.
ALTER TABLE attachments ENABLE ROW LEVEL SECURITY;
CREATE POLICY attachments_scope ON attachments FOR ALL TO schedora_app
    USING (app_scope() = 'admin' OR (app_scope() = 'customer' AND owner_user_id = app_current_user_id()))
    WITH CHECK (app_scope() = 'admin' OR (app_scope() = 'customer' AND owner_user_id = app_current_user_id()));

ALTER TABLE disputes ENABLE ROW LEVEL SECURITY;
CREATE POLICY disputes_read ON disputes FOR SELECT TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = disputes.booking_id));
CREATE POLICY disputes_insert ON disputes FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'customer' AND user_id = app_current_user_id()
        AND EXISTS (SELECT 1 FROM bookings b WHERE b.id = disputes.booking_id AND b.booking_account_id = app_current_user_id())
    );
CREATE POLICY disputes_update ON disputes FOR UPDATE TO schedora_app
    USING (app_scope() = 'admin') WITH CHECK (app_scope() = 'admin');

ALTER TABLE provider_failure_reports ENABLE ROW LEVEL SECURITY;
CREATE POLICY provider_failure_reports_read ON provider_failure_reports FOR SELECT TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = provider_failure_reports.booking_id));
CREATE POLICY provider_failure_reports_insert ON provider_failure_reports FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'customer' AND user_id = app_current_user_id()
        AND EXISTS (SELECT 1 FROM bookings b WHERE b.id = provider_failure_reports.booking_id AND b.booking_account_id = app_current_user_id())
    );
CREATE POLICY provider_failure_reports_update ON provider_failure_reports FOR UPDATE TO schedora_app
    USING (app_scope() = 'admin') WITH CHECK (app_scope() = 'admin');

-- The business scope writes one kind of event: a booking it has cancelled.
ALTER TABLE reliability_events ENABLE ROW LEVEL SECURITY;
CREATE POLICY reliability_events_read ON reliability_events FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    );
CREATE POLICY reliability_events_insert ON reliability_events FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider' AND provider_id = app_current_provider_id() AND kind = 'provider_cancellation'
            AND EXISTS (
                SELECT 1 FROM bookings b
                WHERE b.id = reliability_events.booking_id AND b.provider_id = reliability_events.provider_id AND b.status = 'cancelled'
            )
        )
    );
CREATE POLICY reliability_events_update ON reliability_events FOR UPDATE TO schedora_app
    USING (app_scope() = 'admin') WITH CHECK (app_scope() = 'admin');

-- A no-show gives its customer a pending strike too.
ALTER POLICY strikes_insert ON strikes WITH CHECK (
    app_scope() = 'admin'
    OR (
        app_scope() = 'customer'
        AND user_id = app_current_user_id()
        AND (
            carried_over
            OR (
                status = 'pending'
                AND EXISTS (
                    SELECT 1 FROM bookings b
                    WHERE b.id = strikes.booking_id
                      AND b.booking_account_id = app_current_user_id()
                      AND b.status IN ('cancelled', 'no_show')
                      AND b.penalty_applied_at IS NOT NULL
                )
            )
        )
    )
);

-- +goose StatementBegin
-- Who may open a file (TSP §3.2): its uploader, admins, and for evidence the
-- owners of the business the case is about. No row means no access.
CREATE FUNCTION attachment_lookup(p_attachment_id text, p_user_id text)
    RETURNS TABLE (object_key text, is_uploader boolean)
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT a.object_key, a.owner_user_id = p_user_id
    FROM attachments a
    WHERE a.id = p_attachment_id AND a.deleted_at IS NULL
      AND (
          a.owner_user_id = p_user_id
          OR EXISTS (SELECT 1 FROM users u WHERE u.id = p_user_id AND u.platform_role = 'admin')
          OR (
              a.purpose = 'evidence'
              AND EXISTS (
                  SELECT 1
                  FROM (
                      SELECT d.booking_id FROM disputes d WHERE d.attachment_ids @> ARRAY[a.id]
                      UNION ALL
                      SELECT r.booking_id FROM provider_failure_reports r WHERE r.attachment_ids @> ARRAY[a.id]
                  ) c
                  JOIN bookings b ON b.id = c.booking_id
                  JOIN memberships m ON m.provider_id = b.provider_id
                  WHERE m.user_id = p_user_id AND m.role = 'owner' AND m.removed_at IS NULL
              )
          )
      )
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION attachment_lookup(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION attachment_lookup(text, text) TO schedora_app;

-- +goose Down
DROP FUNCTION IF EXISTS attachment_lookup(text, text);
ALTER POLICY strikes_insert ON strikes WITH CHECK (
    app_scope() = 'admin'
    OR (
        app_scope() = 'customer'
        AND user_id = app_current_user_id()
        AND (
            carried_over
            OR (
                status = 'pending'
                AND EXISTS (
                    SELECT 1 FROM bookings b
                    WHERE b.id = strikes.booking_id
                      AND b.booking_account_id = app_current_user_id()
                      AND b.status = 'cancelled'
                      AND b.penalty_applied_at IS NOT NULL
                )
            )
        )
    )
);
DROP INDEX IF EXISTS bookings_penalty_idx;
DROP TABLE IF EXISTS reliability_events;
DROP TABLE IF EXISTS provider_failure_reports;
DROP TABLE IF EXISTS disputes;
DROP TABLE IF EXISTS attachments;
