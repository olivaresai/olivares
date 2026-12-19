-- SPDX-FileCopyrightText: 2026 Olivares AI
-- SPDX-License-Identifier: AGPL-3.0-only
-- Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
--
-- Network folders (T10): enforce unique host mount points per tenant so two registrations
-- can never alias the same mount directory. The table, RLS policy, and (tenant_id, name)
-- unique index are created by the sessions_network_folder descriptor before this runs;
-- the boot-time migration lock serializes DDL, so a plain transactional CREATE is used.
CREATE UNIQUE INDEX IF NOT EXISTS sessions_network_folder_mount_point_uniq
	ON public.sessions_network_folder (tenant_id, mount_point);
