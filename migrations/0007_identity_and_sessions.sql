-- +goose Up
CREATE TABLE users (
    id                    text        PRIMARY KEY CHECK (id LIKE 'usr\_%'),
    display_name          text        NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 80),
    phone_e164            text        CHECK (phone_e164 IS NULL OR phone_e164 ~ '^\+[1-9]\d{6,14}$'),
    phone_verified        boolean     NOT NULL DEFAULT false,
    email                 text,
    email_verified        boolean     NOT NULL DEFAULT false,
    platform_role         text        NOT NULL DEFAULT 'customer' CHECK (platform_role IN ('customer', 'admin')),
    account_status        text        NOT NULL DEFAULT 'active' CHECK (account_status IN ('active', 'under_review', 'anonymized')),
    totp_secret_enc       bytea,
    totp_enrolled_at      timestamptz,
    totp_last_used_step   bigint,
    marketing_opt_in      boolean     NOT NULL DEFAULT false,
    marketing_opt_in_at   timestamptz,
    last_active_at        timestamptz NOT NULL DEFAULT now(),
    deletion_requested_at timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    deleted_at            timestamptz,
    CONSTRAINT users_phone_verified_requires_phone CHECK (NOT phone_verified OR phone_e164 IS NOT NULL),
    CONSTRAINT users_email_verified_requires_email CHECK (NOT email_verified OR email IS NOT NULL)
);

CREATE INDEX users_phone_idx ON users (phone_e164) WHERE phone_verified;

ALTER TABLE platform_settings
    ADD CONSTRAINT platform_settings_updated_by_fk
    FOREIGN KEY (updated_by_user_id) REFERENCES users (id);

CREATE TABLE identities (
    id              text        PRIMARY KEY CHECK (id LIKE 'idn\_%'),
    user_id         text        NOT NULL REFERENCES users (id),
    provider        text        NOT NULL CHECK (provider IN ('telegram', 'google')),
    subject         text        NOT NULL,
    phone_e164      text,
    email           text,
    last_sign_in_at timestamptz NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT identities_provider_subject_unique UNIQUE (provider, subject)
);

CREATE INDEX identities_user_idx ON identities (user_id);

CREATE TABLE sessions (
    id                  uuid        PRIMARY KEY,
    user_id             text        NOT NULL REFERENCES users (id),
    refresh_token_hash  bytea       NOT NULL UNIQUE,
    previous_token_hash bytea,
    device_label        text        NOT NULL,
    ip_prefix           inet        NOT NULL,
    mfa_verified_at     timestamptz,
    created_at          timestamptz NOT NULL DEFAULT now(),
    last_used_at        timestamptz NOT NULL,
    expires_at          timestamptz NOT NULL,
    revoked_at          timestamptz
);

CREATE INDEX sessions_user_idx ON sessions (user_id, revoked_at);

CREATE TABLE totp_recovery_codes (
    id         uuid        PRIMARY KEY,
    user_id    text        NOT NULL REFERENCES users (id),
    code_hash  bytea       NOT NULL,
    salt       bytea       NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX totp_recovery_codes_user_idx ON totp_recovery_codes (user_id) WHERE used_at IS NULL;

CREATE TABLE identity_tombstones (
    id               uuid        PRIMARY KEY,
    identity_hmac    bytea       UNIQUE,
    phone_hmac       bytea,
    active_strikes   smallint    NOT NULL,
    was_under_review boolean     NOT NULL,
    expires_at       timestamptz NOT NULL
);

CREATE INDEX tombstones_phone_idx ON identity_tombstones (phone_hmac);

CREATE TABLE oidc_states (
    state_hash    bytea       PRIMARY KEY,
    provider      text        NOT NULL CHECK (provider IN ('telegram', 'google')),
    nonce         text        NOT NULL,
    code_verifier text        NOT NULL,
    return_to     text        NOT NULL,
    link_user_id  text        REFERENCES users (id),
    expires_at    timestamptz NOT NULL,
    used_at       timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX oidc_states_expires_idx ON oidc_states (expires_at) WHERE used_at IS NULL;

SELECT app_grant_read_write('users');
SELECT app_grant_read_write('identities');
SELECT app_grant_read_write('sessions');
SELECT app_grant_read_write('totp_recovery_codes');
SELECT app_grant_read_write('identity_tombstones');
SELECT app_grant_read_write('oidc_states');

ALTER TABLE users ENABLE ROW LEVEL SECURITY;
CREATE POLICY users_scope ON users FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND id = app_current_user_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND id = app_current_user_id())
    );

ALTER TABLE identities ENABLE ROW LEVEL SECURITY;
CREATE POLICY identities_scope ON identities FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    );

ALTER TABLE sessions ENABLE ROW LEVEL SECURITY;
CREATE POLICY sessions_scope ON sessions FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    );

ALTER TABLE totp_recovery_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY totp_recovery_codes_scope ON totp_recovery_codes FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    );

ALTER TABLE identity_tombstones ENABLE ROW LEVEL SECURITY;
CREATE POLICY identity_tombstones_admin ON identity_tombstones FOR ALL TO schedora_app
    USING (app_scope() = 'admin')
    WITH CHECK (app_scope() = 'admin');

-- Pre-auth SECURITY DEFINER lookups resolve target user IDs before opening
-- the customer-scoped transaction.
CREATE FUNCTION auth_lookup_identity(p_provider text, p_subject text)
    RETURNS text
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT user_id
    FROM identities
    WHERE provider = p_provider AND subject = p_subject
    LIMIT 1
$$;

CREATE FUNCTION auth_lookup_session_by_refresh_hash(p_hash bytea)
    RETURNS TABLE (session_id uuid, user_id text, matched_previous boolean)
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT id, user_id, COALESCE(previous_token_hash = p_hash, false) AS matched_previous
    FROM sessions
    WHERE refresh_token_hash = p_hash OR previous_token_hash = p_hash
    LIMIT 1
$$;

CREATE FUNCTION auth_lookup_tombstones(p_identity_hmac bytea, p_phone_hmac bytea, p_now timestamptz)
    RETURNS TABLE (id uuid, active_strikes smallint, was_under_review boolean, expires_at timestamptz)
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT id, active_strikes, was_under_review, expires_at
    FROM identity_tombstones
    WHERE expires_at > p_now
      AND (
          identity_hmac = p_identity_hmac
          OR (p_phone_hmac IS NOT NULL AND phone_hmac = p_phone_hmac)
      )
$$;

REVOKE ALL ON FUNCTION auth_lookup_identity(text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION auth_lookup_identity(text, text) TO schedora_app;

REVOKE ALL ON FUNCTION auth_lookup_session_by_refresh_hash(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION auth_lookup_session_by_refresh_hash(bytea) TO schedora_app;

REVOKE ALL ON FUNCTION auth_lookup_tombstones(bytea, bytea, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION auth_lookup_tombstones(bytea, bytea, timestamptz) TO schedora_app;

-- +goose Down
DROP FUNCTION IF EXISTS auth_lookup_tombstones(bytea, bytea, timestamptz);
DROP FUNCTION IF EXISTS auth_lookup_session_by_refresh_hash(bytea);
DROP FUNCTION IF EXISTS auth_lookup_identity(text, text);

DROP TABLE IF EXISTS oidc_states;
DROP TABLE IF EXISTS identity_tombstones;
DROP TABLE IF EXISTS totp_recovery_codes;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS identities;

ALTER TABLE platform_settings
    DROP CONSTRAINT IF EXISTS platform_settings_updated_by_fk;

DROP TABLE IF EXISTS users;
