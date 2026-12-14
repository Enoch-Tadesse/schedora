-- +goose Up
-- Services, options, staff eligibility and policy versions (TSP §3.2, S04).

CREATE TABLE policy_versions (
    id                        text        PRIMARY KEY CHECK (id LIKE 'pol\_%'),
    provider_id               text        NOT NULL REFERENCES providers (id),
    cancellation_cutoff_hours integer     NOT NULL CHECK (cancellation_cutoff_hours BETWEEN 0 AND 720),
    late_cancel_consequence   text        NOT NULL CHECK (late_cancel_consequence IN ('none', 'deposit_forfeited', 'strike')),
    reschedule_limit          smallint    NOT NULL DEFAULT 2 CHECK (reschedule_limit BETWEEN 0 AND 50),
    deposit_type              text        NOT NULL CHECK (deposit_type IN ('none', 'fixed', 'percent')),
    deposit_value             bigint      NOT NULL CHECK (deposit_value >= 0),
    created_by_user_id        text        NOT NULL REFERENCES users (id),
    created_at                timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT policy_versions_provider_id_unique UNIQUE (provider_id, id),
    CONSTRAINT policy_versions_none_has_no_value CHECK (deposit_type <> 'none' OR deposit_value = 0),
    CONSTRAINT policy_versions_deposit_has_value CHECK (deposit_type = 'none' OR deposit_value > 0),
    CONSTRAINT policy_versions_percent_at_most_whole CHECK (deposit_type <> 'percent' OR deposit_value <= 10000)
);

CREATE INDEX policy_versions_provider_idx ON policy_versions (provider_id, created_at DESC, id DESC);

ALTER TABLE providers
    ADD CONSTRAINT providers_default_policy_fk
    FOREIGN KEY (id, default_policy_version_id) REFERENCES policy_versions (provider_id, id);

CREATE TABLE services (
    id                    text        PRIMARY KEY CHECK (id LIKE 'svc\_%'),
    provider_id           text        NOT NULL REFERENCES providers (id),
    name                  text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    description           text        CHECK (description IS NULL OR char_length(description) <= 500),
    arrival_notes         text        CHECK (arrival_notes IS NULL OR char_length(arrival_notes) <= 300),
    duration_minutes      integer     NOT NULL CHECK (duration_minutes BETWEEN 1 AND 480),
    buffer_before_minutes integer     NOT NULL DEFAULT 0 CHECK (buffer_before_minutes BETWEEN 0 AND 120),
    buffer_after_minutes  integer     NOT NULL DEFAULT 0 CHECK (buffer_after_minutes BETWEEN 0 AND 120),
    price_minor           bigint      NOT NULL CHECK (price_minor >= 0),
    currency              char(3)     NOT NULL DEFAULT 'ETB',
    sensitive             boolean     NOT NULL DEFAULT false,
    policy_version_id     text,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    deleted_at            timestamptz,
    CONSTRAINT services_provider_id_unique UNIQUE (provider_id, id),
    CONSTRAINT services_policy_fk FOREIGN KEY (provider_id, policy_version_id) REFERENCES policy_versions (provider_id, id)
);

CREATE INDEX services_provider_idx ON services (provider_id, created_at, id);
CREATE INDEX services_name_trgm ON services USING gin (name gin_trgm_ops) WHERE deleted_at IS NULL;

CREATE TABLE service_options (
    id                text        PRIMARY KEY CHECK (id LIKE 'opt\_%'),
    provider_id       text        NOT NULL REFERENCES providers (id),
    service_id        text        NOT NULL,
    name              text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    extra_minutes     integer     NOT NULL CHECK (extra_minutes BETWEEN 0 AND 240),
    extra_price_minor bigint      NOT NULL CHECK (extra_price_minor >= 0),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    deleted_at        timestamptz,
    CONSTRAINT service_options_service_fk FOREIGN KEY (provider_id, service_id) REFERENCES services (provider_id, id)
);

CREATE INDEX service_options_service_idx ON service_options (service_id, created_at, id);

CREATE TABLE staff_services (
    id          uuid        PRIMARY KEY,
    provider_id text        NOT NULL REFERENCES providers (id),
    staff_id    text        NOT NULL,
    service_id  text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT staff_services_staff_service_unique UNIQUE (staff_id, service_id),
    CONSTRAINT staff_services_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    CONSTRAINT staff_services_service_fk FOREIGN KEY (provider_id, service_id) REFERENCES services (provider_id, id)
);

CREATE INDEX staff_services_service_idx ON staff_services (service_id);

-- Policy versions are immutable: INSERT and SELECT only.
SELECT app_grant_append_only('policy_versions');
SELECT app_grant_read_write('services');
SELECT app_grant_read_write('service_options');
SELECT app_grant_read_write('staff_services');

-- RLS (TSP §6.1): provider scope sees its own rows; public and customer scopes
-- see non-deleted rows of verified providers.
ALTER TABLE policy_versions ENABLE ROW LEVEL SECURITY;
CREATE POLICY policy_versions_read ON policy_versions FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
        OR (
            app_scope() IN ('public', 'customer')
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = policy_versions.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY policy_versions_insert ON policy_versions FOR INSERT TO schedora_app
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE services ENABLE ROW LEVEL SECURITY;
CREATE POLICY services_read ON services FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
        OR (
            app_scope() IN ('public', 'customer')
            AND deleted_at IS NULL
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = services.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY services_write ON services FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE service_options ENABLE ROW LEVEL SECURITY;
CREATE POLICY service_options_read ON service_options FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
        OR (
            app_scope() IN ('public', 'customer')
            AND deleted_at IS NULL
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = service_options.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY service_options_write ON service_options FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE staff_services ENABLE ROW LEVEL SECURITY;
CREATE POLICY staff_services_read ON staff_services FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
        )
        OR (
            app_scope() IN ('public', 'customer')
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = staff_services.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY staff_services_write ON staff_services FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

-- +goose Down
DROP TABLE IF EXISTS staff_services;
DROP TABLE IF EXISTS service_options;
DROP TABLE IF EXISTS services;
ALTER TABLE providers DROP CONSTRAINT IF EXISTS providers_default_policy_fk;
DROP TABLE IF EXISTS policy_versions;
