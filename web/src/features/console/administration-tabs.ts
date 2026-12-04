// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * The Administration tabs, in order. The page opens on who reaches the console and from where
 * (CONCEPT.md §1.3 and §4.15: console access, exposure and the invitations policy, V5),
 * which only a system administrator sees. A small team then needs the agents (where New agent
 * is), the secrets and the connectors; the workspaces, the source bindings and the workspace
 * connectors follow. «roles» is the workspace administrator's copy: a tenant administrator
 * finds roles and delegation in Rules › Permissions.
 */
export const ADMINISTRATION_TABS = [
  'access',
  'agents',
  'secrets',
  'connectors',
  'connections',
  'scopes',
  'roles',
  'bindings',
  'wsConnectors',
] as const
