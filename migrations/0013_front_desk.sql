-- +goose Up
-- Walk-in profiles, claim codes and staff calendar feeds (TSP §3.2, §4.3,
-- §4.13, §5.2, S07).

CREATE INDEX attendees_walkin_phone_idx ON attendee_profiles (provider_id, phone_e164) WHERE kind = 'walk_in';
CREATE INDEX attendees_phone_idx ON attendee_profiles (phone_e164) WHERE deleted_at IS NULL;

CREATE TABLE claim_codes (
    id                 uuid        PRIMARY KEY,
    attendee_id        text        NOT NULL REFERENCES attendee_profiles (id),
    provider_id        text        NOT NULL REFERENCES providers (id),
    code_hash          bytea       NOT NULL,
    salt               bytea       NOT NULL CHECK (octet_length(salt) = 16),
    created_by_user_id text        NOT NULL REFERENCES users (id),
    created_at         timestamptz NOT NULL DEFAULT now(),
    expires_at         timestamptz NOT NULL,
    used_at            timestamptz
);
CREATE INDEX claim_codes_active_idx ON claim_codes (expires_at) WHERE used_at IS NULL;
CREATE INDEX claim_codes_attendee_idx ON claim_codes (attendee_id);

-- A wrong code names no row, so misses are counted against the account that
-- typed them. Counting them against every live code would let one person lock
-- the codes of every business.
CREATE TABLE claim_misses (
    id         uuid        PRIMARY KEY,
    user_id    text        NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL
);
CREATE INDEX claim_misses_user_idx ON claim_misses (user_id, created_at);

SELECT app_grant_read_write('claim_codes');
SELECT app_grant_append_only('claim_misses');

ALTER TABLE claim_codes ENABLE ROW LEVEL SECURITY;
CREATE POLICY claim_codes_scope ON claim_codes FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    );

ALTER TABLE claim_misses ENABLE ROW LEVEL SECURITY;
CREATE POLICY claim_misses_read ON claim_misses FOR SELECT TO schedora_app
    USING (app_scope() = 'customer' AND user_id = app_current_user_id());
CREATE POLICY claim_misses_insert ON claim_misses FOR INSERT TO schedora_app
    WITH CHECK (app_scope() = 'customer' AND user_id = app_current_user_id());

-- +goose StatementBegin
-- Finds the live code a customer typed. Each row has its own salt, so every
-- live code is hashed; there are few, because a code lives for 10 minutes.
CREATE FUNCTION claim_code_lookup(p_code text, p_now timestamptz)
    RETURNS TABLE (claim_id uuid, attendee_id text, provider_id text)
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT c.id, c.attendee_id, c.provider_id
    FROM claim_codes c
    WHERE c.used_at IS NULL
      AND c.expires_at > p_now
      AND c.code_hash = sha256(c.salt || convert_to(p_code, 'UTF8'))
    LIMIT 2
$$;

-- Resolves a feed key before any scope is set.
CREATE FUNCTION staff_feed_lookup(p_staff_id text, p_key_hash bytea)
    RETURNS TABLE (staff_id text)
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT s.id
    FROM staff s
    JOIN providers p ON p.id = s.provider_id
    WHERE s.id = p_staff_id AND s.ics_key_hash = p_key_hash
      AND s.deleted_at IS NULL AND p.deleted_at IS NULL
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION claim_code_lookup(text, timestamptz) FROM PUBLIC;
REVOKE ALL ON FUNCTION staff_feed_lookup(text, bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION claim_code_lookup(text, timestamptz) TO schedora_app;
GRANT EXECUTE ON FUNCTION staff_feed_lookup(text, bytea) TO schedora_app;

-- The token scope of a feed reads one staff calendar and the names on it.
ALTER POLICY bookings_read ON bookings USING (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
    OR (app_scope() = 'token' AND staff_id = app_current_staff_id())
);
ALTER POLICY attendee_profiles_read ON attendee_profiles USING (
    app_scope() = 'admin'
    OR (
        app_scope() = 'customer'
        AND (owner_user_id = app_current_user_id() OR claimed_by_user_id = app_current_user_id())
    )
    OR (
        app_scope() = 'provider'
        AND (
            (provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
            OR EXISTS (SELECT 1 FROM bookings b WHERE b.attendee_id = attendee_profiles.id)
        )
    )
    OR (app_scope() = 'token' AND EXISTS (SELECT 1 FROM bookings b WHERE b.attendee_id = attendee_profiles.id))
);

-- +goose Down
ALTER POLICY attendee_profiles_read ON attendee_profiles USING (
    app_scope() = 'admin'
    OR (
        app_scope() = 'customer'
        AND (owner_user_id = app_current_user_id() OR claimed_by_user_id = app_current_user_id())
    )
    OR (
        app_scope() = 'provider'
        AND (
            (provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
            OR EXISTS (SELECT 1 FROM bookings b WHERE b.attendee_id = attendee_profiles.id)
        )
    )
);
ALTER POLICY bookings_read ON bookings USING (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
);
DROP FUNCTION IF EXISTS staff_feed_lookup(text, bytea);
DROP FUNCTION IF EXISTS claim_code_lookup(text, timestamptz);
DROP TABLE IF EXISTS claim_misses;
DROP TABLE IF EXISTS claim_codes;
DROP INDEX IF EXISTS attendees_phone_idx;
DROP INDEX IF EXISTS attendees_walkin_phone_idx;
