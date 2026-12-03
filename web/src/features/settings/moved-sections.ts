// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/**
 * Sections that repeated a place of the sidebar (one navigation): AI tools, Files &
 * workspaces and Operations hold them now. An old `/settings?section=<id>` lands on the page
 * that holds it, with the rest of its query (the wizard's `add` and `returnTo`) and its hash.
 */
export const MOVED_SECTIONS: Readonly<Record<string, string>> = {
  aiTools: '/providers',
  workspaces: '/workspace',
  deploy: '/deploy',
  updates: '/updates',
}
