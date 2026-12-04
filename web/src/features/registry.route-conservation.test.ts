// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// THE CONSERVATION GATE: this file goes RED if a published route stops resolving.
//
// It is the one artefact of the five-hub change meant to outlive it. That change moved
// zero paths, but the NEXT navigation change will not know it unless something enforces
// it, and "I counted my own diff" — how #680 established its 0-routes-deleted claim — is
// not something the next session inherits.
//
// WHAT IT MEASURES AGAINST, and this is the whole design. The live set is walked off the
// BUILT ROUTER (`routesById`), never off FEATURE_VIEWS. An earlier draft of this file
// used the registry, and the adversarial contrast killed it in one line: the registry
// cannot be both the implementation and the only oracle that the router implemented it.
// Filter `featureRoutes`, or drop a child from `addChildren` (app/routes.tsx), and a
// registry-based check keeps every assertion's value while the url 404s. Walking the
// router closes that, and it also brings in the five routes FEATURE_VIEWS never had:
// /login, /setup, /accept-invite, /status-page and /settings.
//
// What it can see that the older guards cannot. registry.nav-labels.test.ts is RELATIVE —
// registry against the nine nav.json — and a commit deleting a view from both leaves the
// comparison true. route-census.json is the fixed point: it records what was published,
// so the comparison survives the deletion of everything it compares against. The AT gate
// inventory (e2e-visual/routes.ts) is derived from the census, so this file and
// registry.a11y-coverage.test.ts together keep every mounted route axe-scanned. Measured by
// mutation: a coordinated delete compiles clean (tsc rc=0), leaves the older guard
// green, and reddens only this file.
import { createRouter } from '@tanstack/react-router'
import { describe, expect, it } from 'vitest'
import { routeTree } from '@/app/routes'
import census from './route-census.json'
import { auditRouteCensus } from './route-census'
import { ROUTE_ALIASES } from './registry'
import { ANONYMOUS_EXTENSION_ROUTES, EXTENSION_ROUTES } from './extensions'

/**
 * Every path the router actually serves. `routesById` keys carry the pathless shell's
 * `/app` prefix (`/app/audit`), and the layout itself and `__root__` are not routes an
 * operator can reach.
 */
function mountedPaths(): string[] {
  const router = createRouter({ routeTree })
  return (
    Object.entries(router.routesById)
      // Redirect-only routes are alias sources; keep actual pages in the live set.
      .filter(
        ([, route]) => !(route.options.beforeLoad && !route.options.component),
      )
      .map(([id]) => id)
      // The catch-all that draws a 404 inside the shell (routes.tsx) answers no address.
      .filter((id) => id !== '__root__' && id !== '/app' && id !== '/app/$')
      .map((id) =>
        id === '/app/' ? '/' : id.startsWith('/app/') ? id.slice(4) : id,
      )
      .sort()
  )
}

const live = mountedPaths()
const EDITION_PATHS = Object.keys(census.edition_paths)
/** The pages the edition folders this tree holds register (registry.tsx). */
const EDITION_VIEW_PATHS = Object.values(
  import.meta.glob<readonly { path: string }[]>('./*/edition-views.tsx', {
    eager: true,
    import: 'VIEWS',
  }),
)
  .flat()
  .map((view) => view.path)
/** The Community pages that answer an edition path where this tree withholds its folder:
 * the posture page is /security on a Community console (features/posture/views.tsx), and
 * registers nothing where the Engineer security folder is held. */
const COMMUNITY_EDITION_VIEWS = Object.values(
  import.meta.glob<readonly { path: string; yieldsTo?: string }[]>(
    './*/views.tsx',
    { eager: true, import: 'VIEWS' },
  ),
).flat()
const COMMUNITY_EDITION_PATHS = COMMUNITY_EDITION_VIEWS.map(
  (view) => view.path,
).filter((path) => EDITION_PATHS.includes(path))
const report = auditRouteCensus({
  census: [
    ...census.paths.filter((path) => !census.business_paths.includes(path)),
    ...EXTENSION_ROUTES.map(({ path }) => path),
    ...ANONYMOUS_EXTENSION_ROUTES.map(({ path }) => path),
  ],
  // An edition page this tree does not hold still answers: its bookmark names the
  // edition (app/pages/not-found.tsx). Whether it is mounted is held below.
  live: [...new Set([...live, ...EDITION_PATHS])],
  aliases: ROUTE_ALIASES,
})

describe('route conservation', () => {
  it('records the approved Business placement without deleting published history', () => {
    // The rule, not the list: each Business path is recorded once, stays in the
    // published history, and is mounted here exactly when this tree holds its route.
    expect(new Set(census.business_paths).size).toBe(
      census.business_paths.length,
    )
    expect(
      census.business_paths.every((path) => census.paths.includes(path)),
    ).toBe(true)
    for (const path of census.business_paths) {
      expect(live.includes(path)).toBe(
        EXTENSION_ROUTES.some((route) => route.path === path),
      )
    }
  })
  it('mounts an edition page exactly where this tree holds its folder', () => {
    expect(EDITION_PATHS.every((path) => census.paths.includes(path))).toBe(
      true,
    )
    expect(
      EDITION_PATHS.filter((path) => census.business_paths.includes(path)),
    ).toEqual([])
    expect(
      EDITION_VIEW_PATHS.filter((path) => !EDITION_PATHS.includes(path)),
      'Every page an edition-views.tsx declares has its edition in route-census.json edition_paths.',
    ).toEqual([])
    // An edition page is mounted where the tree holds its folder; a Community page may
    // answer the same path where the tree withholds it, and then it declares that it yields
    // the path to the edition page (`yieldsTo`), so the two are never mounted at once.
    expect(
      COMMUNITY_EDITION_VIEWS.filter(
        (view) => EDITION_VIEW_PATHS.includes(view.path) && !view.yieldsTo,
      ).map((view) => view.path),
      "A Community page on an edition page's path yields it (yieldsTo).",
    ).toEqual([])
    for (const path of EDITION_PATHS)
      expect(live.includes(path), path).toBe(
        EDITION_VIEW_PATHS.includes(path) ||
          COMMUNITY_EDITION_PATHS.includes(path),
      )
  })

  it('the Connections direct address lands on its Administration tab, preserving query and hash', () => {
    const router = createRouter({ routeTree })
    const route =
      router.routesById['/app/connections' as keyof typeof router.routesById]
    expect(route, '/connections must not be Page not found').toBeDefined()
    expect(route.options.beforeLoad).toBeTypeOf('function')
    try {
      ;(route.options.beforeLoad as () => void)()
      throw new Error('Connections did not redirect')
    } catch (redirect) {
      const options = (redirect as { options: Record<string, unknown> }).options
      expect(options).toMatchObject({
        to: '/console',
        hash: true,
        replace: true,
      })
      const search = options.search as (
        prev: Record<string, unknown>,
      ) => Record<string, unknown>
      expect(search({ q: 'accounting', tab: 'old' })).toEqual({
        q: 'accounting',
        tab: 'connections',
      })
    }
  })

  it('mounts every declared alias as a redirect that preserves location state', () => {
    const router = createRouter({ routeTree })
    for (const alias of ROUTE_ALIASES) {
      const route =
        router.routesById[`/app${alias.from}` as keyof typeof router.routesById]
      expect(route, alias.from).toBeDefined()
      expect(route.options.component, alias.from).toBeUndefined()
      expect(route.options.beforeLoad, alias.from).toBeTypeOf('function')
      try {
        ;(route.options.beforeLoad as () => void)()
        throw new Error(`Alias ${alias.from} did not redirect`)
      } catch (redirect) {
        const options = (redirect as { options: Record<string, unknown> })
          .options
        expect(options).toMatchObject({
          to: alias.to,
          hash: alias.hash ?? true,
          replace: true,
        })
        // The query the old address carried is kept; an alias may add its own (a tab of the
        // page it lands on,).
        if (alias.search) {
          const search = options.search as (
            prev: Record<string, unknown>,
          ) => Record<string, unknown>
          expect(search({ q: 'kept' }), alias.from).toEqual({
            q: 'kept',
            ...alias.search,
          })
        } else expect(options.search, alias.from).toBe(true)
      }
    }
  })

  it('mounts a non-trivial number of routes, so the comparison is never vacuous', () => {
    // Both sides empty would satisfy every assertion below. If the router failed to build
    // or the JSON came back without `paths`, that must read as broken, not as clean.
    expect(census.paths.length).toBeGreaterThanOrEqual(50)
    // The Community console mounts the pages of Community folders only.
    expect(live.length).toBeGreaterThanOrEqual(
      EDITION_VIEW_PATHS.length > 0 ? 50 : 30,
    )
  })

  it('still resolves every path this console has ever published', () => {
    expect(
      report.vanished,
      `These paths are in route-census.json and the ROUTER no longer mounts them.\n` +
        `A screen surviving under a new url is NOT conservation: a bookmark, a runbook\n` +
        `deep link and a docs cross-reference all point at the OLD string.\n\n` +
        `  ${report.vanished.join('\n  ')}\n\n` +
        `Fix by restoring the route, or — if it genuinely moved — add a ROUTE_ALIASES\n` +
        `entry in registry.tsx so the old path redirects to the new one. Do NOT delete\n` +
        `the census line: that is the record that it was ever promised.`,
    ).toEqual([])
  })

  it('has no redirect that lands on nothing', () => {
    expect(
      report.dangling,
      `Declared redirects whose target no route mounts (dead end or cycle):\n` +
        `  ${report.dangling.join('\n  ')}\n` +
        `An alias to a route that does not exist is a 404 with extra steps.`,
    ).toEqual([])
  })

  it('has no redirect shadowed by a mounted route', () => {
    expect(
      report.shadowed,
      `These paths are BOTH mounted and declared retired in ROUTE_ALIASES:\n` +
        `  ${report.shadowed.join(', ')}\n` +
        `The redirect can never fire, and the router aborts the whole tree with\n` +
        `"Duplicate routes found with id". Remove whichever of the two is stale.`,
    ).toEqual([])
  })

  it('has no two redirects claiming the same source', () => {
    expect(
      report.duplicated,
      `Two ROUTE_ALIASES entries share a "from": ${report.duplicated.join(', ')}\n` +
        `One silently wins, and the router refuses to build the tree.`,
    ).toEqual([])
  })

  it('has no redirect that cannot supply its target params', () => {
    expect(
      report.paramMismatch,
      `These redirects need a path param the source does not carry:\n` +
        `  ${report.paramMismatch.join('\n  ')}\n` +
        `The redirect would build a url with "undefined" in it. Keep the param NAME\n` +
        `identical across the move, or add an explicit params mapping.`,
    ).toEqual([])
  })

  it('records every route it mounts, so the census stays total', () => {
    expect(
      report.unrecorded,
      `Routes the router mounts but route-census.json does not list:\n` +
        `  ${report.unrecorded.join('\n  ')}\n` +
        `Append them (sorted). An unrecorded route is unprotected: delete it tomorrow\n` +
        `and this gate stays green, which is the exact hole the census closes.`,
    ).toEqual([])
  })

  it('keeps the census free of duplicates', () => {
    const dupes = census.paths.filter((p, i) => census.paths.indexOf(p) !== i)
    expect(
      dupes,
      `route-census.json lists these twice: ${dupes.join(', ')}`,
    ).toEqual([])
  })
})
