-- name: SearchProviders :many
-- Verified businesses around a point with at least one bookable service that
-- matches the filters (TSP §5.11). Slots inside the minimum notice are stale
-- and read as none. The order is distance band, earliest slot, reliability,
-- rating and ID; order_* repeat it as ascending keys for the cursor.
WITH near AS (
    SELECT
        p.id, p.slug, p.name, p.category, p.time_zone, p.photo_attachment_id, p.review_count, p.rating_sum,
        p.reliability_score, p.default_policy_version_id, p.min_notice_minutes,
        COALESCE(p.payment_instructions, '') <> '' AS takes_deposits,
        CAST(@now AS timestamptz) + p.min_notice_minutes * interval '1 minute' AS bookable_from,
        CASE WHEN p.review_count > 0 THEN p.rating_sum::float8 / p.review_count ELSE 0 END AS rating,
        ST_Y(p.location::geometry)::float8 AS lat, ST_X(p.location::geometry)::float8 AS lng,
        ST_Distance(p.location, ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography) AS distance_m
    FROM providers p
    WHERE p.status = 'verified' AND p.deleted_at IS NULL
      AND ST_DWithin(p.location, ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography, @radius_m::float8)
      AND (sqlc.narg('category')::text IS NULL OR p.category = sqlc.narg('category')::text)
      AND (sqlc.narg('name')::text IS NULL OR p.name % sqlc.narg('name')::text OR p.name ILIKE sqlc.narg('name_pattern')::text)
), rated AS (
    SELECT * FROM near WHERE rating >= @rating_min::float8
), ordered AS (
    SELECT
        r.id, r.slug, r.name, r.category, r.time_zone, r.photo_attachment_id, r.review_count, r.rating, r.lat, r.lng, r.distance_m, r.reliability_score, r.min_notice_minutes,
        c.price_minor, c.currency, c.slot_start, c.slot_service_id, c.slot_staff_id, c.stale_service_ids,
        CASE WHEN r.distance_m <= 2000 THEN 0 WHEN r.distance_m <= 5000 THEN 1 ELSE 2 END AS order_band,
        COALESCE((extract(epoch FROM c.slot_start))::bigint, 9223372036854775807) AS order_slot,
        -r.reliability_score::float8 AS order_reliability,
        -r.rating AS order_rating
    FROM rated r
    -- Once per business: a join of the two lists has no usable row estimate
    -- and can end up reading every service again for every business.
    CROSS JOIN LATERAL (
        SELECT
            (array_agg(m.price_minor ORDER BY m.price_minor, m.service_id))[1] AS price_minor,
            (array_agg(m.currency ORDER BY m.price_minor, m.service_id))[1] AS currency,
            min(m.slot_start) AS slot_start,
            (array_agg(m.service_id ORDER BY m.slot_start, m.service_id))[1] AS slot_service_id,
            (array_agg(m.staff_id ORDER BY m.slot_start, m.service_id))[1] AS slot_staff_id,
            COALESCE(array_agg(m.service_id ORDER BY m.service_id) FILTER (WHERE m.stale), '{}') AS stale_service_ids
        FROM (
            SELECT
                s.id AS service_id, s.price_minor, s.currency,
                CASE WHEN n.slot_start >= r.bookable_from THEN n.slot_start END AS slot_start,
                CASE WHEN n.slot_start >= r.bookable_from THEN n.staff_id END AS staff_id,
                n.service_id IS NULL OR COALESCE(n.slot_start < r.bookable_from, false) AS stale
            FROM services s
            JOIN policy_versions pol ON pol.provider_id = r.id AND pol.id = COALESCE(s.policy_version_id, r.default_policy_version_id)
            LEFT JOIN next_open_slots n ON n.provider_id = r.id AND n.service_id = s.id
            WHERE s.provider_id = r.id AND s.deleted_at IS NULL
              AND (pol.deposit_type = 'none' OR r.takes_deposits)
              AND (sqlc.narg('price_max')::bigint IS NULL OR s.price_minor <= sqlc.narg('price_max')::bigint)
              AND (sqlc.narg('service')::text IS NULL OR s.name % sqlc.narg('service')::text OR s.name ILIKE sqlc.narg('service_pattern')::text)
              AND EXISTS (
                  SELECT 1 FROM staff_services ss
                  JOIN staff st ON st.id = ss.staff_id AND st.deleted_at IS NULL
                  WHERE ss.provider_id = r.id AND ss.service_id = s.id
              )
        ) m
        HAVING count(*) > 0
    ) c
)
SELECT
    id, slug, name, category, time_zone, photo_attachment_id, review_count,
    lat::float8 AS lat, lng::float8 AS lng,
    rating::float8 AS rating, distance_m::float8 AS distance_m, reliability_score::float8 AS reliability_score,
    min_notice_minutes, price_minor::bigint AS price_minor, currency::text AS currency,
    slot_start::timestamptz AS slot_start, slot_service_id::text AS slot_service_id, COALESCE(slot_staff_id, '')::text AS slot_staff_id,
    stale_service_ids::text[] AS stale_service_ids,
    order_band::int AS order_band, order_slot::bigint AS order_slot,
    order_reliability::float8 AS order_reliability, order_rating::float8 AS order_rating
FROM ordered
WHERE NOT @has_cursor::boolean
   OR (order_band, order_slot, order_reliability, order_rating, id)
      > (@after_band::int, @after_slot::bigint, @after_reliability::float8, @after_rating::float8, @after_id::text)
ORDER BY order_band, order_slot, order_reliability, order_rating, id
LIMIT @row_limit;

-- name: ListProvidersWithoutSlotRefresh :many
SELECT f.id::text AS id FROM providers_without_slot_refresh(@provider_ids::text[]) AS f (id);

-- name: ListOutdatedReliability :many
-- Businesses whose stored score differs from their events of the last 90 days.
SELECT p.id
FROM providers p
LEFT JOIN (
    SELECT v.provider_id, sum(v.weight) AS points
    FROM reliability_events v
    WHERE v.voided_at IS NULL AND v.created_at > @since
    GROUP BY v.provider_id
) e ON e.provider_id = p.id
WHERE p.deleted_at IS NULL AND p.reliability_score <> GREATEST(0, 100 - COALESCE(e.points, 0))
ORDER BY p.id;

-- name: RecomputeReliability :exec
UPDATE providers p
SET reliability_score = GREATEST(0, 100 - COALESCE((
    SELECT sum(e.weight) FROM reliability_events e
    WHERE e.provider_id = p.id AND e.voided_at IS NULL AND e.created_at > @since
), 0))
WHERE p.id = @provider_id;

-- name: LookupProviderPhoto :one
SELECT object_key::text AS object_key, content_type::text AS content_type
FROM provider_photo_lookup(@id::text);

-- name: IsOwnPhoto :one
SELECT EXISTS (
    SELECT 1 FROM attachments
    WHERE id = @id AND owner_user_id = @user_id AND purpose = 'provider_photo' AND content_type <> 'application/pdf' AND deleted_at IS NULL
);

-- name: SetProviderPhoto :exec
UPDATE providers SET photo_attachment_id = sqlc.narg('photo_attachment_id'), updated_at = @now WHERE id = @provider_id;
