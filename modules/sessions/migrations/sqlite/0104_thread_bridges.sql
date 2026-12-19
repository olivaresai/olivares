-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

-- Bidirectional Slack, Microsoft Teams and signed-webhook thread bridges (K3 + R18/R19, Olivares AI Engineer).
-- Tables are created idempotently so both descriptor-first boot and standalone migration apply cleanly.
-- Bot tokens and webhook signing secrets are never stored in SQL (operator config / vault only).

CREATE TABLE IF NOT EXISTS sessions_thread_bridge (
    id                    TEXT NOT NULL PRIMARY KEY,
    tenant_id             TEXT NOT NULL,
    created_at            TEXT NOT NULL,
    updated_at            TEXT NOT NULL,
    version               INTEGER NOT NULL DEFAULT 1,
    owner_user_id         TEXT NOT NULL,
    run_ref               TEXT NOT NULL,
    provider              TEXT NOT NULL CHECK (provider IN ('slack', 'teams', 'webhook')),
    provider_config_name  TEXT NOT NULL,
    external_workspace_id TEXT NOT NULL,
    external_channel_id   TEXT NOT NULL,
    external_thread_id    TEXT NOT NULL,
    allow_cross_user      INTEGER NOT NULL DEFAULT 0,
    state                 TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'paused', 'closed', 'owner_retired')),
    max_inbound_per_hour  INTEGER NOT NULL DEFAULT 30,
    expires_at            TEXT NOT NULL,
    last_inbound_event_id TEXT NOT NULL DEFAULT '',
    UNIQUE (tenant_id, provider, external_workspace_id, external_channel_id, external_thread_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS sessions_thread_bridge_ext_uniq
    ON sessions_thread_bridge (tenant_id, provider, external_workspace_id, external_channel_id, external_thread_id);

CREATE INDEX IF NOT EXISTS idx_sessions_thread_bridge_run
    ON sessions_thread_bridge (tenant_id, run_ref, state);

CREATE INDEX IF NOT EXISTS idx_sessions_thread_bridge_owner
    ON sessions_thread_bridge (tenant_id, owner_user_id);

CREATE TABLE IF NOT EXISTS sessions_thread_bridge_event (
    id                TEXT NOT NULL PRIMARY KEY,
    tenant_id         TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    version           INTEGER NOT NULL DEFAULT 1,
    bridge_id         TEXT NOT NULL REFERENCES sessions_thread_bridge(id) ON DELETE CASCADE,
    direction         TEXT NOT NULL CHECK (direction IN ('inbound', 'outbound')),
    external_event_id TEXT NOT NULL,
    actor_user_id     TEXT NOT NULL DEFAULT '',
    content_sha256    TEXT NOT NULL,
    outcome           TEXT NOT NULL CHECK (outcome IN (
        'delivered',
        'dropped_replay',
        'dropped_unmapped',
        'dropped_injection',
        'dropped_rate_limit',
        'dropped_killswitch',
        'dropped_cross_user',
        'dropped_console_only',
        'outbound_error'
    )),
    UNIQUE (tenant_id, bridge_id, direction, external_event_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS sessions_thread_bridge_event_dedup_uniq
    ON sessions_thread_bridge_event (tenant_id, bridge_id, direction, external_event_id);

CREATE INDEX IF NOT EXISTS idx_sessions_thread_bridge_event_bridge
    ON sessions_thread_bridge_event (tenant_id, bridge_id, created_at DESC);

CREATE TRIGGER IF NOT EXISTS sessions_thread_bridge_cascade_events_delete
AFTER DELETE ON sessions_thread_bridge
BEGIN
    DELETE FROM sessions_thread_bridge_event
    WHERE tenant_id = OLD.tenant_id AND bridge_id = OLD.id;
END;
