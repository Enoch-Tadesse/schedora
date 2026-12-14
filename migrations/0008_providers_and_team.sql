-- +goose Up
-- Providers, staff calendars, memberships and member invites (TSP §3.2, S04).
-- providers.photo_attachment_id arrives with attachments in S15.

-- A CHECK constraint cannot run a subquery, so zone validity goes through a
-- function. pg_timezone_names only changes with a PostgreSQL upgrade.
-- +goose StatementBegin
CREATE FUNCTION app_is_time_zone(tz text) RETURNS boolean
    LANGUAGE sql STABLE
    AS $$ SELECT EXISTS (SELECT 1 FROM pg_timezone_names WHERE name = tz) $$;
-- +goose StatementEnd

CREATE TABLE providers (
    id                               text          PRIMARY KEY CHECK (id LIKE 'prv\_%'),
    slug                             text          NOT NULL CHECK (slug ~ '^[a-z0-9-]{3,40}$'),
    name                             text          NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    category                         text          NOT NULL CHECK (category IN ('salon', 'barber', 'clinic', 'tutor', 'spa', 'other')),
    description                      text          CHECK (description IS NULL OR char_length(description) <= 1000),
    business_phone_e164              text          NOT NULL CHECK (business_phone_e164 ~ '^\+[1-9]\d{6,14}$'),
    location                         geography(Point, 4326) NOT NULL,
    landmark                         text          NOT NULL CHECK (char_length(landmark) BETWEEN 1 AND 200),
    sub_city                         text          NOT NULL CHECK (char_length(sub_city) BETWEEN 1 AND 80),
    woreda                           text          CHECK (woreda IS NULL OR char_length(woreda) BETWEEN 1 AND 40),
    region                           text          NOT NULL CHECK (char_length(region) BETWEEN 1 AND 80),
    time_zone                        text          NOT NULL DEFAULT 'Africa/Addis_Ababa' CHECK (app_is_time_zone(time_zone)),
    status                           text          NOT NULL DEFAULT 'applied' CHECK (status IN ('applied', 'verified', 'rejected', 'suspended')),
    booking_mode                     text          NOT NULL DEFAULT 'instant' CHECK (booking_mode IN ('instant', 'approval')),
    response_window_minutes          integer       NOT NULL DEFAULT 120 CHECK (response_window_minutes BETWEEN 15 AND 1440),
    approval_cutoff_minutes          integer       NOT NULL DEFAULT 60 CHECK (approval_cutoff_minutes BETWEEN 15 AND 720),
    deposit_window_minutes           integer       NOT NULL DEFAULT 120 CHECK (deposit_window_minutes BETWEEN 30 AND 1440),
    min_notice_minutes               integer       NOT NULL DEFAULT 120 CHECK (min_notice_minutes BETWEEN 0 AND 10080),
    max_advance_days                 integer       NOT NULL DEFAULT 60 CHECK (max_advance_days BETWEEN 1 AND 365),
    grace_minutes                    integer       NOT NULL DEFAULT 15 CHECK (grace_minutes BETWEEN 5 AND 60),
    max_future_bookings_per_customer integer       NOT NULL DEFAULT 2 CHECK (max_future_bookings_per_customer >= 1),
    require_verified_phone           boolean       NOT NULL DEFAULT false,
    closed_on_public_holidays        boolean       NOT NULL DEFAULT false,
    payment_instructions             text          CHECK (payment_instructions IS NULL OR char_length(payment_instructions) BETWEEN 1 AND 500),
    baseline_no_show_rate            numeric(5, 2) CHECK (baseline_no_show_rate IS NULL OR baseline_no_show_rate BETWEEN 0 AND 100),
    schedule_version                 bigint        NOT NULL DEFAULT 0,
    default_policy_version_id        text,
    reliability_score                numeric(5, 2) NOT NULL DEFAULT 100 CHECK (reliability_score BETWEEN 0 AND 100),
    review_count                     integer       NOT NULL DEFAULT 0 CHECK (review_count >= 0),
    rating_sum                       integer       NOT NULL DEFAULT 0 CHECK (rating_sum >= 0),
    suspended_at                     timestamptz,
    verified_at                      timestamptz,
    created_at                       timestamptz   NOT NULL DEFAULT now(),
    updated_at                       timestamptz   NOT NULL DEFAULT now(),
    deleted_at                       timestamptz,
    CONSTRAINT providers_slug_unique UNIQUE (slug)
);

CREATE INDEX providers_location_gix ON providers USING gist (location) WHERE status = 'verified';
CREATE INDEX providers_name_trgm ON providers USING gin (name gin_trgm_ops);
CREATE INDEX providers_category_idx ON providers (category, status);

CREATE TABLE staff (
    id               text        PRIMARY KEY CHECK (id LIKE 'stf\_%'),
    provider_id      text        NOT NULL REFERENCES providers (id),
    display_name     text        NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 80),
    schedule_version bigint      NOT NULL DEFAULT 0,
    ics_key_hash     bytea,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz,
    CONSTRAINT staff_provider_id_unique UNIQUE (provider_id, id)
);

CREATE TABLE memberships (
    id          text        PRIMARY KEY CHECK (id LIKE 'mbr\_%'),
    provider_id text        NOT NULL REFERENCES providers (id),
    user_id     text        NOT NULL REFERENCES users (id),
    role        text        NOT NULL CHECK (role IN ('owner', 'receptionist', 'staff')),
    staff_id    text,
    created_at  timestamptz NOT NULL DEFAULT now(),
    removed_at  timestamptz,
    CONSTRAINT memberships_staff_role_requires_staff CHECK (role <> 'staff' OR staff_id IS NOT NULL),
    CONSTRAINT memberships_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id)
);

CREATE UNIQUE INDEX memberships_provider_user_active ON memberships (provider_id, user_id) WHERE removed_at IS NULL;
CREATE INDEX memberships_user_idx ON memberships (user_id) WHERE removed_at IS NULL;

CREATE TABLE member_invites (
    id                 uuid        PRIMARY KEY,
    provider_id        text        NOT NULL REFERENCES providers (id),
    role               text        NOT NULL CHECK (role IN ('owner', 'receptionist', 'staff')),
    staff_id           text,
    token_hash         bytea       NOT NULL,
    created_by_user_id text        NOT NULL REFERENCES users (id),
    expires_at         timestamptz NOT NULL,
    accepted_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT member_invites_token_hash_unique UNIQUE (token_hash),
    CONSTRAINT member_invites_staff_role_requires_staff CHECK (role <> 'staff' OR staff_id IS NOT NULL),
    CONSTRAINT member_invites_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id)
);

CREATE INDEX member_invites_provider_idx ON member_invites (provider_id);

SELECT app_grant_read_write('providers');
SELECT app_grant_read_write('staff');
SELECT app_grant_read_write('memberships');
SELECT app_grant_read_write('member_invites');

-- RLS (TSP §6.1). The provider scope sees every row of app.provider_id; when
-- app.staff_id is set (staff role) tables with a staff column narrow to it.
-- Public and customer scopes see verified, non-deleted providers.
ALTER TABLE providers ENABLE ROW LEVEL SECURITY;
CREATE POLICY providers_read ON providers FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND id = app_current_provider_id())
        OR (app_scope() IN ('public', 'customer') AND status = 'verified' AND deleted_at IS NULL)
        OR (
            app_scope() = 'customer'
            AND EXISTS (
                SELECT 1 FROM memberships m
                WHERE m.provider_id = providers.id
                  AND m.user_id = app_current_user_id()
                  AND m.removed_at IS NULL
            )
        )
    );
CREATE POLICY providers_write ON providers FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND id = app_current_provider_id())
    );

ALTER TABLE staff ENABLE ROW LEVEL SECURITY;
CREATE POLICY staff_read ON staff FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR id = app_current_staff_id())
        )
        OR (
            app_scope() IN ('public', 'customer')
            AND deleted_at IS NULL
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY staff_write ON staff FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
CREATE POLICY memberships_read ON memberships FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR user_id = app_current_user_id())
        )
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    );
CREATE POLICY memberships_write ON memberships FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE member_invites ENABLE ROW LEVEL SECURITY;
CREATE POLICY member_invites_scope ON member_invites FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    );

-- Members' display names (PRV-26) are read in the provider scope: a user row
-- is visible to the businesses the user belongs or belonged to.
CREATE POLICY users_provider_members ON users FOR SELECT TO schedora_app
    USING (
        app_scope() = 'provider'
        AND EXISTS (
            SELECT 1 FROM memberships m
            WHERE m.user_id = users.id AND m.provider_id = app_current_provider_id()
        )
    );

-- Invite tokens resolve before any scope is set (TSP §6.1): the hash maps to
-- the invite and its provider, and nothing else.
CREATE FUNCTION member_invite_lookup(p_token_hash bytea)
    RETURNS TABLE (invite_id uuid, provider_id text)
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT id, provider_id
    FROM member_invites
    WHERE token_hash = p_token_hash
    LIMIT 1
$$;

REVOKE ALL ON FUNCTION member_invite_lookup(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION member_invite_lookup(bytea) TO schedora_app;

-- +goose Down
DROP FUNCTION IF EXISTS member_invite_lookup(bytea);
-- These policies read memberships, so they go before the table.
DROP POLICY IF EXISTS users_provider_members ON users;
DROP POLICY IF EXISTS providers_read ON providers;
DROP TABLE IF EXISTS member_invites;
DROP TABLE IF EXISTS memberships;
DROP TABLE IF EXISTS staff;
DROP TABLE IF EXISTS providers;
DROP FUNCTION IF EXISTS app_is_time_zone(text);
