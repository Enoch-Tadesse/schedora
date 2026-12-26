-- +goose Up
-- New businesses open in New York and price in US dollars. Existing rows keep
-- their own zone and currency.
ALTER TABLE providers ALTER COLUMN time_zone SET DEFAULT 'America/New_York';
ALTER TABLE services ALTER COLUMN currency SET DEFAULT 'USD';

-- +goose Down
ALTER TABLE services ALTER COLUMN currency SET DEFAULT 'ETB';
ALTER TABLE providers ALTER COLUMN time_zone SET DEFAULT 'Africa/Addis_Ababa';
