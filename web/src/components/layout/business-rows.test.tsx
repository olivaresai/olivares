// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE CLOSED ROWS IN THE SHELL: after the page's own content, on the page the list names,
// one link per row that names its edition whole, for an administrator only, wherever the
// edition held here does not hold the row's (editionCovers). Real routes, as the shell
// renders them. Each case reads a page this tree holds: a Community console withholds the
// pages of the edition folders (Security, Work, Retention, Health, Usage) and registers none
// of the views the module spec places, so the rows those pages and views draw are pinned in
// business-rows.placed.test.tsx, placed with them above Community.
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { FEATURE_VIEWS } from '@/features/registry'
import { PLACED_MODULES } from '@/features/module-spec.gen'
import { useModulesStore } from '@/stores/modules'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { DEFAULT_AUTH, renderIntel } from '@/test/intel'
import { BusinessRows } from './business-rows'

const auth = vi.hoisted(() => ({ superadmin: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ ...DEFAULT_AUTH, isSuperadmin: auth.superadmin }),
}))

// What server-info answers: by default a Community build, which holds Community only.
const server = vi.hoisted(() => ({
  answer: { isSuccess: false, data: undefined } as {
    isSuccess: boolean
    data?: Record<string, unknown>
  },
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => server.answer,
}))
const answers = (data: Record<string, unknown>) => {
  server.answer = { isSuccess: true, data }
}

beforeEach(() => {
  auth.superadmin = true
  answers({ edition: 'community', license: { status: 'none' } })
})
afterEach(cleanup)

const pathOf = (id: string) => FEATURE_VIEWS.find((v) => v.id === id)!.path

/** The page whose own rows the cases read, its Business rows, and the edition of every closed
 * row it draws, in order: Security where this tree holds the edition folders; a Community
 * console withholds that page, and Operations has its own two Business rows and one Engineer
 * row, Health and Eventing being views of a folder placed at Engineer. */
const OWN = HOLDS_EDITION_FOLDERS
  ? {
      page: 'security',
      rows: [
        'Compliance frameworks and evidence Olivares AI Business',
        'Red team runs and scoring Olivares AI Business',
      ],
      editions: ['Business', 'Business'],
    }
  : {
      page: 'operations',
      rows: [
        'Deploy agents to other hosts Olivares AI Business',
        'Data residency and tenants Olivares AI Business',
      ],
      editions: ['Business', 'Business', 'Engineer'],
    }

async function at(address: string) {
  const root = createRootRoute({
    component: () => (
      <>
        <Outlet />
        <BusinessRows />
      </>
    ),
  })
  const router = createRouter({
    routeTree: root.addChildren(
      [...new Set(FEATURE_VIEWS.map((v) => v.path))].map((path) =>
        createRoute({
          getParentRoute: () => root,
          path,
          component: () => <p>page content</p>,
        }),
      ),
    ),
    history: createMemoryHistory({ initialEntries: [address] }),
  })
  renderIntel(<RouterProvider router={router} />)
  await router.load()
}

/** The ghost «See editions» each row ends with ( V27): the way on, not a row of its own.*/
const isSeeEditions = (link: HTMLElement) =>
  link.getAttribute('href') === '/settings?section=edition' &&
  link.textContent === 'See editions'

describe('closed rows (Community)', () => {
  it('follow the page content of their page, each a link naming its edition whole', async () => {
    await at(pathOf(OWN.page))
    const page = await screen.findByText('page content')
    const rows = OWN.rows.map((name) => screen.getByRole('link', { name }))
    expect(screen.getAllByRole('link', { name: /Business/ })).toEqual(rows)
    for (const row of rows) {
      expect(row.getAttribute('href')).toBe('https://olivares.ai/business')
      expect(
        page.compareDocumentPosition(row) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy()
      expect(row.className).not.toMatch(/accent/)
    }
  })

  // CONCEPT §3.2 (area 4954 row V4): inside a Community page what a higher edition adds is a
  // dashed row, quiet and apart from the page's own content, not a closed list under a rule.
  it('draw each row with a dashed border of its own', async () => {
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    const list = document.querySelector('[data-slot="business-rows"]')!
    expect(list.className).not.toMatch(/border-t\b/)
    const items = Array.from(list.querySelectorAll('li'))
    expect(items.length).toBeGreaterThan(0)
    for (const item of items) {
      expect(item).toHaveClass('border', 'border-dashed', 'border-border')
      expect(item.className).not.toMatch(/border-b\b/)
    }
  })

  // Area 4954 row V4: each row reads «<edition> adds: <what>» («Business adds:» on a Business row).
  // The words lead the row, beside the link and not inside it, so the link's own name is what it was.
  it('lead each row with «Business adds:», beside the link', async () => {
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    const items = Array.from(
      document.querySelectorAll('[data-slot="business-rows"] li'),
    )
    expect(items).toHaveLength(OWN.editions.length)
    items.forEach((item, i) => {
      expect(item.textContent).toMatch(new RegExp(`^${OWN.editions[i]} adds:`))
      expect(item.querySelector('a')!.textContent).not.toMatch(/adds/)
    })
  })

  // V27 (CONCEPT §3.2, Business row): dashed 1 px, «Business adds: …», and a ghost
  // «See editions» at its end, to the page that compares them (Settings > Edition).
  it('end each row with a ghost See editions, to Settings > Edition', async () => {
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    const items = Array.from(
      document.querySelectorAll('[data-slot="business-rows"] li'),
    ) as HTMLElement[]
    expect(items).toHaveLength(OWN.editions.length)
    for (const item of items) {
      const links = within(item).getAllByRole('link')
      const see = links.at(-1)!
      expect(see).toHaveAccessibleName('See editions')
      expect(see.getAttribute('href')).toBe('/settings?section=edition')
      expect(see.className).toMatch(/bg-transparent/)
      expect(see.className).not.toMatch(/accent/)
    }
  })

  it('never name an edition by half', async () => {
    await at(pathOf(HOLDS_EDITION_FOLDERS ? 'work' : OWN.page))
    await screen.findByText('page content')
    const rows = screen.getAllByRole('link').filter((l) => !isSeeEditions(l))
    for (const link of rows)
      expect(link.textContent).toMatch(/ Olivares AI (Engineer|Business)$/)
  })

  it('draw nothing on a page the list does not name', async () => {
    await at(pathOf(HOLDS_EDITION_FOLDERS ? 'health' : 'backups'))
    await screen.findByText('page content')
    expect(screen.queryByRole('link', { name: /Olivares AI/ })).toBeNull()
  })

  it('show a member nothing: no closed row on any page', async () => {
    auth.superadmin = false
    // Pages that show an administrator rows of their own in the tree that holds them.
    const pages = HOLDS_EDITION_FOLDERS
      ? ['work', 'security', 'retention']
      : ['operations', 'agent-tools', 'audit']
    for (const id of pages) {
      await at(pathOf(id))
      await screen.findByText('page content')
      expect(screen.queryByRole('link', { name: /Olivares AI/ })).toBeNull()
      cleanup()
    }
  })
})

// The build does not decide: the edition the license entitles does (licensed_edition), by
// the engine's own order. Each answer below is a Business build's.
describe('closed rows by the licensed edition', () => {
  const ownRows = () =>
    screen.queryAllByRole('link', { name: / Olivares AI Business$/ })

  it('a Business build with a Business license shows none', async () => {
    answers({
      edition: 'enterprise',
      licensed_edition: 'business',
      license: { status: 'valid' },
    })
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    expect(ownRows()).toEqual([])
  })

  it('a Business build with an Engineer license shows what Business holds', async () => {
    answers({
      edition: 'enterprise',
      licensed_edition: 'engineer',
      license: { status: 'valid' },
    })
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    expect(ownRows()).toHaveLength(2)
  })

  it('a Business build with no license shows what Business holds', async () => {
    answers({
      edition: 'enterprise',
      licensed_edition: 'community',
      license: { status: 'none' },
    })
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    expect(ownRows()).toHaveLength(2)
  })

  it('shows none while server-info has not answered', async () => {
    server.answer = { isSuccess: false, data: undefined }
    await at(pathOf(OWN.page))
    await screen.findByText('page content')
    expect(ownRows()).toEqual([])
  })
})

// THE VIEWS THE MODULE SPEC PLACES (core/modulespec): on the lead page of their place, one
// closed row per edition naming every view it closes there, opening the first: a place
// never grows a row per module. A view that still opens, its stored data readable below
// its edition while its module runs, is no closed row.
describe('closed rows of the views the module spec places', () => {
  afterEach(() => useModulesStore.getState().setOff([]))
  const allOff = () =>
    useModulesStore.getState().setOff(Object.keys(PLACED_MODULES))
  /** The rows that open a page of this console (an edition's own row links outside). */
  const viewRows = () =>
    screen
      .queryAllByRole('link')
      .filter((link) => link.getAttribute('href')?.startsWith('/'))
      .filter((link) => !isSeeEditions(link))
  const rowsAt = async (id: string) => {
    await at(pathOf(id))
    await screen.findByText('page content')
    const names = viewRows().map((link) => link.textContent)
    cleanup()
    return names
  }

  // S2: a work-frame page is one surface down to the status bar; a strip of rows
  // between them is a third bottom band on the work screen. Its rows are in More.
  it('draws no row under a work-frame page', async () => {
    allOff()
    for (const id of ['sessions', 'workspaceDashboard']) {
      await at(pathOf(id))
      await screen.findByText('page content')
      expect(document.querySelector('[data-slot="business-rows"]')).toBeNull()
      cleanup()
    }
    // A document page draws them: Usage, or Operations on a Community console.
    await at(pathOf(HOLDS_EDITION_FOLDERS ? 'usage' : 'operations'))
    await screen.findByText('page content')
    expect(document.querySelector('[data-slot="business-rows"]')).not.toBeNull()
  })

  // The one open read of every edition (the proof of origin of the running binary) is no
  // closed row where its page is listed. The Security page of a Community console is the
  // posture of the installation.
  it('draw no row for the proof of origin, an open read of every edition', async () => {
    const names = await rowsAt(
      HOLDS_EDITION_FOLDERS ? 'security' : 'securityPosture',
    )
    expect(
      names.filter((name) => /Supply chain|Attestation/i.test(name ?? '')),
    ).toEqual([])
  })

  it('show a member none of them', async () => {
    auth.superadmin = false
    allOff()
    expect(await rowsAt('audit')).toEqual([])
    expect(await rowsAt('agent-tools')).toEqual([])
  })
})
