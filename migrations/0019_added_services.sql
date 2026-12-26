-- +goose Up
-- One visit may take several services, all with the same staff member. The
-- first stays in service_id; the snapshot holds the combined name, time and
-- price.
ALTER TABLE bookings
    ADD COLUMN added_service_ids text[] NOT NULL DEFAULT '{}'
    CONSTRAINT bookings_added_services_distinct CHECK (NOT service_id = ANY (added_service_ids));

-- +goose Down
ALTER TABLE bookings DROP COLUMN IF EXISTS added_service_ids;
