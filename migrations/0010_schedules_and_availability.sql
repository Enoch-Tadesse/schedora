-- +goose Up
-- Schedules, time off, public holidays and next open slots (TSP §3.2, S05).
-- Schedules are written by fixtures and the seed command until S13 adds
-- schedule-change preview and commit.

CREATE TABLE schedule_rules (
    id             text     PRIMARY KEY CHECK (id LIKE 'srl\_%'),
    provider_id    text     NOT NULL REFERENCES providers (id),
    -- NULL for provider opening hours.
    staff_id       text,
    weekday        smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    start_local    time     NOT NULL,
    -- Earlier than start_local means the interval ends the next local date.
    end_local      time     NOT NULL,
    effective_from date     NOT NULL,
    effective_to   date,
    CONSTRAINT schedule_rules_not_empty CHECK (start_local <> end_local),
    CONSTRAINT schedule_rules_effective_order CHECK (effective_to IS NULL OR effective_to >= effective_from),
    CONSTRAINT schedule_rules_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    -- Target of schedule_breaks_rule_fk, which ties a break to its rule's staff.
    CONSTRAINT schedule_rules_id_staff_unique UNIQUE (id, staff_id)
);

CREATE INDEX schedule_rules_staff_idx ON schedule_rules (staff_id, weekday);
CREATE INDEX schedule_rules_provider_idx ON schedule_rules (provider_id, staff_id);

CREATE TABLE schedule_breaks (
    id          text PRIMARY KEY CHECK (id LIKE 'brk\_%'),
    provider_id text NOT NULL REFERENCES providers (id),
    staff_id    text NOT NULL,
    rule_id     text NOT NULL,
    start_local time NOT NULL,
    -- Earlier than start_local means the break crosses midnight.
    end_local   time NOT NULL,
    CONSTRAINT schedule_breaks_not_empty CHECK (start_local <> end_local),
    CONSTRAINT schedule_breaks_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    -- A break follows its rule: deleting the rule deletes its breaks.
    CONSTRAINT schedule_breaks_rule_fk FOREIGN KEY (rule_id, staff_id) REFERENCES schedule_rules (id, staff_id) ON DELETE CASCADE
);

CREATE INDEX schedule_breaks_rule_idx ON schedule_breaks (rule_id);

CREATE TABLE public_holidays (
    id                  text        PRIMARY KEY CHECK (id LIKE 'hol\_%'),
    name                text        NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    local_date          date        NOT NULL,
    tentative           boolean     NOT NULL,
    confirmed_at        timestamptz,
    previous_local_date date,
    CONSTRAINT public_holidays_name_date_unique UNIQUE (name, local_date)
);

CREATE INDEX public_holidays_date_idx ON public_holidays (local_date);

CREATE TABLE time_off (
    id                 text        PRIMARY KEY CHECK (id LIKE 'tof\_%'),
    provider_id        text        NOT NULL REFERENCES providers (id),
    -- NULL closes the whole provider.
    staff_id           text,
    kind               text        NOT NULL CHECK (kind IN ('day_off', 'leave', 'manual_block', 'holiday')),
    holiday_id         text        REFERENCES public_holidays (id),
    during             tstzrange   NOT NULL,
    reason             text        CHECK (reason IS NULL OR char_length(reason) <= 300),
    created_by_user_id text        NOT NULL REFERENCES users (id),
    created_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,
    CONSTRAINT time_off_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    CONSTRAINT time_off_holiday_has_holiday_id CHECK ((kind = 'holiday') = (holiday_id IS NOT NULL)),
    CONSTRAINT time_off_holiday_is_provider_wide CHECK (kind <> 'holiday' OR staff_id IS NULL),
    -- Half-open and bounded on both sides.
    CONSTRAINT time_off_during_bounded CHECK (
        NOT isempty(during)
        AND NOT lower_inf(during) AND NOT upper_inf(during)
        AND lower_inc(during) AND NOT upper_inc(during)
    )
);

CREATE INDEX time_off_staff_gix ON time_off USING gist (staff_id, during) WHERE deleted_at IS NULL;
CREATE INDEX time_off_provider_gix ON time_off USING gist (provider_id, during) WHERE deleted_at IS NULL;
-- One live holiday row per provider and holiday.
CREATE UNIQUE INDEX time_off_provider_holiday_unique ON time_off (provider_id, holiday_id)
    WHERE kind = 'holiday' AND deleted_at IS NULL;

CREATE TABLE next_open_slots (
    provider_id text        NOT NULL REFERENCES providers (id),
    service_id  text        NOT NULL,
    slot_start  timestamptz,
    staff_id    text,
    computed_at timestamptz NOT NULL,
    PRIMARY KEY (provider_id, service_id),
    CONSTRAINT next_open_slots_service_fk FOREIGN KEY (provider_id, service_id) REFERENCES services (provider_id, id),
    CONSTRAINT next_open_slots_staff_fk FOREIGN KEY (provider_id, staff_id) REFERENCES staff (provider_id, id),
    CONSTRAINT next_open_slots_staff_with_slot CHECK ((slot_start IS NULL) = (staff_id IS NULL))
);

SELECT app_grant_read_write('schedule_rules');
SELECT app_grant_read_write('schedule_breaks');
SELECT app_grant_read_write('public_holidays');
SELECT app_grant_read_write('time_off');
SELECT app_grant_read_write('next_open_slots');

-- RLS (TSP §6.1). The provider scope sees its own rows; a staff-role caller
-- sees provider-wide rows and its own calendar. Public and customer scopes see
-- rows of verified, non-deleted providers, which the availability engine needs.
-- The worker role bypasses RLS.
ALTER TABLE schedule_rules ENABLE ROW LEVEL SECURITY;
CREATE POLICY schedule_rules_read ON schedule_rules FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id IS NULL OR staff_id = app_current_staff_id())
        )
        OR (
            app_scope() IN ('public', 'customer')
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = schedule_rules.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY schedule_rules_write ON schedule_rules FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE schedule_breaks ENABLE ROW LEVEL SECURITY;
CREATE POLICY schedule_breaks_read ON schedule_breaks FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id = app_current_staff_id())
        )
        OR (
            app_scope() IN ('public', 'customer')
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = schedule_breaks.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY schedule_breaks_write ON schedule_breaks FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

ALTER TABLE time_off ENABLE ROW LEVEL SECURITY;
CREATE POLICY time_off_read ON time_off FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (
            app_scope() = 'provider'
            AND provider_id = app_current_provider_id()
            AND (app_current_staff_id() IS NULL OR staff_id IS NULL OR staff_id = app_current_staff_id())
        )
        OR (
            app_scope() IN ('public', 'customer')
            AND deleted_at IS NULL
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = time_off.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY time_off_write ON time_off FOR ALL TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    )
    WITH CHECK (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
    );

-- Public read; admin write (S19 adds the admin routes).
ALTER TABLE public_holidays ENABLE ROW LEVEL SECURITY;
CREATE POLICY public_holidays_read ON public_holidays FOR SELECT TO schedora_app
    USING (true);
CREATE POLICY public_holidays_write ON public_holidays FOR ALL TO schedora_app
    USING (app_scope() = 'admin')
    WITH CHECK (app_scope() = 'admin');

-- Written by the worker only.
ALTER TABLE next_open_slots ENABLE ROW LEVEL SECURITY;
CREATE POLICY next_open_slots_read ON next_open_slots FOR SELECT TO schedora_app
    USING (
        app_scope() = 'admin'
        OR (app_scope() = 'provider' AND provider_id = app_current_provider_id())
        OR (
            app_scope() IN ('public', 'customer')
            AND EXISTS (SELECT 1 FROM providers p WHERE p.id = next_open_slots.provider_id AND p.status = 'verified' AND p.deleted_at IS NULL)
        )
    );
CREATE POLICY next_open_slots_write ON next_open_slots FOR ALL TO schedora_app
    USING (app_scope() = 'admin')
    WITH CHECK (app_scope() = 'admin');

-- +goose Down
DROP TABLE IF EXISTS next_open_slots;
DROP TABLE IF EXISTS time_off;
DROP TABLE IF EXISTS public_holidays;
DROP TABLE IF EXISTS schedule_breaks;
DROP TABLE IF EXISTS schedule_rules;
