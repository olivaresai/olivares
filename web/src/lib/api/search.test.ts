// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { SEARCH_KIND_FEATURE, searchHitRoute } from './search'

describe('a search hit opens the page that lists its kind', () => {
  // The engine's group kind (core/api/search.go): groups are managed on Organization, a
  // Business page. A build without that page has no room for the hit, and the palette
  // drops it (command-menu.tsx `visibleSearch`).
  it('opens a group on Organization, named by that page', () => {
    expect(searchHitRoute({ kind: 'group', id: 'g1' })).toBe('/organization')
    expect(SEARCH_KIND_FEATURE.group).toBe('organization')
  })

  it('opens a session at its own address', () => {
    expect(searchHitRoute({ kind: 'sessions.run', id: 'r 1' })).toBe(
      '/sessions?session=r%201',
    )
  })

  it('has no route for a kind the console does not know', () => {
    expect(searchHitRoute({ kind: 'unknown.kind', id: 'x' })).toBeUndefined()
  })
})
