// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { ADMINISTRATION_TABS } from './administration-tabs'

// Area 4954, row 2 «tabs a small team needs first»: Administration holds New agent, secrets and
// connectors, and a small team finds those three before the access plumbing.
describe('Administration tabs (row 2)', () => {
  it('opens on Console access (#4954 V5), then agents, secrets and connectors: New agent, secrets and connectors', () => {
    expect(ADMINISTRATION_TABS.slice(0, 4)).toEqual([
      'access',
      'agents',
      'secrets',
      'connectors',
    ])
  })

  it('lists no tab twice', () => {
    expect(new Set(ADMINISTRATION_TABS).size).toBe(ADMINISTRATION_TABS.length)
  })

  it('holds no tab another place holds: one setting, one place', () => {
    // People, single sign-on and API keys have their places; Roles stays here for a
    // workspace administrator, who cannot open the copy on Permissions.
    for (const moved of ['people', 'sso', 'apiKeys', 'license'])
      expect(ADMINISTRATION_TABS).not.toContain(moved)
  })
})
