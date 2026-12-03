-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

-- An attachment names the immutable row of each side. Its lifetime ends
-- with either side, including a session that can later be resumed.

CREATE TRIGGER sessions_run_clear_attachments_delete
AFTER DELETE ON sessions_run
BEGIN
    DELETE FROM sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND run_id = OLD.id;
END;

CREATE TRIGGER sessions_run_clear_attachments_ended
AFTER UPDATE OF state ON sessions_run
WHEN NEW.state IN ('stopped','failed','cleaned','expired','declined')
BEGIN
    DELETE FROM sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND run_id = OLD.id;
END;

CREATE TRIGGER sessions_work_item_clear_attachments_delete
AFTER DELETE ON sessions_work_item
BEGIN
    DELETE FROM sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND work_item_id = OLD.id;
END;

CREATE TRIGGER sessions_work_item_clear_attachments_ended
AFTER UPDATE OF terminal_at, archived_at ON sessions_work_item
WHEN NEW.terminal_at IS NOT NULL OR NEW.archived_at IS NOT NULL
BEGIN
    DELETE FROM sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND work_item_id = OLD.id;
END;
