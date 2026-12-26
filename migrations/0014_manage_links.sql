-- +goose Up
-- Manage links (TSP §4.7, §6.1, S09): the token scope reads and changes the
-- one booking its token belongs to.

-- +goose StatementBegin
-- Resolves a token before any scope is set. Used and expired tokens resolve
-- too: their holder is told that the link has expired.
CREATE FUNCTION manage_token_lookup(p_token_hash bytea)
    RETURNS TABLE (token_id uuid, booking_id text, provider_id text, booking_account_id text)
    LANGUAGE sql STABLE
    SECURITY DEFINER
    SET search_path = public, pg_temp
AS $$
    SELECT t.id, b.id, b.provider_id, b.booking_account_id
    FROM manage_tokens t
    JOIN bookings b ON b.id = t.booking_id
    WHERE t.token_hash = p_token_hash
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION manage_token_lookup(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION manage_token_lookup(bytea) TO schedora_app;

ALTER POLICY bookings_read ON bookings USING (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
    OR (app_scope() = 'token' AND (staff_id = app_current_staff_id() OR id = app_current_booking_id()))
);
ALTER POLICY bookings_update ON bookings USING (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
    OR (app_scope() = 'token' AND id = app_current_booking_id())
) WITH CHECK (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
    OR (app_scope() = 'token' AND id = app_current_booking_id())
);

-- +goose Down
ALTER POLICY bookings_update ON bookings USING (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
    )
) WITH CHECK (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND booking_account_id = app_current_user_id())
    OR (
        app_scope() = 'provider'
        AND provider_id = app_current_provider_id()
        AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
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
    OR (app_scope() = 'token' AND staff_id = app_current_staff_id())
);
DROP FUNCTION IF EXISTS manage_token_lookup(bytea);
