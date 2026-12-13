-- +goose Up
-- Roles are cluster-wide, so creation tolerates roles made by another database
-- (each test database runs this migration, sometimes in parallel).
-- +goose StatementBegin
DO $$
DECLARE
    role_spec text[];
BEGIN
    FOREACH role_spec SLICE 1 IN ARRAY ARRAY[
        ARRAY['schedora_app', 'NOLOGIN'],
        ARRAY['schedora_worker', 'NOLOGIN BYPASSRLS'],
        ARRAY['schedora_migrator', 'NOLOGIN']
    ] LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = role_spec[1]) THEN
            BEGIN
                EXECUTE format('CREATE ROLE %I %s', role_spec[1], role_spec[2]);
            EXCEPTION WHEN duplicate_object OR unique_violation THEN
                NULL;
            END;
        END IF;
    END LOOP;
END
$$;
-- +goose StatementEnd

GRANT USAGE ON SCHEMA public TO schedora_app, schedora_worker;
GRANT USAGE, CREATE ON SCHEMA public TO schedora_migrator;

-- RLS helpers: read the SET LOCAL scope variables, NULL when unset.
CREATE FUNCTION app_scope() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT nullif(current_setting('app.scope', true), '') $$;

CREATE FUNCTION app_current_user_id() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT nullif(current_setting('app.user_id', true), '') $$;

CREATE FUNCTION app_current_provider_id() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT nullif(current_setting('app.provider_id', true), '') $$;

CREATE FUNCTION app_current_staff_id() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT nullif(current_setting('app.staff_id', true), '') $$;

CREATE FUNCTION app_current_booking_id() RETURNS text
    LANGUAGE sql STABLE
    AS $$ SELECT nullif(current_setting('app.booking_id', true), '') $$;

-- Append-only tables (booking_history, ledger_entries, policy_versions, audit_log):
-- application and worker roles may only INSERT and SELECT.
-- +goose StatementBegin
CREATE FUNCTION app_grant_append_only(tbl regclass) RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
    EXECUTE format('REVOKE ALL ON %s FROM schedora_app, schedora_worker', tbl);
    EXECUTE format('GRANT SELECT, INSERT ON %s TO schedora_app, schedora_worker', tbl);
END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION app_grant_read_write(tbl regclass) RETURNS void
    LANGUAGE plpgsql
    AS $$
BEGIN
    EXECUTE format('REVOKE ALL ON %s FROM schedora_app, schedora_worker', tbl);
    EXECUTE format('GRANT SELECT, INSERT, UPDATE, DELETE ON %s TO schedora_app, schedora_worker', tbl);
END
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION IF EXISTS app_grant_read_write(regclass);
DROP FUNCTION IF EXISTS app_grant_append_only(regclass);
DROP FUNCTION IF EXISTS app_current_booking_id();
DROP FUNCTION IF EXISTS app_current_staff_id();
DROP FUNCTION IF EXISTS app_current_provider_id();
DROP FUNCTION IF EXISTS app_current_user_id();
DROP FUNCTION IF EXISTS app_scope();

REVOKE ALL ON SCHEMA public FROM schedora_app, schedora_worker, schedora_migrator;

-- Roles may still hold privileges in other databases of the cluster; keep them then.
-- +goose StatementBegin
DO $$
DECLARE
    role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['schedora_app', 'schedora_worker', 'schedora_migrator'] LOOP
        BEGIN
            EXECUTE format('DROP ROLE IF EXISTS %I', role_name);
        EXCEPTION WHEN dependent_objects_still_exist THEN
            RAISE NOTICE 'role % still used in another database, kept', role_name;
        END;
    END LOOP;
END
$$;
-- +goose StatementEnd
