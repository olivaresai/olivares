// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// One document title per page (WCAG 2.4.2): tabs, history and a screen reader's page
// announcement name the page, as "<Page> · Olivares AI". Until every route kept
// index.html's one title.
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { act, render, waitFor } from '@testing-library/react'
import i18n from 'i18next'
import { afterEach, describe, expect, it } from 'vitest'
import { routeTree } from '@/app/routes'
import { BUSINESS_BUILD } from '@/features/business-build'
import type { ViewGate } from '@/features/navigation/model'
import { settingsPlace, sidebarPlaces } from '@/features/navigation/places'
import { FEATURE_VIEWS, ROUTE_ALIASES } from '@/features/registry'
import census from '@/features/route-census.json'
import { EDITION_NAMES, type PaidEdition } from '@/components/ui/edition-note'
// The title's root-closure import registers this dictionary too; the census reads it loaded.
import '@/features/operations/i18n'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import {
  pageLabel,
  setAttentionCount,
  topBarLabel,
  setPageTitle,
  useDocumentTitle,
} from './document-title'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

function DocumentTitle({ server }: { server?: string }) {
  useDocumentTitle(server)
  return null
}

const t = i18n.t.bind(i18n)

afterEach(() => setAttentionCount(0))
const title = (path: string) => `${pageLabel(t, path, {})} · Olivares AI`

describe('the document title of every census route', () => {
  // A Community build does not mount the Business paths: each answers one "Part of
  // Business" notice, so its title is that notice's, shared on purpose. Nor does a console
  // mount the page of an edition folder it does not hold (route-census.json edition_paths):
  // its bookmark answers that edition's line, titled as the line is (below).
  // The root only selects a start page; it has no page title of its own.
  const editionPaths = Object.keys(census.edition_paths)
  const mounted = census.paths
    .filter(
      (p) =>
        p !== '/' &&
        (BUSINESS_BUILD || !census.business_paths.includes(p)) &&
        (!editionPaths.includes(p) || FEATURE_VIEWS.some((v) => v.path === p)),
    )
    .map((p) => p.replace(/\$\w+/g, 'sample'))

  // A Business console serves /deploy as the one leaf of its Deployment area: the area page
  // and the leaf are both "Deployment".
  // A retired address with no page of its own reads as where it lands (/mcp-servers as MCP &
  // skills,): its title is its target's, so it is not a second page to tell apart.
  const redirectsOnly = new Set(
    ROUTE_ALIASES.filter((a) => !a.from.startsWith('/areas/')).map(
      (a) => a.from,
    ),
  )
  // An area directory named like the place it redirects to is that place (/areas/work-communications
  // opens /work, "Work"): the same page, not a second one to tell apart.
  const namedLikeLanding = new Set(
    ROUTE_ALIASES.filter((a) => title(a.from) === title(a.to)).map(
      (a) => a.from,
    ),
  )
  // A door reads as the room it opens (/provider-profiles as /agent-tools):
  // the same page, not a second one to tell apart.
  const doors = new Set(
    FEATURE_VIEWS.filter((v) => v.doorTo).map((v) => v.path),
  )
  const titled = mounted.filter(
    (p) =>
      !(BUSINESS_BUILD && p === '/deploy') &&
      !redirectsOnly.has(p) &&
      !namedLikeLanding.has(p) &&
      !doors.has(p),
  )

  it('is unique per mounted route', () => {
    expect(mounted.length).toBeGreaterThan(0)
    const byTitle = new Map<string, string[]>()
    for (const path of titled)
      byTitle.set(title(path), [...(byTitle.get(title(path)) ?? []), path])
    const shared = [...byTitle].filter(([, paths]) => paths.length > 1)
    expect(shared).toEqual([])
    expect(byTitle.size).toBe(titled.length)
  })

  // The accepted duplicate above: when /deploy is retitled this fails, and the exclusion goes.
  it.runIf(BUSINESS_BUILD)(
    'titles the one-leaf Deployment area and its leaf alike',
    () => {
      expect(title('/deploy')).toBe(title('/areas/deployment'))
    },
  )

  it('names the page, never the bare brand', () => {
    expect(mounted.filter((p) => pageLabel(t, p, {}) === '')).toEqual([])
  })

  it('names no mounted route as not found', () => {
    const notFound = t('errors:notFound.title')
    expect(mounted.filter((p) => pageLabel(t, p, {}) === notFound)).toEqual([])
  })

  // An edition page is its own page where this console mounts it, and its edition's line
  // where it does not, even under the address of a page it mounts (/sessions/cockpit).
  it('titles each edition page by its page where it is mounted, else by its edition', () => {
    const editions = census.edition_paths as Record<string, PaidEdition>
    for (const [path, edition] of Object.entries(editions)) {
      const line = t('common:edition.note.tag', {
        edition: EDITION_NAMES[edition],
      })
      expect(pageLabel(t, path, {}) === line, path).toBe(
        !FEATURE_VIEWS.some((v) => v.path === path),
      )
    }
  })

  it('reads the place label the top bar shows', () => {
    expect(title('/sessions')).toBe('Sessions · Olivares AI')
    expect(title('/killswitch')).toBe('Kill switch · Olivares AI')
    expect(title('/settings')).toBe('Settings · Olivares AI')
    expect(title('/login')).toBe('Sign in · Olivares AI')
    expect(title('/login/')).toBe('Sign in · Olivares AI')
    expect(title('/now')).toBe('Overview · Olivares AI')
    expect(pageLabel(t, '/', {})).toBe('')
  })

  // The place you click is the place you land on. Every sidebar link opens a page whose top
  // bar and tab title read the sidebar's own word, for whoever opens it: a fresh install has
  // no Security or Health module, so its Security and Operations links open other pages.
  // Usage holds pages of higher editions only: a console without the edition folders has
  // nine places.
  const gates: [string, ViewGate][] = [
    ['may open everything', () => true],
    ['is on a fresh install', (v) => !['security', 'health'].includes(v.id)],
  ]
  it.each(gates)(
    'names the page each sidebar place opens by the place for a person who %s',
    (_who, gate) => {
      const places = sidebarPlaces(gate)
      expect(places).toHaveLength(HOLDS_EDITION_FOLDERS ? 10 : 9)
      const wrong = [...places, settingsPlace()]
        .map((p) => ({
          place: p.id,
          shown: pageLabel(t, p.path, p.search ?? {}, gate),
          sidebar: t(`nav:places.${p.id}`),
        }))
        .filter((p) => p.shown !== p.sidebar)
      expect(wrong).toEqual([])
    },
  )

  // The top bar names the place and the page's heading names the page (the lead page's
  // heading too), so "AI tools" is never under a top bar reading "AI tools".
  it('names in the top bar the place of every page, and the page in the tab', () => {
    const bar = (path: string) => topBarLabel(t, path)
    // A page of Tools that does not lead it: Models, or Providers where the tree withholds
    // the models folder.
    const [page, name] = FEATURE_VIEWS.some((v) => v.id === 'models')
      ? ['/models', 'Models']
      : ['/providers', 'Providers']
    expect(bar('/agent-tools')).toBe('Tools')
    expect(bar(page)).toBe('Tools')
    // A work page (Sessions) has its place's name too, whatever its list has read so far.
    expect(bar('/sessions')).toBe('Sessions')
    expect(bar('/agentops')).toBe('Sessions')
    expect(bar('/backups')).toBe('Operations')
    expect(bar('/now')).toBe('Overview')
    expect(bar('/permissions')).toBe('Rules')
    expect(bar('/settings')).toBe('Settings')
    // An address in no place is named by its heading alone (a 404, a Business notice).
    expect(bar('/no-such-page')).toBe('')
    expect(title(page)).toBe(`${name} · Olivares AI`)
  })

  // A door mounts its room's screen under its own permission: one page, one
  // name, as its row and its heading say.
  it('names a door by the room it opens', () => {
    expect(title('/agentops')).toBe('Sessions · Olivares AI')
    expect(title('/agentops')).toBe(title('/sessions'))
    for (const door of [
      '/provider-profiles',
      '/provider-bindings',
      '/provider-accounts',
    ])
      expect(title(door)).toBe(title('/agent-tools'))
    for (const door of [
      '/communications/inbox',
      '/communications/new',
      '/communications/handoffs',
      '/communications/administration',
    ])
      expect(title(door)).toBe(title('/communications'))
    // Where the room is closed to the person, the door is the page Tools opens.
    const roomClosed: ViewGate = (v) =>
      !['agent-tools', 'providers'].includes(v.id)
    expect(pageLabel(t, '/provider-profiles', {}, roomClosed)).toBe('Tools')
  })

  // The approval queue is the Rules place of the Estate top bar (APPROVALS_SECTION).
  it('names a section address by its place', () => {
    expect(pageLabel(t, '/permissions', { tab: 'approvals' })).toBe('Rules')
  })

  it.skipIf(BUSINESS_BUILD)('names a Business bookmark in Community', () => {
    expect(title('/tenants')).toBe('Part of Business · Olivares AI')
  })
})

describe('useDocumentTitle', () => {
  function mount(path: string, server?: string) {
    const root = createRootRoute({
      component: () => (
        <>
          <DocumentTitle server={server} />
          <Outlet />
        </>
      ),
    })
    const page = (path: string) =>
      createRoute({ getParentRoute: () => root, path, component: () => null })
    const router = createRouter({
      routeTree: root.addChildren([page('/login'), page('/status-page')]),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    render(<RouterProvider router={router} />)
    return router
  }

  // A bookmark of an edition page this console does not mount: its heading names the
  // edition that holds the page (app/pages/not-found.tsx), and so does its title, never
  // "Page not found".
  it('names an edition page it does not mount by the edition that holds it', async () => {
    mount('/access-map')
    await waitFor(() =>
      expect(document.title).toBe('Part of Olivares AI Engineer · Olivares AI'),
    )
    expect(census.edition_paths).toHaveProperty('/access-map', 'engineer')
  })

  it('follows navigation and names a 404 as not found', async () => {
    setPageTitle('Before · Olivares AI')
    const router = mount('/login')
    await waitFor(() => expect(document.title).toBe('Sign in · Olivares AI'))
    await act(() => router.navigate({ to: '/audit/nothing-here' as never }))
    await waitFor(() =>
      expect(document.title).toBe('Page not found · Olivares AI'),
    )
  })

  it('names the server between the page and the product, where it has a title', async () => {
    mount('/login', 'Production, Frankfurt')
    await waitFor(() =>
      expect(document.title).toBe(
        'Sign in · Production, Frankfurt · Olivares AI',
      ),
    )
  })

  // A public page's title is a foundation word (auth:publicPages), so it never waits for the
  // page's chunk nor shows a raw key meanwhile: the public status page measured
  // "statusPage.title · Olivares AI" on the real binary while its title read `health:`.
  it('names a public page before its chunk has registered any words', async () => {
    for (const code of LANGUAGE_CODES)
      i18n.removeResourceBundle(code, 'operations')
    mount('/status-page')
    await waitFor(() =>
      expect(document.title).toBe('Public status page · Olivares AI'),
    )
  })

  it('is mounted by the console root route', async () => {
    setPageTitle('Before · Olivares AI')
    const router = createRouter({
      routeTree,
      history: createMemoryHistory({ initialEntries: ['/no-such-page'] }),
    })
    render(<RouterProvider router={router} />)
    await waitFor(() =>
      expect(document.title).toBe('Page not found · Olivares AI'),
    )
  })

  it('keeps the attention count in front of the page title', () => {
    setPageTitle('Sessions · Olivares AI')
    setAttentionCount(2)
    expect(document.title).toBe('(2) Sessions · Olivares AI')
    setPageTitle('Audit · Olivares AI')
    expect(document.title).toBe('(2) Audit · Olivares AI')
    setAttentionCount(0)
    expect(document.title).toBe('Audit · Olivares AI')
  })
})
