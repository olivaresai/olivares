-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

-- Recurring session schedules and bounded execution history (K3, Olivares AI Engineer).
-- Tables are created idempotently so both descriptor-first boot and standalone migration apply cleanly.

CREATE TABLE IF NOT EXISTS sessions_schedule (
    id                  TEXT NOT NULL PRIMARY KEY,
    tenant_id           TEXT NOT NULL,
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL,
    version             INTEGER NOT NULL DEFAULT 1,
    name                TEXT NOT NULL,
    description         TEXT NOT NULL DEFAULT '',
    owner_user_id       TEXT NOT NULL,
    workspace_ref       TEXT NOT NULL,
    driver              TEXT NOT NULL,
    provider_ref        TEXT NOT NULL DEFAULT '',
    model               TEXT NOT NULL DEFAULT '',
    template_ref        TEXT NOT NULL DEFAULT '',
    prompt              TEXT NOT NULL,
    permission_mode     TEXT NOT NULL DEFAULT 'supervised',
    schedule_kind       TEXT NOT NULL CHECK (schedule_kind IN ('cron', 'interval')),
    cron_expr           TEXT NOT NULL DEFAULT '',
    interval_seconds    INTEGER NOT NULL DEFAULT 0,
    timezone            TEXT NOT NULL DEFAULT 'UTC',
    overlap_policy      TEXT NOT NULL DEFAULT 'skip' CHECK (overlap_policy IN ('skip', 'cancel_previous')),
    delivery_channel_id TEXT NOT NULL DEFAULT '',
    state               TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'paused', 'owner_retired')),
    next_run_at         TEXT NOT NULL DEFAULT '',
    claimed_until       TEXT NOT NULL DEFAULT '',
    claimed_by_node     TEXT NOT NULL DEFAULT '',
    last_run_ref        TEXT NOT NULL DEFAULT '',
    last_fired_at       TEXT NOT NULL DEFAULT '',
    last_outcome        TEXT NOT NULL DEFAULT '',
    consecutive_errors  INTEGER NOT NULL DEFAULT 0,
    UNIQUE (tenant_id, owner_user_id, name)
);

CREATE UNIQUE INDEX IF NOT EXISTS sessions_schedule_owner_name_uniq
    ON sessions_schedule (tenant_id, owner_user_id, name);

CREATE INDEX IF NOT EXISTS idx_sessions_schedule_due
    ON sessions_schedule (tenant_id, state, next_run_at)
    WHERE state = 'active';

CREATE INDEX IF NOT EXISTS idx_sessions_schedule_owner
    ON sessions_schedule (tenant_id, owner_user_id);

CREATE TABLE IF NOT EXISTS sessions_schedule_run (
    id              TEXT NOT NULL PRIMARY KEY,
    tenant_id       TEXT NOT NULL,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    version         INTEGER NOT NULL DEFAULT 1,
    schedule_id     TEXT NOT NULL REFERENCES sessions_schedule(id) ON DELETE CASCADE,
    scheduled_for   TEXT NOT NULL,
    run_ref         TEXT NOT NULL DEFAULT '',
    outcome         TEXT NOT NULL CHECK (outcome IN ('launched', 'skipped_overlap', 'skipped_killswitch', 'skipped_edition', 'denied', 'error')),
    detail          TEXT NOT NULL DEFAULT '',
    fired_at        TEXT NOT NULL,
    UNIQUE (tenant_id, schedule_id, scheduled_for)
);

CREATE UNIQUE INDEX IF NOT EXISTS sessions_schedule_run_slot_uniq
    ON sessions_schedule_run (tenant_id, schedule_id, scheduled_for);

CREATE INDEX IF NOT EXISTS idx_sessions_schedule_run_sched
    ON sessions_schedule_run (tenant_id, schedule_id, fired_at DESC);

CREATE TRIGGER IF NOT EXISTS sessions_schedule_cascade_runs_delete
AFTER DELETE ON sessions_schedule
BEGIN
    DELETE FROM sessions_schedule_run
    WHERE tenant_id = OLD.tenant_id AND schedule_id = OLD.id;
END;
