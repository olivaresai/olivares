-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

-- An attachment names the immutable row of each side. Its lifetime ends
-- with either side, including a session that can later be resumed.

CREATE FUNCTION public.sessions_run_clear_attachments() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND run_id = OLD.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER sessions_run_clear_attachments_delete AFTER DELETE ON public.sessions_run
FOR EACH ROW EXECUTE FUNCTION public.sessions_run_clear_attachments();

CREATE TRIGGER sessions_run_clear_attachments_ended AFTER UPDATE OF state ON public.sessions_run
FOR EACH ROW WHEN (NEW.state IN ('stopped','failed','cleaned','expired','declined')) EXECUTE FUNCTION public.sessions_run_clear_attachments();

CREATE FUNCTION public.sessions_work_item_clear_attachments() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM public.sessions_work_session_attachment WHERE tenant_id = OLD.tenant_id AND work_item_id = OLD.id;
    RETURN NULL;
END;
$$;

CREATE TRIGGER sessions_work_item_clear_attachments_delete AFTER DELETE ON public.sessions_work_item
FOR EACH ROW EXECUTE FUNCTION public.sessions_work_item_clear_attachments();

CREATE TRIGGER sessions_work_item_clear_attachments_ended AFTER UPDATE OF terminal_at, archived_at ON public.sessions_work_item
FOR EACH ROW WHEN (NEW.terminal_at IS NOT NULL OR NEW.archived_at IS NOT NULL) EXECUTE FUNCTION public.sessions_work_item_clear_attachments();
