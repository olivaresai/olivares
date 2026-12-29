// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE CURRENT LINK PER SURFACE, WITH THE REAL ROUTER. TanStack's Link marks itself
// `aria-current="page"` wherever its path matches the address, after the props it is given,
// so a place of the left navigation or a member of the row above a page must hold the router
// to the exact address. Without that, Now (`/`) is current on every page and Settings under
// License. A mocked Link cannot show this; these routes are real.
import { clientAtEdition } from '@/test/edition-tree'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, testUserPrincipal } from '@/test/intel'

vi.mock('./scope-switcher', () => ({ ScopeSwitcher: () => null }))

import { FEATURE_VIEWS } from '@/features/registry'
import { SETTINGS_UTILITY } from '@/features/navigation/model'
import { DestinationSections } from './destination-sections'
import { Sidebar } from './sidebar'

afterEach(cleanup)

async function currentAt(address: string) {
  const root = createRootRoute({
    component: () => (
      <>
        <Sidebar />
        <DestinationSections />
        <Outlet />
      </>
    ),
  })
  const paths = new Set([
    ...FEATURE_VIEWS.map((v) => v.path),
    SETTINGS_UTILITY.path,
  ])
  const router = createRouter({
    routeTree: root.addChildren(
      [...paths].map((path) =>
        createRoute({
          getParentRoute: () => root,
          path,
          component: () => null,
        }),
      ),
    ),
    history: createMemoryHistory({ initialEntries: [address] }),
  })
  // A superadmin who may open every page, through renderIntel's own auth.
  renderIntel(<RouterProvider router={router} />, {
    queryClient: clientAtEdition('engineer'),
    auth: {
      isSuperadmin: true,
      principal: { ...testUserPrincipal('u-1', 1), superadmin: true },
      activeTenant: null,
    },
  })
  await screen.findByRole('navigation', { name: 'Main navigation' })
  const marked = (selector: string) =>
    [...document.querySelectorAll(`${selector} [aria-current="page"]`)].map(
      (a) =>
        a.getAttribute('data-place') ?? a.getAttribute('href') ?? a.textContent,
    )
  return {
    places: marked('[data-slot="sidebar"]'),
    // The bar is one surface: the place's name, then the row of its other pages.
    row: marked(
      ':is([data-slot="topbar-title"], [data-slot="destination-sections"])',
    ),
  }
}

const recordings = FEATURE_VIEWS.some((v) => v.id === 'recordings')

type Row = [address: string, places: string[], row: string[]]
/** The row of a page where this console registers it, else the row of a Community page of
 * the same kind: the export withholds the edition folders, and each rule holds for every
 * page of its kind. */
const rowFor = (id: string, held: Row, community: Row): Row =>
  FEATURE_VIEWS.some((v) => v.id === id) ? held : community

describe('the router marks no second current link', () => {
  it.each([
    ['/now', ['now'], []],
    // The inbox is a door into the one Communications room: the room's row is the current one.
    // In Community, the source bindings door into AI tools.
    rowFor(
      'communicationsInbox',
      ['/communications/inbox', ['sessions'], ['/communications']],
      ['/provider-bindings', ['tools'], ['/agent-tools']],
    ),
    // Source diff sits under the row's More: the row marks no link, the menu marks it. In
    // Community, Git publication.
    rowFor(
      'sourceDiff',
      ['/console/sources/diff', ['sessions'], []],
      ['/git-publication', ['sessions'], []],
    ),
    // A door folded into a room marks the room's place and, in its row, the room.
    ['/provider-profiles', ['tools'], ['/agent-tools']],
    ['/provider-accounts', ['tools'], ['/agent-tools']],
    // /mcp-servers now lands on MCP & skills' Servers tab. In Community, a page of the same
    // places: Providers, Resources.
    rowFor(
      'capabilities',
      ['/capabilities', ['tools'], ['/capabilities']],
      ['/providers', ['tools'], ['/providers']],
    ),
    rowFor(
      'inventory',
      ['/inventory', ['files'], ['/inventory']],
      ['/estate', ['files'], ['/estate']],
    ),
    // A deep-link detail reads as its parent's page (Recordings is a Business page).
    [
      '/session-viewer/s-1',
      recordings ? ['sessions'] : [],
      recordings ? ['/recordings'] : [],
    ],
    ['/audit', ['activity'], ['/audit']],
    rowFor(
      'evals',
      ['/evals', ['activity'], ['/evals']],
      ['/logs', ['activity'], ['/logs']],
    ),
    ['/permissions?tab=approvals', ['rules'], ['/permissions?tab=approvals']],
    // The bare page opens on the queue; another section of it is Permissions.
    ['/permissions', ['rules'], ['/permissions?tab=approvals']],
    ['/permissions?tab=identities', ['rules'], ['/permissions?tab=policies']],
    // Sessions has pages of its own: the bar's title is the list, its row the others.
    ['/sessions', ['sessions'], ['/sessions']],
    // An open session owns the bar: the place's row steps aside ( S7), and the column
    // still marks Sessions.
    ['/sessions?session=s-1', ['sessions'], []],
    // Settings replaces the places with its sections: the open section is the one current
    // link of the column, and no row is drawn. The bar's Settings is the way back from any
    // section but the one it opens.
    ['/settings', ['General'], ['/settings']],
    ['/settings?section=edition', ['Edition'], []],
  ])('at %s', async (address, places, row) => {
    const current = await currentAt(address)
    expect(current.places).toEqual(places)
    expect(current.row).toEqual(row)
  })
})
