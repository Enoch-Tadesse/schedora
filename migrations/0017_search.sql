-- +goose Up
ALTER TABLE providers ADD COLUMN photo_attachment_id text REFERENCES attachments (id);
CREATE INDEX providers_photo_idx ON providers (photo_attachment_id) WHERE photo_attachment_id IS NOT NULL;

-- A photo is public once a business shows it (TSP §3.2 attachments). The
-- reader may be anyone, so row level security would hide the attachment.
-- +goose StatementBegin
CREATE FUNCTION provider_photo_lookup(p_attachment_id text)
    RETURNS TABLE (object_key text, content_type text)
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT a.object_key, a.content_type
    FROM attachments a
    WHERE a.id = p_attachment_id AND a.purpose = 'provider_photo' AND a.deleted_at IS NULL
      AND EXISTS (SELECT 1 FROM providers p WHERE p.photo_attachment_id = a.id AND p.deleted_at IS NULL)
$$;

-- Which businesses have no slot refresh waiting: searches ask for one when
-- they meet an outdated slot, and must not ask again and again.
CREATE FUNCTION providers_without_slot_refresh(p_provider_ids text[])
    RETURNS SETOF text
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT u.id
    FROM unnest(p_provider_ids) AS u (id)
    WHERE NOT EXISTS (
        SELECT 1 FROM outbox_events e
        WHERE e.status = 'pending' AND e.event_type = 'next_open_slots.refresh' AND e.aggregate_id = u.id
    )
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION provider_photo_lookup(text), providers_without_slot_refresh(text[]) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION provider_photo_lookup(text), providers_without_slot_refresh(text[]) TO schedora_app;

-- +goose Down
DROP FUNCTION IF EXISTS providers_without_slot_refresh(text[]);
DROP FUNCTION IF EXISTS provider_photo_lookup(text);
ALTER TABLE providers DROP COLUMN IF EXISTS photo_attachment_id;
