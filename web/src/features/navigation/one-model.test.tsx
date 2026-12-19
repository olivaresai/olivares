// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE NAVIGATION MODEL, AS THE PERSON SEES IT. Each view sits in one place of the left
// navigation (features/navigation/places.ts), and every surface that shows where a page is
// says the same thing: the place the sidebar marks and the row of pages above it. The first
// job (the four journeys) is reachable from the first screen: a place, or a page in that
// place's row, or Settings and its row.
import { cleanup } from '@testing-library/react'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel } from '@/test/intel'
import { clientAtEdition } from '@/test/edition-tree'
import type { Edition } from '@/components/ui/edition-note'

const routerState = vi.hoisted(() => ({
  pathname: '/now',
  search: {} as Record<string, unknown>,
}))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select?: (s: {
      location: { pathname: string; search: Record<string, unknown> }
    }) => unknown
  } = {}) =>
    select
      ? select({
          location: {
            pathname: routerState.pathname,
            search: routerState.search,
          },
        })
      : '',
  useNavigate: () => () => undefined,
  Link: ({
    children,
    to,
    search,
    activeProps,
    activeOptions,
    ...props
  }: ComponentProps<'a'> & {
    to?: string
    search?: Record<string, string>
    activeProps?: Record<string, string>
    activeOptions?: { exact?: boolean }
  }) => {
    void activeOptions
    const active =
      routerState.pathname === to &&
      Object.entries(search ?? {}).every(
        ([k, v]) => routerState.search[k] === v,
      )
    const href = search ? `${to}?${new URLSearchParams(search)}` : to
    return (
      <a href={href} {...props} {...(active ? activeProps : {})}>
        {children}
      </a>
    )
  },
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    grants: [],
    isSuperadmin: true,
    principal: { superadmin: true, grants: [] },
    activeTenant: null,
    setActiveTenant: () => {},
  }),
}))

vi.mock('@/components/layout/scope-switcher', () => ({
  ScopeSwitcher: () => null,
}))
vi.mock('@/components/layout/use-session-rail', () => ({
  useSessionRail: () => ({
    sessionCounts: { needsYou: 0, live: 0, running: 0, open: 0 },
    groups: [],
  }),
}))
vi.mock('@/features/governance/use-pending-approvals', async (actual) => ({
  ...(await actual<object>()),
  usePendingApprovals: () => ({ query: { data: undefined } }),
}))

import { FEATURE_VIEWS, type FeatureView } from '@/features/registry'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-tree'
import { SETTINGS_UTILITY, isListed, permissionGate } from './model'
import { JOURNEYS, stepHref } from './journeys'
import { placeOfView } from './places'
import { DestinationSections } from '@/components/layout/destination-sections'
import { Sidebar } from '@/components/layout/sidebar'
import { usePreferencesStore } from '@/stores/preferences'

// What the first screen offers with More open: a new person's fold is sidebar.test.tsx's.
beforeEach(() => usePreferencesStore.setState({ navAll: true }))
afterEach(() => {
  cleanup()
  routerState.pathname = '/now'
  routerState.search = {}
})

const allowAll = permissionGate(() => true)

/** What the top bar and the strip show at an address, for a principal who may open all. */
/** The places and the strip a person sees at `href`. `edition` is the licence server-info has
 * answered; without it the licence is pending and everything above Community stays closed. */
function shownAt(href: string, edition?: Edition) {
  const url = new URL(href, 'http://console.invalid')
  routerState.pathname = url.pathname
  routerState.search = Object.fromEntries(url.searchParams)
  const { container } = renderIntel(
    <>
      <Sidebar />
      <DestinationSections />
    </>,
    edition ? { queryClient: clientAtEdition(edition) } : undefined,
  )
  const strip = [
    ...container.querySelectorAll<HTMLAnchorElement>(
      '[data-slot="destination-sections"] a',
    ),
  ].map((a) => a.getAttribute('href') ?? '')
  const rows = [
    ...container.querySelectorAll<HTMLAnchorElement>('a[data-place]'),
  ]
  const marked = rows
    .filter((a) => a.getAttribute('aria-current') === 'page')
    .map((a) => a.getAttribute('href') ?? '')
  const result = {
    settings: !!container.querySelector('[data-slot="settings-navigation"]'),
    rows: rows.map((a) => a.getAttribute('href') ?? ''),
    strip,
    marked,
  }
  cleanup()
  return result
}

const placeOf = placeOfView
const viewAt = (path: string) => FEATURE_VIEWS.find((v) => v.path === path)

/** Every address the first screen offers: its places, Settings, and the strip each of
 *  those opens on. */
function offeredFromFirstScreen(edition?: Edition): Set<string> {
  const { rows } = shownAt('/now', edition)
  const offered = new Set(rows)
  for (const start of [...rows, SETTINGS_UTILITY.path]) {
    offered.add(start)
    for (const href of shownAt(start, edition).strip) offered.add(href)
  }
  // A door folds into its room (`doorTo`): the room opens it (: AI tools' tool menu
  // opens the provider profile, binding and account pages).
  for (const v of FEATURE_VIEWS) {
    const room = v.doorTo && FEATURE_VIEWS.find((r) => r.id === v.doorTo)
    if (room && offered.has(room.path)) offered.add(v.path)
  }
  return offered
}

describe('the first screen', () => {
  it('offers every step of the four journeys: a place, its strip, or Settings', () => {
    const offered = offeredFromFirstScreen()
    const missing = Object.entries(JOURNEYS).flatMap(([journey, steps]) =>
      steps
        .map((step) => stepHref(step))
        .filter((href) => !offered.has(href))
        .map((href) => `${journey}: ${href}`),
    )
    expect(missing).toEqual([])
  })

  it('names the places and only the places, on a new installation and any other', () => {
    expect(shownAt('/now', 'business').rows).toEqual([
      '/now',
      '/sessions',
      '/workspace',
      '/agent-tools',
      '/permissions?tab=approvals',
      // Usage leads with the accounts and today, before Business's FinOps. Without the
      // edition folders there is no Usage place, and Security opens on the Community
      // posture page, at the address of the Engineer one.
      ...(HOLDS_EDITION_FOLDERS ? ['/usage'] : []),
      '/audit',
      '/identity',
      '/security',
      '/operations',
      '/settings',
    ])
    // A tool, a key or a local model, a session, its approval, stop and resume, history.
    const offered = offeredFromFirstScreen('business')
    for (const step of [
      ...JOURNEYS.firstHour,
      ...JOURNEYS.sessions,
      ...JOURNEYS.approvals,
    ])
      expect(offered).toContain(stepHref(step))
    // The rest of the product is in its places' rows, not in a second list of places.
    expect(shownAt('/now', 'business').rows).not.toContain('/model-operations')
  })
})

describe('every page sits in one place', () => {
  const listed = FEATURE_VIEWS.filter(
    (v) => v.navigation.kind === 'feature' && isListed(v, allowAll),
  )

  it('lists only pages of its own place in the strip above it', () => {
    const strays = listed.flatMap((v) =>
      shownAt(v.path, 'business')
        .strip.filter((href) => href !== SETTINGS_UTILITY.path)
        .map((href) => viewAt(href))
        .filter(
          (member): member is FeatureView =>
            !!member && placeOf(member) !== placeOf(v),
        )
        .map(
          (member) =>
            `${v.path} (${placeOf(v)}) lists ${member.path} (${placeOf(member)})`,
        ),
    )
    expect(strays).toEqual([])
  })

  it('marks exactly one place, the one that holds the page', () => {
    const wrong = listed.flatMap((v) => {
      const shown = shownAt(v.path, 'business')
      const { marked } = shown
      if (placeOf(v) === 'settings' && shown.settings) return []
      const at = marked.map((href) => href.split('?')[0])
      const place =
        at.length === 1 && at[0] !== SETTINGS_UTILITY.path
          ? viewAt(at[0])
          : null
      if (place && placeOf(place) === placeOf(v)) return []
      if (at[0] === SETTINGS_UTILITY.path && placeOf(v) === 'settings')
        return []
      return [
        `${v.path} (${placeOf(v)}) marks ${marked.join(', ') || 'nothing'}`,
      ]
    })
    // A floor, not a count: doors folded into their room (`doorTo`) are not listed.
    expect(listed.length).toBeGreaterThan(HOLDS_EDITION_FOLDERS ? 40 : 15)
    expect(wrong).toEqual([])
  })
})
