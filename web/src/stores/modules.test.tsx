// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { act, renderIntel, screen, waitFor } from '@/test/intel'
import { FEATURE_EXTENSIONS } from '@/features/extensions'
import { CONSOLE_ENTRIES, PLACED_MODULES } from '@/features/module-spec.gen'
import { BUSINESS_ONLY_VIEW_IDS, FEATURE_VIEWS } from '@/features/registry'
import { HOLDS_EDITION_FOLDERS, OVERLAY_VIEW_IDS } from '@/test/edition-folders'
import {
  moduleEnabled,
  moduleOfPermission,
  moduleOfView,
  useModulesStore,
} from './modules'

vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: { location: { searchStr: string } }) => unknown
  }) => select({ location: { searchStr: '' } }),
}))
const auth = vi.hoisted(() => ({ isSuperadmin: false }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ ...auth, activeTenant: 't1', can: () => true }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  Toaster: () => null,
}))
vi.mock('@/features/navigation/authorization', () => ({
  useRouteAccess: () => ({ kind: 'permitted', observed: undefined }),
}))
vi.mock('@/features/navigation/permitted-visit', () => ({
  PermittedVisit: () => null,
}))

import { RequirePermission } from '@/components/layout/require-permission'
import { clientAtEdition } from '@/test/edition-tree'

// The gate's sample page is Community's own, so every tree tests the gate: Git publication,
// a page of the gitpublish module, which an administrator may turn off.
const gitPublicationView = FEATURE_VIEWS.find((v) => v.id === 'gitPublication')!

afterEach(() => {
  act(() => useModulesStore.getState().setOff([]))
  auth.isSuperadmin = false
})

/** The edition and capability of each row of core/api placedRoutes, by route prefix, read
 * from the engine's own table so a view that names a row never keeps a copy nobody checks.
 * `reads` says whether something under that prefix stays readable below the row's edition: a
 * row that places only writes leaves its reads open, and openRoutes keeps some of a row that
 * places them. */
function placedRouteRows(): Map<
  string,
  { edition: string; capability: string; reads: boolean }
> {
  const source = readFileSync(
    resolve(__dirname, '../../../core/api/edition_routes.go'),
    'utf8',
  )
  const openAt = source.indexOf('var openRoutes')
  const openReads = [
    ...source
      .slice(openAt, source.indexOf('\n}', openAt))
      .matchAll(/\{"(\/v1\/[^"]+)", "GET[A-Z ]*"\}/g),
  ].map((row) => row[1]!)
  const rows = new Map<
    string,
    { edition: string; capability: string; reads: boolean }
  >()
  for (const row of source.matchAll(
    /\{"(\/v1\/[^"]+)", "([A-Z ]+)", license\.Edition(\w+), "([^"]+)", /g,
  ))
    rows.set(row[1]!, {
      edition: row[3]!.toLowerCase(),
      capability: row[4]!,
      reads:
        !row[2]!.split(' ').includes('GET') ||
        openReads.some((open) => open.startsWith(`${row[1]!}/`)),
    })
  return rows
}

describe('modules not enabled on this installation (ARCH C1)', () => {
  it('names a permission’s module by its first segment, in one spelling', () => {
    expect(moduleOfPermission('finops:spend:read')).toBe('finops')
    expect(moduleOfPermission(undefined)).toBeUndefined()
    useModulesStore.getState().setOff(['finops', 'Inventory'])
    const off = useModulesStore.getState().off
    expect(moduleEnabled(off, 'finops:spend:read')).toBe(false)
    expect(moduleEnabled(off, 'inventory:catalog:read')).toBe(false)
    expect(moduleEnabled(off, 'sessions:run:write')).toBe(true)
    // A view with no permission belongs to no module, so it is never hidden.
    expect(moduleEnabled(off, undefined)).toBe(true)
    // An edition view the built-in modules do not name follows its permission.
    expect(moduleEnabled(off, 'finops:spend:read', 'editionView')).toBe(false)
  })

  it('the Claude policy console follows its module, not its governance permission', () => {
    useModulesStore.getState().setOff(['claude-policy'])
    const off = useModulesStore.getState().off
    expect(
      moduleEnabled(off, 'governance:claude-policy:read', 'claudePolicy'),
    ).toBe(false)
    expect(moduleEnabled(off, 'governance:identity:read', 'identity')).toBe(
      true,
    )
  })

  it('the Observability page follows its module, not its health permission', () => {
    useModulesStore.getState().setOff(['observability'])
    const off = useModulesStore.getState().off
    expect(moduleEnabled(off, 'health:status:read', 'observability')).toBe(
      false,
    )
    expect(moduleEnabled(off, 'health:status:read', 'health')).toBe(true)
  })

  it('the identity page follows governance; the identity module gates only its panels', () => {
    useModulesStore.getState().setOff(['identity'])
    const off = useModulesStore.getState().off
    expect(moduleEnabled(off, 'governance:identity:read', 'identity')).toBe(
      true,
    )
  })

  it('hides the K3 communication screens when the plane is not effective', () => {
    useModulesStore.getState().setOff(['communication'])
    const off = useModulesStore.getState().off
    expect(
      moduleEnabled(off, 'sessions:delivery:read', 'communicationsInbox'),
    ).toBe(false)
    // The same permission on a sessions screen stays: sessions always runs.
    expect(moduleEnabled(off, 'sessions:delivery:read', 'sessions')).toBe(true)
    // The screens are Engineer's (features/communications): the Community
    // export withholds that folder, and its console registers none of them.
    expect(
      FEATURE_VIEWS.filter(
        (v) => moduleOfView(v.permission, v.id) === 'communication',
      ).map((v) => v.id),
    ).toEqual(
      HOLDS_EDITION_FOLDERS
        ? [
            'communications',
            'communicationsInbox',
            'communicationsNew',
            'communicationsHandoffs',
            'communicationsAdministration',
          ]
        : [],
    )
  })

  // The module spec names each Community view's module once (core/modulespec
  // console_entries); the permission fallback is left for edition views it cannot name.
  it('the stored-budget view takes FinOps from the spec without a permission fallback', () => {
    expect(moduleOfView(undefined, 'storedBudgets')).toBe('finops')
    expect(moduleEnabled(new Set(['finops']), undefined, 'storedBudgets')).toBe(
      false,
    )
  })

  it('every Community view of a built-in module takes its module from the spec', () => {
    const named = new Set(Object.values(CONSOLE_ENTRIES).flat())
    const unused = [...named]
      .filter((id) => !FEATURE_VIEWS.some((v) => v.id === id))
      .sort()
    // docs/editions.md: FinOps analysis, red-team execution, reporting, recording
    // and deployment moved to Business. Their spec entries remain for the paid console
    // extensions. Compliance is a Business page of shared source: a build that does not
    // serve it leaves its entry unused too.
    const moved = [
      ...[
        'finops',
        'team-costs',
        'redteam',
        'reporting',
        'deploy',
        'recordings',
        'session-viewer',
      ].filter((id) => !FEATURE_EXTENSIONS.some((v) => v.id === id)),
      ...BUSINESS_ONLY_VIEW_IDS.filter(
        (id) => !FEATURE_VIEWS.some((v) => v.id === id),
      ),
      // Views only the licensed overlay holds (test/edition-folders.ts).
      ...OVERLAY_VIEW_IDS.filter(
        (id) => !FEATURE_VIEWS.some((v) => v.id === id),
      ),
    ].sort()
    // The Community export withholds the edition folders, so the entries of
    // their views are unused there as well: the moved ones are among them.
    if (HOLDS_EDITION_FOLDERS) expect(unused).toEqual(moved)
    else expect(unused).toEqual(expect.arrayContaining(moved))
    const unnamed = FEATURE_VIEWS.filter(
      (v) =>
        !FEATURE_EXTENSIONS.includes(v) &&
        !named.has(v.id) &&
        Object.hasOwn(CONSOLE_ENTRIES, moduleOfPermission(v.permission) ?? ''),
    ).map((v) => v.id)
    expect(unnamed).toEqual([])
  })

  // The views no module places, whose entry carries the placement itself: Source diff
  // (P6, Engineer) and Executive dashboards (Business) span multiple modules.
  const OWN_PLACEMENT: Readonly<
    Record<string, { edition: 'engineer' | 'business'; readsBelow?: boolean }>
  > = {
    sourceDiff: { edition: 'engineer' },
    dashboards: { edition: 'business' },
  }

  // The route gate places a module above Community (core/modulespec `edition`,
  // `reads_below`); the console's view of it takes the same placement, never its own copy.
  // A view whose route the engine places alone (core/api placedRoutes) names that route and
  // takes that row's edition, read here from the engine's own table.
  it('every view of a placed module takes its edition from the spec', () => {
    const routeRows = placedRouteRows()
    expect(routeRows.size).toBeGreaterThan(10)
    const differs = FEATURE_VIEWS.filter(
      (v) => !FEATURE_EXTENSIONS.includes(v),
    ).flatMap((v) => {
      const module = moduleOfView(v.permission, v.id) ?? ''
      const placed = Object.hasOwn(PLACED_MODULES, module)
        ? PLACED_MODULES[module]
        : OWN_PLACEMENT[v.id]
      if (v.placedRoute) {
        const row = routeRows.get(v.placedRoute.prefix)
        // The page opens below its edition exactly where the engine keeps something it
        // stored readable, except a door that only creates.
        const opensBelow = row?.reads && !v.permission?.endsWith(':write')
        return !placed &&
          v.readsBelow === (opensBelow || undefined) &&
          row?.edition === v.minEdition &&
          row?.capability === v.placedRoute.capability
          ? []
          : [v.id]
      }
      // The one read every edition serves inside a placed module (the engine's server-info
      // placement.open: GET /v1/m/observability/attestation, the proof of origin of the
      // running binary) keeps its page open below the module's edition.
      const readsBelow = v.id === 'attestation' ? true : placed?.readsBelow
      return v.minEdition === placed?.edition && v.readsBelow === readsBelow
        ? []
        : [v.id]
    })
    expect(differs).toEqual([])
    // The cockpit, knowledge and evals are Engineer's folders, which the
    // Community export withholds with their views: the tree that holds them
    // pins them.
    if (!HOLDS_EDITION_FOLDERS) return
    const cockpit = FEATURE_VIEWS.find((v) => v.id === 'sessionsInWork')!
    expect(cockpit.placedRoute).toEqual({
      prefix: '/v1/m/sessions/cockpit',
      capability: 'session-cockpit',
    })
    expect(cockpit.minEdition).toBe('engineer')
    // The engine keeps the stored limits, work items, channels, routine policies and session
    // schedules readable and removable without a license; the cockpit is computed and stores
    // nothing.
    const opensBelow = (id: string) =>
      FEATURE_VIEWS.find((v) => v.id === id)!.readsBelow === true
    expect(cockpit.readsBelow).toBeUndefined()
    expect(
      [
        'usage',
        'work',
        'communications',
        'communicationsInbox',
        'communicationsHandoffs',
        'communicationsAdministration',
        'protocolBindings',
        'routinePolicies',
        'sessionSchedules',
        'communicationsNew',
      ].filter((id) => !opensBelow(id)),
    ).toEqual(['communicationsNew'])
    const knowledge = FEATURE_VIEWS.find((v) => v.id === 'knowledge')!
    expect(knowledge.minEdition).toBe('engineer')
    expect(knowledge.readsBelow).toBe(true)
    const evals = FEATURE_VIEWS.find((v) => v.id === 'evals')!
    expect(evals.minEdition).toBe('engineer')
    // Every paid module keeps what it stored readable below its edition (2026-11-15).
    expect(evals.readsBelow).toBe(true)
  })

  it('absent from server-info means every module runs', () => {
    useModulesStore.getState().setOff(undefined)
    expect(useModulesStore.getState().off.size).toBe(0)
  })

  it('a page of a module that is not enabled says so plainly, never an error', () => {
    useModulesStore.getState().setOff(['gitpublish'])
    renderIntel(
      <RequirePermission view={gitPublicationView}>
        <p>Publication screen</p>
      </RequirePermission>,
    )
    expect(
      screen.getByText(
        'Push commits, open pull requests and merge through approved Git targets',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/not enabled on this installation/i)).toBeNull()
    expect(screen.queryByText('Publication screen')).toBeNull()
  })

  // The notice stands in for the whole view, so it carries the page's one h1. On an installation
  // without the communication plane, the five communication pages had none (accessibility run).
  it('a page of a module that is not enabled keeps its one heading', () => {
    useModulesStore.getState().setOff(['gitpublish'])
    renderIntel(
      <RequirePermission view={gitPublicationView}>
        <p>Publication screen</p>
      </RequirePermission>,
    )
    const headings = screen.getAllByRole('heading', { level: 1 })
    expect(headings).toHaveLength(1)
    expect(headings[0]).toHaveTextContent('Git publication')
  })

  it('a permitted page brings its own heading; the gate adds none', () => {
    useModulesStore.getState().setOff(undefined)
    renderIntel(
      <RequirePermission view={gitPublicationView}>
        <p>Publication screen</p>
      </RequirePermission>,
    )
    expect(screen.getByText('Publication screen')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 1 })).toBeNull()
  })

  it('an administrator turns the module on from its page (EU)', async () => {
    const settings = await import('@/features/settings/modules-settings')
    const { modulesApi, modulesKey } = settings
    vi.spyOn(modulesApi, 'get').mockResolvedValue({
      modules: [
        {
          name: 'sessions',
          selected: true,
          running: true,
          applies_live: false,
          always_on: true,
        },
        {
          name: 'consoleviews',
          selected: true,
          running: true,
          applies_live: false,
        },
        {
          name: 'gitpublish',
          selected: false,
          running: false,
          applies_live: false,
        },
      ],
      running_sessions: 0,
    })
    const select = vi.spyOn(modulesApi, 'select').mockResolvedValue({
      running_sessions: 0,
      modules: [],
      restarting: false,
    })
    auth.isSuperadmin = true
    useModulesStore.getState().setOff(['gitpublish'])
    // The button comes after a lazy page and the page's read of the modules. Polled against
    // findBy's 5 s clock, a starved runner fired that deadline before the read's answer
    // reached the page. The read is answered before the page opens, and the render is
    // awaited where React settles it, so no clock decides.
    const client = clientAtEdition('community')
    client.setQueryDefaults(modulesKey, { gcTime: Infinity })
    client.setQueryData(modulesKey, await modulesApi.get())
    await act(async () => {
      renderIntel(
        <RequirePermission view={gitPublicationView}>
          <p>Publication screen</p>
        </RequirePermission>,
        { queryClient: client },
      )
    })
    await userEvent.click(screen.getByRole('button', { name: 'Turn on' }))
    await waitFor(() =>
      expect(select).toHaveBeenCalledWith(['consoleviews', 'gitpublish']),
    )
  })

  it('the same page renders when its module runs', () => {
    renderIntel(
      <RequirePermission view={gitPublicationView}>
        <p>Publication screen</p>
      </RequirePermission>,
    )
    expect(screen.getByText('Publication screen')).toBeInTheDocument()
  })
})
