// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// row 1, ONE CLAUSE OF IT: «any other module is hidden from the navigation until
// enabled». Measured on 0.9, 22 routes opened a page whose only content was a sentence and
// «Turn on». This drives the REAL gate (`useViewAccess`, the one the sidebar, the palette
// and the directories receive) over exactly those 22 routes, with the one module behind each
// switched off, and asserts the view leaves the navigation: delete the `moduleEnabled`
// clause of `navigable` (authorization.ts) and this fails.
//
// It does not prove the other half of the row, which modules start enabled on a fresh
// install (core/modulespec/modules.json,), nor the page that says what a module needs
// (module-off-page.test.tsx).
import { afterEach, describe, expect, it, vi } from 'vitest'
import { FEATURE_VIEWS, type FeatureView } from '@/features/registry'
import census from '@/features/route-census.json'
import { moduleOfView, useModulesStore } from '@/stores/modules'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-tree'
import { renderIntel } from '@/test/intel'
import { clientAtEdition } from '@/test/edition-tree'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    principal: { kind: 'user', user_id: 'u-a', actor: 'user:u-a' },
    activeTenant: 't1',
  }),
}))
vi.mock('@/lib/auth/capabilities', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return {
    ...real,
    useCapability: (q: unknown) =>
      q
        ? { access: 'reachable', permit: null, question: q }
        : { access: 'unknown', permit: null, question: null },
  }
})
vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { searchStr: '', pathname: '/x' } }),
}))

import { useViewAccess } from './authorization'

/** The 22 routes the area issue names ( row 1, «Measured on 0.9»).*/
const ROW_1_ROUTES = [
  '/access-map',
  '/adoption',
  '/agent-artifacts',
  '/alerting',
  '/attestation',
  '/catalog',
  '/evals',
  '/git-publication',
  '/health',
  '/inference-proxy',
  '/inventory',
  '/knowledge',
  '/model-operations',
  '/models',
  '/observability',
  '/platforms',
  '/rate-limits',
  '/reach',
  '/retention',
  '/sandbox',
  '/stored-budgets',
  '/voice',
] as const

const editionOf = (path: string): string | undefined =>
  (census.edition_paths as Record<string, string>)[path]

/** A page of a folder placed above Community is not mounted in the exported tree. */
const withheld = (path: string) =>
  editionOf(path) !== undefined && !HOLDS_EDITION_FOLDERS

/** The gate the navigation surfaces receive, taken from a real render. */
function gate() {
  let captured: ReturnType<typeof useViewAccess> | null = null
  function Probe() {
    captured = useViewAccess()
    return null
  }
  // The licence has answered, at the highest paid edition: what a licence holds is not what
  // this test asks, and a pending licence closes everything above Community.
  renderIntel(<Probe />, { queryClient: clientAtEdition('business') }).unmount()
  if (!captured) throw new Error('the projection did not render')
  return captured as ReturnType<typeof useViewAccess>
}

const viewAt = (path: string): FeatureView | undefined =>
  FEATURE_VIEWS.find((v) => v.path === path)

afterEach(() => useModulesStore.setState({ off: new Set() }))

describe('the 22 routes of row 1 leave the navigation while their module is off', () => {
  it('names only routes the application mounts (route-census.json)', () => {
    expect(ROW_1_ROUTES).toHaveLength(22)
    for (const path of ROW_1_ROUTES) expect(census.paths, path).toContain(path)
  })

  describe.each(ROW_1_ROUTES)('%s', (path) => {
    it.skipIf(withheld(path))(
      'is registered, belongs to one module, and is hidden while that module is off',
      () => {
        const view = viewAt(path)
        expect(view, `no registered view at ${path}`).toBeDefined()
        const module = moduleOfView(view!.permission, view!.id)
        expect(module, `${path} belongs to no module`).toBeDefined()

        useModulesStore.setState({ off: new Set() })
        const running = gate()
        useModulesStore.setState({ off: new Set([module!]) })
        const off = gate()

        // Whatever the navigation offers while the module runs is not offered while it is off.
        if (running.navigable(view!)) {
          expect(off.navigable(view!)).toBe(false)
          expect(off.listed(view!)).toBe(false)
        }
        // A Community page is always offered while its module runs, so the check above is
        // never vacuous for it: the gate, and nothing else, is what hides it.
        if (editionOf(path) === undefined) {
          expect(running.navigable(view!)).toBe(true)
          expect(running.listed(view!)).toBe(true)
        }
      },
    )
  })
})
