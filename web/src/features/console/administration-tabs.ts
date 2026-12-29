// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * The Administration tabs, in order. The page opens on who reaches the console and from where
 * (console access, exposure and the invitations policy),
 * which only a system administrator sees. A small team then needs the agents (where New agent
 * is), the secrets and the connectors, with the connections and the connectors of each
 * workspace beside them; the workspaces and their source bindings follow. «roles» is the
 * workspace administrator's copy: a tenant administrator finds roles and delegation in
 * Rules › Permissions. The strip shows the ones that open on this server (console-view.tsx);
 * the address of every one of them answers.
 */
export const ADMINISTRATION_TABS = [
  'access',
  'agents',
  'secrets',
  'connectors',
  'connections',
  'wsConnectors',
  'scopes',
  'bindings',
  'roles',
] as const
