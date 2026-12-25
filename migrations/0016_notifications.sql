-- +goose Up
-- Notifications (TSP §3.2, §4.11, §5.9, S12): the inbox, the devices that
-- receive pushes, one delivery per device, and one-tap answers to requests.

CREATE TABLE notifications (
    id                 text        PRIMARY KEY CHECK (id LIKE 'ntf\_%'),
    recipient_user_id  text        NOT NULL REFERENCES users (id),
    event_id           text        NOT NULL REFERENCES outbox_events (id),
    booking_id         text        REFERENCES bookings (id),
    type               text        NOT NULL,
    title              text        NOT NULL CHECK (char_length(title) BETWEEN 1 AND 65),
    body               text        NOT NULL CHECK (char_length(body) BETWEEN 1 AND 240),
    deep_link          text        NOT NULL CHECK (deep_link ~ '^/([^/\\]|$)'),
    urgent             boolean     NOT NULL DEFAULT false,
    marketing          boolean     NOT NULL DEFAULT false,
    delivery_status    text        NOT NULL DEFAULT 'pending' CHECK (delivery_status IN (
        'pending', 'delivered', 'displayed', 'failed', 'no_subscription'
    )),
    -- When delivery_status last changed: the failed list shows it.
    delivery_status_at timestamptz NOT NULL,
    read_at            timestamptz,
    created_at         timestamptz NOT NULL,
    CONSTRAINT notifications_once UNIQUE (event_id, recipient_user_id)
);

CREATE INDEX notifications_inbox_idx ON notifications (recipient_user_id, created_at DESC, id DESC);
CREATE INDEX notifications_unread_idx ON notifications (recipient_user_id) WHERE read_at IS NULL;
CREATE INDEX notifications_booking_idx ON notifications (booking_id);

CREATE TABLE push_subscriptions (
    id              text        PRIMARY KEY CHECK (id LIKE 'psb\_%'),
    user_id         text        NOT NULL REFERENCES users (id),
    endpoint        text        NOT NULL CHECK (endpoint LIKE 'https://%' AND char_length(endpoint) <= 2048),
    p256dh          text        NOT NULL,
    auth_secret     text        NOT NULL,
    platform        text        NOT NULL CHECK (platform IN ('android', 'ios', 'desktop')),
    -- The sign-in that saved the device; revoking it ends the pushes. No
    -- foreign key: old sessions are purged, their devices are not.
    session_id      uuid        NOT NULL,
    last_success_at timestamptz,
    created_at      timestamptz NOT NULL,
    deleted_at      timestamptz,
    CONSTRAINT push_subscriptions_endpoint_unique UNIQUE (endpoint)
);

CREATE INDEX push_subscriptions_user_idx ON push_subscriptions (user_id) WHERE deleted_at IS NULL;
CREATE INDEX push_subscriptions_session_idx ON push_subscriptions (session_id) WHERE deleted_at IS NULL;

CREATE TABLE push_deliveries (
    id              text        PRIMARY KEY CHECK (id LIKE 'pdl\_%'),
    notification_id text        NOT NULL REFERENCES notifications (id),
    subscription_id text        NOT NULL REFERENCES push_subscriptions (id),
    status          text        NOT NULL DEFAULT 'pending' CHECK (status IN (
        'pending', 'accepted', 'displayed', 'failed', 'gone'
    )),
    attempts        smallint    NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 6),
    next_attempt_at timestamptz,
    displayed_at    timestamptz,
    created_at      timestamptz NOT NULL,
    updated_at      timestamptz NOT NULL,
    CONSTRAINT push_deliveries_once UNIQUE (notification_id, subscription_id)
);

CREATE INDEX push_deliveries_due_idx ON push_deliveries (next_attempt_at) WHERE status = 'pending';
CREATE INDEX push_deliveries_subscription_idx ON push_deliveries (subscription_id) WHERE status = 'pending';

CREATE TABLE push_attempts (
    id          text        PRIMARY KEY CHECK (id LIKE 'pat\_%'),
    delivery_id text        NOT NULL REFERENCES push_deliveries (id),
    attempt_no  smallint    NOT NULL CHECK (attempt_no BETWEEN 1 AND 6),
    http_status smallint,
    outcome     text        NOT NULL CHECK (outcome IN ('accepted', 'retry', 'gone', 'failed')),
    created_at  timestamptz NOT NULL
);

CREATE INDEX push_attempts_delivery_idx ON push_attempts (delivery_id);

CREATE TABLE action_tokens (
    id               uuid        PRIMARY KEY,
    user_id          text        NOT NULL REFERENCES users (id),
    booking_id       text        NOT NULL REFERENCES bookings (id),
    allowed_actions  text[]      NOT NULL CHECK (allowed_actions <@ ARRAY['approve', 'decline'] AND cardinality(allowed_actions) > 0),
    expected_version integer     NOT NULL,
    token_hash       bytea       NOT NULL,
    expires_at       timestamptz NOT NULL,
    used_at          timestamptz,
    CONSTRAINT action_tokens_hash_unique UNIQUE (token_hash)
);

CREATE INDEX action_tokens_booking_idx ON action_tokens (booking_id);

ALTER TABLE reminders ADD COLUMN notification_id text REFERENCES notifications (id);
CREATE INDEX reminders_notification_idx ON reminders (notification_id) WHERE notification_id IS NOT NULL;
CREATE INDEX reminders_queued_idx ON reminders (queued_at) WHERE status = 'queued';

-- Finds events that a newer one about the same booking has overtaken.
CREATE INDEX outbox_events_aggregate_idx ON outbox_events (aggregate_id, aggregate_version) WHERE aggregate_version IS NOT NULL;

SELECT app_grant_read_write('notifications');
SELECT app_grant_read_write('push_subscriptions');
SELECT app_grant_read_write('push_deliveries');
SELECT app_grant_read_write('push_attempts');
SELECT app_grant_read_write('action_tokens');
-- Only the worker writes notifications and sends pushes.
REVOKE INSERT, DELETE ON notifications FROM schedora_app;
REVOKE ALL ON push_deliveries, push_attempts FROM schedora_app;

-- RLS (TSP §6.1). People read their own inbox; owners and receptionists also
-- read which messages about their bookings failed.
ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
CREATE POLICY notifications_read ON notifications FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND recipient_user_id = app_current_user_id())
        OR (
            app_scope() = 'provider' AND app_current_staff_id() IS NULL
            AND EXISTS (
                SELECT 1 FROM bookings b
                WHERE b.id = notifications.booking_id AND b.provider_id = app_current_provider_id()
                  AND b.booking_account_id = notifications.recipient_user_id
            )
        )
    );
CREATE POLICY notifications_update ON notifications FOR UPDATE TO schedora_app
    USING (app_scope() = 'customer' AND recipient_user_id = app_current_user_id())
    WITH CHECK (app_scope() = 'customer' AND recipient_user_id = app_current_user_id());

ALTER TABLE push_subscriptions ENABLE ROW LEVEL SECURITY;
CREATE POLICY push_subscriptions_scope ON push_subscriptions FOR ALL TO schedora_app
    USING (app_scope() = 'customer' AND user_id = app_current_user_id())
    WITH CHECK (app_scope() = 'customer' AND user_id = app_current_user_id());

ALTER TABLE push_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE push_attempts ENABLE ROW LEVEL SECURITY;

ALTER TABLE action_tokens ENABLE ROW LEVEL SECURITY;
CREATE POLICY action_tokens_scope ON action_tokens FOR ALL TO schedora_app
    USING (app_scope() = 'provider' AND user_id = app_current_user_id())
    WITH CHECK (app_scope() = 'provider' AND user_id = app_current_user_id());

-- +goose StatementBegin
-- Saves a device. A browser has one endpoint, whoever is signed in: when
-- another account signs in on it, the device and everything still on its way
-- to it leave the previous account. An account keeps its 10 newest devices.
CREATE FUNCTION push_subscription_save(
    p_id text, p_user_id text, p_session_id uuid, p_endpoint text, p_p256dh text, p_auth_secret text, p_platform text,
    p_now timestamptz
)
    RETURNS TABLE (subscription_id text, created boolean)
    LANGUAGE plpgsql
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
DECLARE
    v_existing push_subscriptions%ROWTYPE;
BEGIN
    IF p_user_id IS DISTINCT FROM app_current_user_id() THEN
        RAISE EXCEPTION 'push_subscription_save: not the current user' USING ERRCODE = '42501';
    END IF;
    INSERT INTO push_subscriptions (id, user_id, session_id, endpoint, p256dh, auth_secret, platform, created_at)
    VALUES (p_id, p_user_id, p_session_id, p_endpoint, p_p256dh, p_auth_secret, p_platform, p_now)
    ON CONFLICT (endpoint) DO NOTHING;
    IF FOUND THEN
        subscription_id := p_id;
        created := true;
    ELSE
        SELECT * INTO STRICT v_existing FROM push_subscriptions s WHERE s.endpoint = p_endpoint FOR UPDATE;
        IF v_existing.user_id <> p_user_id THEN
            UPDATE push_deliveries d SET status = 'gone', next_attempt_at = NULL, updated_at = p_now
            WHERE d.subscription_id = v_existing.id AND d.status = 'pending';
        END IF;
        UPDATE push_subscriptions s
        SET user_id = p_user_id, session_id = p_session_id, p256dh = p_p256dh, auth_secret = p_auth_secret, platform = p_platform,
            created_at = CASE WHEN s.user_id = p_user_id AND s.deleted_at IS NULL THEN s.created_at ELSE p_now END,
            deleted_at = NULL
        WHERE s.id = v_existing.id;
        subscription_id := v_existing.id;
        created := false;
    END IF;
    UPDATE push_subscriptions s SET deleted_at = p_now
    WHERE s.id IN (
        SELECT o.id FROM push_subscriptions o
        WHERE o.user_id = p_user_id AND o.deleted_at IS NULL AND o.id <> subscription_id
        ORDER BY o.created_at DESC, o.id
        OFFSET 9
    );
    -- An access token outlives its revoked session by a few minutes.
    UPDATE push_subscriptions s SET deleted_at = p_now
    WHERE s.id = subscription_id
      AND EXISTS (SELECT 1 FROM sessions e WHERE e.id = p_session_id AND e.revoked_at IS NOT NULL);
    RETURN NEXT;
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Signing a device out ends its pushes, however the session was revoked. What
-- is still on its way is dropped by the sender.
CREATE FUNCTION push_subscriptions_end_with_session() RETURNS trigger
    LANGUAGE plpgsql
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
BEGIN
    UPDATE push_subscriptions SET deleted_at = NEW.revoked_at WHERE session_id = NEW.id AND deleted_at IS NULL;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

CREATE TRIGGER sessions_end_push AFTER UPDATE OF revoked_at ON sessions
    FOR EACH ROW WHEN (OLD.revoked_at IS NULL AND NEW.revoked_at IS NOT NULL)
    EXECUTE FUNCTION push_subscriptions_end_with_session();

-- +goose StatementBegin
-- A device showed a push. The caller has checked the signed receipt token.
CREATE FUNCTION push_receipt(p_delivery_id text, p_now timestamptz) RETURNS void
    LANGUAGE plpgsql
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
DECLARE
    v_notification_id text;
BEGIN
    SELECT notification_id INTO v_notification_id FROM push_deliveries WHERE id = p_delivery_id;
    IF v_notification_id IS NULL THEN
        RETURN;
    END IF;
    PERFORM 1 FROM notifications WHERE id = v_notification_id FOR UPDATE;
    UPDATE push_deliveries SET status = 'displayed', displayed_at = p_now, next_attempt_at = NULL, updated_at = p_now
    WHERE id = p_delivery_id AND status <> 'displayed';
    UPDATE notifications SET delivery_status = 'displayed', delivery_status_at = p_now
    WHERE id = v_notification_id AND delivery_status <> 'displayed';
    UPDATE reminders SET status = 'delivered'
    WHERE notification_id = v_notification_id AND status IN ('queued', 'undelivered');
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Whether a push can reach a person. Businesses see the answer, never the
-- devices.
CREATE FUNCTION user_has_push(p_user_id text) RETURNS boolean
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$ SELECT EXISTS (SELECT 1 FROM push_subscriptions s WHERE s.user_id = p_user_id AND s.deleted_at IS NULL) $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Resolves a notification button before any scope is set, with the latest
-- two-step check among the person's live sessions.
CREATE FUNCTION action_token_lookup(p_token_hash bytea)
    RETURNS TABLE (
        token_id uuid, user_id text, booking_id text, provider_id text, allowed_actions text[],
        expected_version integer, expires_at timestamptz, used_at timestamptz, mfa_verified_at timestamptz
    )
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT t.id, t.user_id, t.booking_id, b.provider_id, t.allowed_actions, t.expected_version, t.expires_at, t.used_at,
           (SELECT max(s.mfa_verified_at) FROM sessions s WHERE s.user_id = t.user_id AND s.revoked_at IS NULL)
    FROM action_tokens t
    JOIN bookings b ON b.id = t.booking_id
    WHERE t.token_hash = p_token_hash
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION push_subscription_save(text, text, uuid, text, text, text, text, timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION push_subscriptions_end_with_session() FROM PUBLIC;
REVOKE ALL ON FUNCTION push_receipt(text, timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION user_has_push(text) FROM PUBLIC;
REVOKE ALL ON FUNCTION action_token_lookup(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION push_subscription_save(text, text, uuid, text, text, text, text, timestamptz) TO schedora_app;
GRANT EXECUTE ON FUNCTION push_receipt(text, timestamptz) TO schedora_app;
GRANT EXECUTE ON FUNCTION user_has_push(text) TO schedora_app;
GRANT EXECUTE ON FUNCTION action_token_lookup(bytea) TO schedora_app;

-- +goose Down
DROP TRIGGER IF EXISTS sessions_end_push ON sessions;
DROP FUNCTION IF EXISTS push_subscriptions_end_with_session();
DROP FUNCTION IF EXISTS action_token_lookup(bytea);
DROP FUNCTION IF EXISTS user_has_push(text);
DROP FUNCTION IF EXISTS push_receipt(text, timestamptz);
DROP FUNCTION IF EXISTS push_subscription_save(text, text, uuid, text, text, text, text, timestamptz);
DROP INDEX IF EXISTS outbox_events_aggregate_idx;
DROP INDEX IF EXISTS reminders_queued_idx;
DROP INDEX IF EXISTS reminders_notification_idx;
ALTER TABLE reminders DROP COLUMN IF EXISTS notification_id;
DROP TABLE IF EXISTS action_tokens;
DROP TABLE IF EXISTS push_attempts;
DROP TABLE IF EXISTS push_deliveries;
DROP TABLE IF EXISTS push_subscriptions;
DROP TABLE IF EXISTS notifications;
