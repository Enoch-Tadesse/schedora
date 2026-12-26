-- +goose Up
-- A customer who cancels late receives a pending strike in the same
-- transaction (TSP §5.5, S08-T04). The customer scope may write only that: for
-- their own booking, already cancelled with a penalty.
ALTER POLICY strikes_insert ON strikes WITH CHECK (
    app_scope() = 'admin'
    OR (
        app_scope() = 'customer'
        AND user_id = app_current_user_id()
        AND (
            carried_over
            OR (
                status = 'pending'
                AND EXISTS (
                    SELECT 1 FROM bookings b
                    WHERE b.id = strikes.booking_id
                      AND b.booking_account_id = app_current_user_id()
                      AND b.status = 'cancelled'
                      AND b.penalty_applied_at IS NOT NULL
                )
            )
        )
    )
);

-- +goose Down
ALTER POLICY strikes_insert ON strikes WITH CHECK (
    app_scope() = 'admin'
    OR (app_scope() = 'customer' AND user_id = app_current_user_id() AND carried_over)
);
