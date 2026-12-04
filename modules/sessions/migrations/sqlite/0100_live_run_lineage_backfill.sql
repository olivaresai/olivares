-- SPDX-FileCopyrightText: 2026 Olivares.AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
--
-- A managed live row carries its run's authorization lineage, so a person
-- placed in a department reads the live rows of their department's runs. The engine
-- added the nullable column from the descriptor before this runs; this copies the
-- lineage of the run each existing managed row names. A row whose run has none, and
-- every observed row (no run), stays NULL and stays hidden from a confined reader.
UPDATE sessions_live
SET authz_workspace_id = (
		SELECT r.authz_workspace_id
		FROM sessions_run AS r
		WHERE r.tenant_id = sessions_live.tenant_id
			AND r.run_ref = sessions_live.run_ref
			AND r.authz_workspace_id IS NOT NULL
	),
	version = version + 1
WHERE run_ref IS NOT NULL
	AND authz_workspace_id IS NULL
	AND EXISTS (
		SELECT 1
		FROM sessions_run AS r
		WHERE r.tenant_id = sessions_live.tenant_id
			AND r.run_ref = sessions_live.run_ref
			AND r.authz_workspace_id IS NOT NULL
	);
