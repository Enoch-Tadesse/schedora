-- +goose Up
-- updated_by_user_id is NULL for system defaults; the FK to users is added with users (S02).
CREATE TABLE platform_settings (
    key                text        PRIMARY KEY,
    value              jsonb       NOT NULL,
    updated_by_user_id text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);

INSERT INTO platform_settings (key, value) VALUES
    ('max_cancellation_cutoff_hours', '72'),
    ('max_deposit_percent_bp', '5000'),
    ('max_reschedule_limit', '5'),
    ('max_pending_per_customer', '3'),
    ('max_future_per_provider', '2'),
    ('max_bookings_per_day', '4'),
    ('strike_deposit_threshold', '3'),
    ('strike_block_threshold', '5'),
    ('strike_lifetime_days', '365'),
    ('quiet_hours_start', '"21:00"'),
    ('quiet_hours_end', '"07:00"'),
    ('max_incident_hours', '72'),
    ('min_supported_app_version', '"1.0.0"'),
    ('max_service_minutes', '480');

REVOKE ALL ON platform_settings FROM schedora_app, schedora_worker;
GRANT SELECT, UPDATE ON platform_settings TO schedora_app;
GRANT SELECT ON platform_settings TO schedora_worker;

-- +goose Down
DROP TABLE IF EXISTS platform_settings;
