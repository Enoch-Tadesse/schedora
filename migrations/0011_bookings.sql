-- +goose Up
-- Attendees, bookings and the rows written with them (TSP §3.2, §5.4, S06).
-- ledger_entries.claim_id arrives with payment_claims in S11 and
-- reminders.notification_id with notifications in S12.

CREATE TABLE attendee_profiles (
    id                 text        PRIMARY KEY CHECK (id LIKE 'att\_%'),
    kind               text        NOT NULL CHECK (kind IN ('self', 'dependent', 'walk_in')),
    display_name       text        NOT NULL CHECK (char_length(display_name) BETWEEN 1 AND 80),
    phone_e164         text        CHECK (phone_e164 IS NULL OR phone_e164 ~ '^\+[1-9]\d{6,14}$'),
    phone_verified     boolean     NOT NULL DEFAULT false,
    owner_user_id      text        REFERENCES users (id),
    provider_id        text        REFERENCES providers (id),
    claimed_by_user_id text        REFERENCES users (id),
    -- NULL for unclaimed walk-ins, which never conflict with each other.
    overlap_key        text        GENERATED ALWAYS AS (
        CASE WHEN kind IN ('self', 'dependent') OR claimed_by_user_id IS NOT NULL THEN id END
    ) STORED,
    relationship       text        CHECK (relationship IS NULL OR char_length(relationship) <= 40),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,
    CONSTRAINT attendee_profiles_self_has_owner CHECK (kind <> 'self' OR owner_user_id IS NOT NULL),
    CONSTRAINT attendee_profiles_walk_in_has_provider CHECK (kind <> 'walk_in' OR provider_id IS NOT NULL)
);

CREATE UNIQUE INDEX attendee_profiles_self_unique ON attendee_profiles (owner_user_id) WHERE kind = 'self';

CREATE TABLE bookings (
    id                   text        PRIMARY KEY CHECK (id LIKE 'bkg\_%'),
    provider_id          text        NOT NULL REFERENCES providers (id),
    staff_id             text        NOT NULL,
    service_id           text        NOT NULL,
    attendee_id          text        NOT NULL REFERENCES attendee_profiles (id),
    -- NULL for staff-created walk-ins.
    booking_account_id   text        REFERENCES users (id),
    created_by_user_id   text        NOT NULL REFERENCES users (id),
    created_by_role      text        NOT NULL CHECK (created_by_role IN ('customer', 'owner', 'receptionist')),
    status               text        NOT NULL CHECK (status IN (
        'pending', 'confirmed', 'completed', 'no_show', 'provider_no_show', 'declined', 'cancelled', 'expired'
    )),
    appointment_during   tstzrange   NOT NULL,
    staff_blocked_during tstzrange   NOT NULL,
    overlap_key          text,
    expires_at           timestamptz,
    version              integer     NOT NULL DEFAULT 1 CHECK (version >= 1),
    reschedule_count     smallint    NOT NULL DEFAULT 0 CHECK (reschedule_count >= 0),
    policy_version_id    text        NOT NULL,
    snapshot             jsonb       NOT NULL,
    operational          jsonb       NOT NULL,
    deposit_required     boolean     NOT NULL,
    payment_status       text        NOT NULL CHECK (payment_status IN (
        'not_required', 'awaiting', 'paid', 'waived', 'released', 'forfeited', 'refund_due', 'refunded', 'partly_refunded'
    )),
    override_reason      text        CHECK (override_reason IS NULL OR char_length(override_reason) BETWEEN 1 AND 300),
    free_cancel_until    timestamptz,
    penalty_applied_at   timestamptz,
    arrived_at           timestamptz,
    completed_at         timestamptz,
    status_reason        text        CHECK (status_reason IS NULL OR char_length(status_reason) <= 500),
    created_at           timestamptz NOT NULL,
    updated_at           timestamptz NOT NULL,
    CONSTRAINT bookings_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    CONSTRAINT bookings_service_fk FOREIGN KEY (provider_id, service_id) REFERENCES services (provider_id, id),
    CONSTRAINT bookings_policy_fk FOREIGN KEY (provider_id, policy_version_id) REFERENCES policy_versions (provider_id, id),
    CONSTRAINT bookings_appointment_bounded CHECK (
        NOT isempty(appointment_during)
        AND NOT lower_inf(appointment_during) AND NOT upper_inf(appointment_during)
        AND lower_inc(appointment_during) AND NOT upper_inc(appointment_during)
    ),
    CONSTRAINT bookings_staff_blocked_bounded CHECK (
        NOT isempty(staff_blocked_during)
        AND NOT lower_inf(staff_blocked_during) AND NOT upper_inf(staff_blocked_during)
        AND lower_inc(staff_blocked_during) AND NOT upper_inc(staff_blocked_during)
    ),
    CONSTRAINT bookings_blocked_contains_appointment CHECK (staff_blocked_during @> appointment_during),
    CONSTRAINT bookings_pending_has_expiry CHECK (status <> 'pending' OR expires_at IS NOT NULL),
    -- The two rules PostgreSQL decides: a staff member is never double-booked,
    -- and neither is a verified attendee.
    CONSTRAINT bookings_staff_no_overlap
        EXCLUDE USING gist (staff_id WITH =, staff_blocked_during WITH &&)
        WHERE (status IN ('pending', 'confirmed')),
    CONSTRAINT bookings_attendee_no_overlap
        EXCLUDE USING gist (overlap_key WITH =, appointment_during WITH &&)
        WHERE (status IN ('pending', 'confirmed'))
);

CREATE INDEX bookings_provider_time_idx ON bookings USING gist (provider_id, appointment_during);
CREATE INDEX bookings_account_status_idx ON bookings (booking_account_id, status);
CREATE INDEX bookings_attendee_idx ON bookings (attendee_id);
CREATE INDEX bookings_pending_expiry_idx ON bookings (expires_at) WHERE status = 'pending';
CREATE INDEX bookings_autocomplete_idx ON bookings (upper(appointment_during)) WHERE status = 'confirmed';

CREATE TABLE booking_history (
    id            text        PRIMARY KEY CHECK (id LIKE 'hst\_%'),
    booking_id    text        NOT NULL REFERENCES bookings (id),
    provider_id   text        NOT NULL REFERENCES providers (id),
    -- NULL for system jobs.
    actor_user_id text        REFERENCES users (id),
    actor_role    text        NOT NULL CHECK (actor_role IN (
        'customer', 'owner', 'receptionist', 'staff', 'admin', 'system', 'manage_link'
    )),
    action        text        NOT NULL,
    reason        text,
    before        jsonb,
    after         jsonb       NOT NULL,
    request_id    text,
    created_at    timestamptz NOT NULL
);

CREATE INDEX booking_history_booking_idx ON booking_history (booking_id, created_at);

CREATE TABLE manage_tokens (
    id          uuid        PRIMARY KEY,
    booking_id  text        NOT NULL REFERENCES bookings (id),
    token_hash  bytea       NOT NULL,
    issued_at   timestamptz NOT NULL,
    consumed_at timestamptz,
    expires_at  timestamptz NOT NULL,
    CONSTRAINT manage_tokens_hash_unique UNIQUE (token_hash)
);

CREATE UNIQUE INDEX manage_tokens_one_live ON manage_tokens (booking_id) WHERE consumed_at IS NULL;

CREATE TABLE reminders (
    id                text        PRIMARY KEY CHECK (id LIKE 'rmd\_%'),
    booking_id        text        NOT NULL REFERENCES bookings (id),
    appointment_start timestamptz NOT NULL,
    kind              text        NOT NULL CHECK (kind IN ('h24', 'h2')),
    send_at           timestamptz NOT NULL,
    status            text        NOT NULL CHECK (status IN (
        'scheduled', 'queued', 'delivered', 'undelivered', 'skipped', 'cancelled'
    )),
    queued_at         timestamptz,
    CONSTRAINT reminders_once UNIQUE (booking_id, appointment_start, kind)
);

CREATE INDEX reminders_due_idx ON reminders (send_at) WHERE status = 'scheduled';

CREATE TABLE strikes (
    id            text        PRIMARY KEY CHECK (id LIKE 'stk\_%'),
    user_id       text        NOT NULL REFERENCES users (id),
    -- NULL only for a strike carried over from a deleted account (TSP §5.1):
    -- the tombstone keeps a count, not the bookings.
    booking_id    text        REFERENCES bookings (id),
    carried_over  boolean     NOT NULL DEFAULT false,
    status        text        NOT NULL CHECK (status IN ('pending', 'active', 'voided', 'expired')),
    activates_at  timestamptz NOT NULL,
    expires_at    timestamptz NOT NULL,
    voided_reason text,
    created_at    timestamptz NOT NULL,
    updated_at    timestamptz NOT NULL,
    CONSTRAINT strikes_booking_unique UNIQUE (booking_id),
    CONSTRAINT strikes_booking_unless_carried_over CHECK (carried_over = (booking_id IS NULL))
);

CREATE INDEX strikes_user_active_idx ON strikes (user_id) WHERE status = 'active';

CREATE TABLE ledger_entries (
    id                   text        PRIMARY KEY CHECK (id LIKE 'led\_%'),
    provider_id          text        NOT NULL REFERENCES providers (id),
    booking_id           text        NOT NULL REFERENCES bookings (id),
    entry_type           text        NOT NULL CHECK (entry_type IN (
        'owed', 'paid', 'waived', 'released', 'forfeited', 'refund_due', 'refunded'
    )),
    amount_minor         bigint      NOT NULL CHECK (amount_minor > 0),
    currency             char(3)     NOT NULL,
    payment_channel      text        CHECK (payment_channel IS NULL OR payment_channel IN ('telebirr', 'cbe_birr', 'bank_transfer', 'cash')),
    external_reference   text        CHECK (external_reference IS NULL OR char_length(external_reference) BETWEEN 1 AND 64),
    source               text        NOT NULL DEFAULT 'manual' CHECK (source IN ('manual')),
    confirmed_by_user_id text        REFERENCES users (id),
    created_at           timestamptz NOT NULL,
    CONSTRAINT ledger_money_moved_has_channel CHECK (entry_type NOT IN ('paid', 'refunded') OR payment_channel IS NOT NULL)
);

CREATE UNIQUE INDEX ledger_paid_reference_once
    ON ledger_entries (provider_id, payment_channel, external_reference)
    WHERE entry_type = 'paid' AND external_reference IS NOT NULL;
CREATE UNIQUE INDEX ledger_entry_once
    ON ledger_entries (booking_id, entry_type, external_reference)
    WHERE entry_type <> 'paid' AND external_reference IS NOT NULL;
CREATE INDEX ledger_booking_idx ON ledger_entries (booking_id);
CREATE INDEX ledger_refund_due_idx ON ledger_entries (provider_id, created_at) WHERE entry_type = 'refund_due';

SELECT app_grant_read_write('attendee_profiles');
SELECT app_grant_read_write('bookings');
SELECT app_grant_append_only('booking_history');
SELECT app_grant_read_write('manage_tokens');
SELECT app_grant_read_write('reminders');
SELECT app_grant_read_write('strikes');
SELECT app_grant_append_only('ledger_entries');
-- No role deletes bookings (TSP §3.2).
REVOKE DELETE ON bookings FROM schedora_app, schedora_worker;

-- RLS (TSP §6.1). bookings is the root: history, tokens, reminders and ledger
-- rows are visible exactly when their booking is.
ALTER TABLE bookings ENABLE ROW LEVEL SECURITY;
CREATE POLICY bookings_read ON bookings FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
        )
    );
CREATE POLICY bookings_insert ON bookings FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND app_current_staff_id() IS NULL
        )
    );
CREATE POLICY bookings_update ON bookings FOR UPDATE TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
        )
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
        )
    );

ALTER TABLE attendee_profiles ENABLE ROW LEVEL SECURITY;
CREATE POLICY attendee_profiles_read ON attendee_profiles FOR SELECT TO schedora_app
    USING (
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
CREATE POLICY attendee_profiles_write ON attendee_profiles FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND owner_user_id = app_current_user_id())
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND owner_user_id = app_current_user_id())
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND app_current_staff_id() IS NULL)
    );

ALTER TABLE booking_history ENABLE ROW LEVEL SECURITY;
CREATE POLICY booking_history_read ON booking_history FOR SELECT TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = booking_history.booking_id));
CREATE POLICY booking_history_insert ON booking_history FOR INSERT TO schedora_app
    WITH CHECK (EXISTS (SELECT 1 FROM bookings b WHERE b.id = booking_history.booking_id AND b.provider_id = booking_history.provider_id));

ALTER TABLE manage_tokens ENABLE ROW LEVEL SECURITY;
CREATE POLICY manage_tokens_scope ON manage_tokens FOR ALL TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = manage_tokens.booking_id))
    WITH CHECK (EXISTS (SELECT 1 FROM bookings b WHERE b.id = manage_tokens.booking_id));

ALTER TABLE reminders ENABLE ROW LEVEL SECURITY;
CREATE POLICY reminders_scope ON reminders FOR ALL TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = reminders.booking_id))
    WITH CHECK (EXISTS (SELECT 1 FROM bookings b WHERE b.id = reminders.booking_id));

ALTER TABLE ledger_entries ENABLE ROW LEVEL SECURITY;
CREATE POLICY ledger_entries_read ON ledger_entries FOR SELECT TO schedora_app
    USING (EXISTS (SELECT 1 FROM bookings b WHERE b.id = ledger_entries.booking_id));
CREATE POLICY ledger_entries_insert ON ledger_entries FOR INSERT TO schedora_app
    WITH CHECK (EXISTS (SELECT 1 FROM bookings b WHERE b.id = ledger_entries.booking_id AND b.provider_id = ledger_entries.provider_id));

-- A customer reads their own strikes. The only strikes written in the customer
-- scope are those carried over at first sign-in.
ALTER TABLE strikes ENABLE ROW LEVEL SECURITY;
CREATE POLICY strikes_read ON strikes FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id())
    );
CREATE POLICY strikes_insert ON strikes FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'customer' AND user_id = app_current_user_id() AND carried_over)
    );
CREATE POLICY strikes_update ON strikes FOR UPDATE TO schedora_app
    USING (app_scope() = 'admin')
    WITH CHECK (app_scope() = 'admin');

-- Suspended providers keep a public page (TSP §4.4), and a customer always
-- reads the providers of their own bookings.
DROP POLICY providers_read ON providers;
CREATE POLICY providers_read ON providers FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND id = app_current_provider_id())
        OR (app_scope() IN ('public', 'customer') AND status IN ('verified', 'suspended') AND deleted_at IS NULL)
        OR (
            app_scope() = 'customer'
            AND EXISTS (
                SELECT 1 FROM memberships m
                WHERE m.provider_id = providers.id
                  AND m.user_id = app_current_user_id()
                  AND m.removed_at IS NULL
            )
        )
        OR (
            app_scope() = 'customer'
            AND EXISTS (
                SELECT 1 FROM bookings b
                WHERE b.provider_id = providers.id
                  AND b.booking_account_id = app_current_user_id()
            )
        )
    );

-- The page of a suspended provider still lists its services and staff. Nothing
-- there is bookable: availability and booking check the status themselves.
ALTER POLICY staff_read ON staff USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND (app_current_staff_id() IS NULL OR id = app_current_staff_id()))
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff.provider_id AND p.status IN ('verified', 'suspended') AND p.deleted_at IS NULL)
    )
);
ALTER POLICY services_read ON services USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = services.provider_id AND p.status IN ('verified', 'suspended') AND p.deleted_at IS NULL)
    )
);
ALTER POLICY service_options_read ON service_options USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = service_options.provider_id AND p.status IN ('verified', 'suspended') AND p.deleted_at IS NULL)
    )
);
ALTER POLICY policy_versions_read ON policy_versions USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer')
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = policy_versions.provider_id AND p.status IN ('verified', 'suspended') AND p.deleted_at IS NULL)
    )
);
ALTER POLICY staff_services_read ON staff_services USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id()))
    OR (
        app_scope() IN ('public', 'customer')
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff_services.provider_id AND p.status IN ('verified', 'suspended') AND p.deleted_at IS NULL)
    )
);

-- The one way public and customer scopes read other people's bookings: bare
-- time ranges, no IDs (TSP §6.1). Pending bookings past expires_at are free.
CREATE FUNCTION availability_booking_ranges(
    p_provider_id text, p_staff_ids text[], p_start timestamptz, p_end timestamptz, p_now timestamptz
)
    RETURNS TABLE (staff_id text, start_at timestamptz, end_at timestamptz)
    LANGUAGE sql
    STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT b.staff_id, lower(b.staff_blocked_during), upper(b.staff_blocked_during)
    FROM bookings b
    WHERE b.provider_id = p_provider_id
      AND b.staff_id = ANY(p_staff_ids)
      AND b.status IN ('pending', 'confirmed')
      AND (b.status <> 'pending' OR b.expires_at > p_now)
      AND b.staff_blocked_during && tstzrange(p_start, p_end)
    ORDER BY b.staff_id, lower(b.staff_blocked_during)
$$;

REVOKE ALL ON FUNCTION availability_booking_ranges(text, text[], timestamptz, timestamptz, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION availability_booking_ranges(text, text[], timestamptz, timestamptz, timestamptz)
    TO schedora_app, schedora_worker;

-- Self profiles of accounts created before this table (S06-T02). The subquery
-- refers to u.id so that it runs, and draws a new ID, for every row.
INSERT INTO attendee_profiles (id, kind, display_name, phone_e164, phone_verified, owner_user_id, created_at, updated_at)
SELECT
    'att_' || (
        SELECT string_agg(substr('0123456789abcdefghjkmnpqrstvwxyz', 1 + floor(random() * 32)::integer, 1), '')
        FROM generate_series(1, 20)
        WHERE u.id IS NOT NULL
    ),
    'self', u.display_name, u.phone_e164, u.phone_verified, u.id, now(), now()
FROM users u
WHERE u.deleted_at IS NULL;

-- +goose Down
DROP FUNCTION IF EXISTS availability_booking_ranges(text, text[], timestamptz, timestamptz, timestamptz);

DROP POLICY IF EXISTS providers_read ON providers;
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

ALTER POLICY staff_read ON staff USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND (app_current_staff_id() IS NULL OR id = app_current_staff_id()))
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
    )
);
ALTER POLICY services_read ON services USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = services.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
    )
);
ALTER POLICY service_options_read ON service_options USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer') AND deleted_at IS NULL
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = service_options.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
    )
);
ALTER POLICY policy_versions_read ON policy_versions USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    OR (
        app_scope() IN ('public', 'customer')
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = policy_versions.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
    )
);
ALTER POLICY staff_services_read ON staff_services USING (
    app_scope() = 'admin'
    OR (app_scope() = 'provider' AND provider_id = app_current_provider_id() AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id()))
    OR (
        app_scope() IN ('public', 'customer')
        AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff_services.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
    )
);

DROP TABLE IF EXISTS ledger_entries;
DROP TABLE IF EXISTS strikes;
DROP TABLE IF EXISTS reminders;
DROP TABLE IF EXISTS manage_tokens;
DROP TABLE IF EXISTS booking_history;
-- attendee_profiles_read reads bookings, so it goes before the table.
DROP POLICY IF EXISTS attendee_profiles_read ON attendee_profiles;
DROP TABLE IF EXISTS bookings;
DROP TABLE IF EXISTS attendee_profiles;
