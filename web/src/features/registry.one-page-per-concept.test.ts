// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE PAGE PER CONCEPT (area A2, row 2.2: «No two routes render the same page under different
// names; old routes redirect»). The provider account, profile and binding pages rendered AI
// tools, and /agentops rendered Sessions, each under its own address and permission. Each is
// now a retired door: its address, its tier and its place in the registry stay (the route
// census, the navigation and the module spec name them), and a visit lands on the one page
// that holds the concept, carrying the query and the anchor (app/old-urls.test.ts walks each
// through the real route tree).
import { describe, expect, it } from 'vitest'
import { FEATURE_VIEWS, ROUTE_ALIASES, type FeatureView } from './registry'

/** Every old route, and the one page its concept lives on. */
const RETIRED_DOORS: readonly [id: string, path: string, to: string][] = [
  ['providerAccounts', '/provider-accounts', '/agent-tools'],
  ['providerProfiles', '/provider-profiles', '/agent-tools'],
  ['providerBindings', '/provider-bindings', '/agent-tools'],
  ['agentops', '/agentops', '/sessions'],
]

const viewOf = (id: string): FeatureView =>
  FEATURE_VIEWS.find((v) => v.id === id)!

describe('one page per concept', () => {
  it.each(RETIRED_DOORS)(
    '%s (%s) declares where it lands, on a page that is registered',
    (id, path, to) => {
      const door = viewOf(id)
      expect(door.path).toBe(path)
      expect(door.redirectTo?.to).toBe(to)
      expect(FEATURE_VIEWS.some((v) => v.path === to)).toBe(true)
    },
  )

  it('renders no screen of AI tools or Sessions at a second address', () => {
    const rooms = ['agent-tools', 'sessions']
    const holders = FEATURE_VIEWS.filter(
      (v) => rooms.includes(v.id) || (v.doorTo && rooms.includes(v.doorTo)),
    )
    const duplicated = holders
      .filter((v) => !v.redirectTo)
      .filter(
        (v, _i, all) => all.filter((o) => o.element === v.element).length > 1,
      )
      .map((v) => v.path)
    expect(duplicated).toEqual([])
    // A retired door mounts nothing of its own.
    for (const [id] of RETIRED_DOORS) expect(viewOf(id).element()).toBeNull()
  })

  it('names no retired door twice: a door is either a view that redirects or an alias, never both', () => {
    for (const [, path] of RETIRED_DOORS)
      expect(ROUTE_ALIASES.some((a) => a.from === path)).toBe(false)
  })
})
