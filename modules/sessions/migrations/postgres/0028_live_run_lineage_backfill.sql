-- SPDX-FileCopyrightText: 2026 Olivares.AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
--
-- A managed live row carries its run's authorization lineage, so a person
-- placed in a department reads the live rows of their department's runs. The engine
-- added the nullable column from the descriptor before this runs; this copies the
-- lineage of the run each existing managed row names. A row whose run has none, and
-- every observed row (no run), stays NULL and stays hidden from a confined reader.
-- FORCE RLS also binds the NOBYPASSRLS schema owner: the two transactional NO FORCE
-- changes let it backfill every tenant, as 0010 does, and both tables are FORCE again
-- at commit or the whole migration rolls back.
DO $live_lineage$
BEGIN
	EXECUTE 'LOCK TABLE sessions_live, sessions_run IN ACCESS EXCLUSIVE MODE';
	EXECUTE 'ALTER TABLE sessions_live NO FORCE ROW LEVEL SECURITY';
	EXECUTE 'ALTER TABLE sessions_run NO FORCE ROW LEVEL SECURITY';

	UPDATE sessions_live AS l
	SET authz_workspace_id = r.authz_workspace_id,
		version = l.version + 1
	FROM sessions_run AS r
	WHERE r.tenant_id = l.tenant_id
		AND r.run_ref = l.run_ref
		AND r.authz_workspace_id IS NOT NULL
		AND l.run_ref IS NOT NULL
		AND l.authz_workspace_id IS NULL;

	EXECUTE 'ALTER TABLE sessions_run FORCE ROW LEVEL SECURITY';
	EXECUTE 'ALTER TABLE sessions_live FORCE ROW LEVEL SECURITY';
END;
$live_lineage$;
