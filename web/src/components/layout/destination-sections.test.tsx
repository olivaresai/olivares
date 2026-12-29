// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TITLE AND THE ROW OF A PLACE: its name once, then at most five of its pages and one More
// menu for the rest. Real routes, so the router's own current link is what the test reads.
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  PageActionsProvider,
  ShellHeaderSlot,
} from '@/components/ui/page-actions'
import { PageHeader } from '@/components/ui/page-header'
import { TooltipProvider } from '@/components/ui/tooltip'
import i18n from '@/lib/i18n'
import { renderIntel } from '@/test/intel'
import { withEveryLanguage } from '@/test/languages'

const auth = vi.hoisted(() => ({ superadmin: true }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: () => true,
    grants: [],
    isSuperadmin: auth.superadmin,
    principal: { superadmin: auth.superadmin, grants: [] },
    activeTenant: null,
    setActiveTenant: () => {},
  }),
}))

// What server-info answers: by default nothing yet, and a pending licence is closed; the cases
// that read a place's pages set the answer of a licence that holds them, the closed rows below
// a Community build's.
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

import {
  HOLDS_EDITION_FOLDERS,
  serverInfoWithLicense,
} from '@/test/edition-tree'
import { SETTINGS_UTILITY } from '@/features/navigation/model'
import { PLACED_MODULES } from '@/features/module-spec.gen'
import { FEATURE_VIEWS } from '@/features/registry'
import { SessionsListHeader } from '@/features/sessions/list-header'
import { useModulesStore } from '@/stores/modules'
import { DestinationSections } from './destination-sections'
import { pagesThatFit } from './row-fit'

withEveryLanguage()

afterEach(() => {
  cleanup()
  auth.superadmin = true
  server.answer = { isSuccess: false, data: undefined }
  useModulesStore.getState().setOff([])
})

/** The licence has answered at the highest paid edition: every page of a place is open. */
const licensed = () => {
  server.answer = { isSuccess: true, data: serverInfoWithLicense('business') }
}

const pathOf = (id: string) => FEATURE_VIEWS.find((v) => v.id === id)!.path

async function at(address: string, page: ReactNode = null) {
  const root = createRootRoute({
    component: () => (
      <TooltipProvider>
        <PageActionsProvider shell>
          <DestinationSections />
          <ShellHeaderSlot part="actions" />
          {page}
          <Outlet />
        </PageActionsProvider>
      </TooltipProvider>
    ),
  })
  const paths = new Set([
    ...FEATURE_VIEWS.map((v) => v.path),
    SETTINGS_UTILITY.path,
    '/areas/observation',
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
  renderIntel(<RouterProvider router={router} />)
  await router.load()
}

const hrefs = (links: HTMLElement[]) => links.map((a) => a.getAttribute('href'))

async function openWithKeyboard(button: HTMLElement) {
  button.focus()
  act(() => {
    fireEvent.keyDown(button, { key: 'Enter' })
  })
  return screen.findByRole('menu')
}

describe('the row above a page', () => {
  it('draws at most five pages of the place and one More menu with the rest, in place order', async () => {
    licensed()
    await at('/audit')
    const row = await screen.findByRole('navigation', { name: 'Audit' })
    // A Community console holds two pages of Audit: the others are pages of edition folders.
    expect(hrefs(within(row).getAllByRole('link'))).toEqual(
      (HOLDS_EDITION_FOLDERS
        ? ['audit', 'accessMap', 'logs', 'evals']
        : ['audit', 'logs']
      ).map(pathOf),
    )
    // Links, each its own page, drawn as 30 px pills two pixels apart: the current one is
    // filled and takes the full ink at the weight of the others, so none changes its width.
    expect(row).toHaveClass('gap-0.5')
    const current = within(row).getByRole('link', { current: 'page' })
    expect(current).toHaveClass(
      'h-7.5',
      'text-text-3',
      'aria-[current=page]:bg-active',
      'aria-[current=page]:text-text',
      'focus-ring',
    )
    expect(current.className).not.toMatch(/font-(bold|semibold|extrabold)/)
    expect(current.className).toContain('active:bg-[var(--pressed)]')
    if (!HOLDS_EDITION_FOLDERS) {
      // Nothing of Audit is left for a More.
      expect(within(row).queryByRole('button', { name: 'More' })).toBeNull()
      return
    }
    const more = within(row).getByRole('button', { name: 'More' })
    expect(more).toHaveAttribute('aria-haspopup', 'menu')
    const menu = await openWithKeyboard(more)
    expect(hrefs(within(menu).getAllByRole('menuitem'))).toEqual(
      ['observability', 'dashboards', 'retention', 'reach'].map(pathOf),
    )
  })

  it('gives More the name of the open page it holds; arrows move, Escape closes and returns focus', async () => {
    licensed()
    // Retention, the third page under Audit's More, is a page of an edition folder; a
    // Community console's page under a More is Git publication, the one under Sessions'.
    const inMore = HOLDS_EDITION_FOLDERS
      ? { place: 'Audit', id: 'retention', name: 'Retention', index: 2 }
      : {
          place: 'Sessions',
          id: 'gitPublication',
          name: 'Git publication',
          index: 0,
        }
    await at(pathOf(inMore.id))
    const row = await screen.findByRole('navigation', { name: inMore.place })
    expect(row.querySelector('[aria-current="page"]')).toBeNull()
    // What is open is always readable in the row; the button still says that it is More.
    const more = within(row).getByRole('button', {
      name: `${inMore.name}, More`,
    })
    expect(more).toHaveAttribute('data-current', '')
    // Its hidden words are placed inside the row, so a phone's row clips them with the button,
    // and the button does not cover the focus ring of the page before it.
    expect(within(more).getByText(/, More$/)).toHaveClass('sr-only')
    expect(row).toHaveClass('relative')
    expect(more).not.toHaveClass('relative')
    const menu = await openWithKeyboard(more)
    const items = within(menu).getAllByRole('menuitem')
    expect(
      items.filter((i) => i.getAttribute('aria-current') === 'page'),
    ).toEqual([items[inMore.index]])
    act(() => {
      fireEvent.keyDown(document.activeElement!, { key: 'ArrowDown' })
    })
    expect(items).toContain(document.activeElement)
    act(() => {
      fireEvent.keyDown(document.activeElement!, { key: 'Escape' })
    })
    expect(screen.queryByRole('menu')).toBeNull()
    // The menu hands focus back one tick after it unmounts.
    await waitFor(() => expect(document.activeElement).toBe(more))
  })
})

describe('the title of the bar', () => {
  /** The words a person reads in the title: the page's heading is painted only where the bar
   * does not say its name already. */
  const title = () => {
    const el = document.querySelector('[data-slot="topbar-title"]')!
    const h1 = el.querySelector('h1')
    const hidden = el.className.includes('[&_h1]:sr-only')
    return {
      el: el as HTMLElement,
      place: el.querySelector('[data-place-name]')?.textContent,
      heading: h1?.textContent,
      painted: !!h1 && !hidden,
    }
  }
  /** The page as the console draws it: its heading goes to the bar. */
  const page = (name: string) => <PageHeader title={name} />
  const inBar = async (address: string, name: string) => {
    await at(address, page(name))
    await screen.findByRole('heading', { level: 1, name })
  }

  it('is the link to the page of the place’s own name, and says it once', async () => {
    licensed()
    await inBar(pathOf('identity'), 'People')
    const link = within(title().el).getByRole('link', { name: 'People' })
    expect(link).toHaveAttribute('href', pathOf('identity'))
    expect(link).toHaveAttribute('aria-current', 'page')
    expect(title()).toMatchObject({ heading: 'People', painted: false })
    const row = screen.getByRole('navigation', { name: 'People' })
    expect(within(row).queryByRole('link', { name: 'People' })).toBeNull()
    expect(
      within(row).getByRole('link', { name: 'Administration' }),
    ).not.toHaveAttribute('aria-current')
    cleanup()

    // On another page of the place it is the way back, and the row says which one is open.
    await inBar(pathOf('console'), 'Administration')
    expect(
      within(title().el).getByRole('link', { name: 'People' }),
    ).not.toHaveAttribute('aria-current')
    expect(title().painted).toBe(false)
    expect(
      within(screen.getByRole('navigation', { name: 'People' })).getByRole(
        'link',
        { current: 'page' },
      ),
    ).toHaveTextContent('Administration')
  })

  it('is the place’s plain name where its first page has another, which stays in the row', async () => {
    licensed()
    await inBar(pathOf('audit'), 'Ledger')
    expect(title()).toMatchObject({ place: 'Audit', painted: false })
    expect(within(title().el).queryByRole('link')).toBeNull()
    expect(
      within(screen.getByRole('navigation', { name: 'Audit' })).getByRole(
        'link',
        { current: 'page' },
      ),
    ).toHaveTextContent('Ledger')
  })

  it('compares the names as they read: Russian tells Operations from its first page', async () => {
    licensed()
    await i18n.changeLanguage('ru')
    try {
      await inBar(pathOf('operations'), 'Операции')
      expect(title()).toMatchObject({ place: 'Эксплуатация', painted: false })
      expect(
        within(
          screen.getByRole('navigation', { name: 'Эксплуатация' }),
        ).getByRole('link', { current: 'page' }),
      ).toHaveTextContent('Операции')
    } finally {
      await i18n.changeLanguage('en')
    }
  })

  it('adds the page’s heading only where nothing else in the bar says it', async () => {
    licensed()
    // A section of Settings, which the bar draws nowhere else.
    await inBar('/settings', 'Edition')
    expect(title()).toMatchObject({
      place: 'Settings',
      heading: 'Edition',
      painted: true,
    })
    expect(title().el.querySelector('[data-slash]')).toHaveAttribute(
      'aria-hidden',
    )
    expect(
      document.querySelector('[data-slot="destination-sections"]'),
    ).toBeNull()
    cleanup()
    // Overview is its place: one name.
    await inBar('/now', 'Overview')
    expect(title()).toMatchObject({ place: 'Overview', painted: false })
    cleanup()
    // An address in no place has its heading alone.
    await inBar('/areas/observation', 'Observation')
    expect(title()).toMatchObject({ place: undefined, painted: true })
    expect(title().el.querySelector('[data-slash]')).toBeNull()
  })
})

describe('the row on a narrow screen', () => {
  it('draws each page with its icon beside its name', async () => {
    licensed()
    await at('/audit')
    const row = await screen.findByRole('navigation', { name: 'Audit' })
    for (const link of within(row).getAllByRole('link'))
      expect(link.querySelector('svg[data-slot="page-icon"]')).not.toBeNull()
  })

  it('starts at its first page while the current one fits, never scrolled past it', async () => {
    // The phone's row opened scrolled past its first member («ckpit»): a row whose current
    // page fits from its start is drawn from its start.
    const saved = {
      scroll: Object.getOwnPropertyDescriptor(Element.prototype, 'scrollLeft'),
      width: Object.getOwnPropertyDescriptor(Element.prototype, 'clientWidth'),
      rect: Element.prototype.getBoundingClientRect,
    }
    const scrolled = new WeakMap<Element, number>()
    Object.defineProperty(Element.prototype, 'scrollLeft', {
      configurable: true,
      get(this: Element) {
        return scrolled.get(this) ?? 37
      },
      set(this: Element, value: number) {
        scrolled.set(this, value)
      },
    })
    Object.defineProperty(Element.prototype, 'clientWidth', {
      configurable: true,
      get: () => 390,
    })
    Element.prototype.getBoundingClientRect = function (this: Element) {
      const current = this.getAttribute('aria-current') === 'page'
      const left = current ? 100 - 37 : 0
      return { left, width: current ? 80 : 390 } as DOMRect
    }
    try {
      licensed()
      await at('/audit')
      const row = await screen.findByRole('navigation', { name: 'Audit' })
      expect(row.scrollLeft).toBe(0)
    } finally {
      if (saved.scroll)
        Object.defineProperty(Element.prototype, 'scrollLeft', saved.scroll)
      if (saved.width)
        Object.defineProperty(Element.prototype, 'clientWidth', saved.width)
      Element.prototype.getBoundingClientRect = saved.rect
    }
  })
})

describe('a row that does not fit moves its last pages into More', () => {
  it('keeps every page inline while they fit whole, and else as many as fit beside More', () => {
    // Four pages of 100 px, a 76 px More, 2 px apart.
    const four = [100, 100, 100, 100]
    expect(pagesThatFit(four, 406, 76, 2, false)).toBe(4)
    // One pixel short: the last page would be cut, so it leads More.
    expect(pagesThatFit(four, 405, 76, 2, false)).toBe(3)
    // Room for one page beside More: the other three go into it.
    expect(pagesThatFit(four, 200, 76, 2, false)).toBe(1)
    // A place that has a More anyway keeps room for it.
    expect(pagesThatFit(four, 406, 76, 2, true)).toBe(3)
    expect(pagesThatFit(four, 60, 76, 2, true)).toBe(0)
  })

  // Configured resources at 1440 px: the page's four actions left the row's fourth page,
  // Templates, one letter wide. The page that does not fit whole now leads More.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'draws inline only the pages that fit whole, and lists the others first under More',
    async () => {
      const saved = {
        offset: Object.getOwnPropertyDescriptor(
          HTMLElement.prototype,
          'offsetWidth',
        ),
        width: Object.getOwnPropertyDescriptor(
          Element.prototype,
          'clientWidth',
        ),
      }
      Object.defineProperty(HTMLElement.prototype, 'offsetWidth', {
        configurable: true,
        get(this: HTMLElement) {
          if (this.hasAttribute('data-row-more')) return 70
          return this.hasAttribute('data-member') ? 100 : 0
        },
      })
      Object.defineProperty(Element.prototype, 'clientWidth', {
        configurable: true,
        get(this: Element) {
          return this.getAttribute('data-slot') === 'destination-sections'
            ? 330
            : 0
        },
      })
      try {
        licensed()
        await at('/audit')
        const row = await screen.findByRole('navigation', { name: 'Audit' })
        // 330 px: two pages of 100 px beside a 70 px More; the third would be cut.
        await waitFor(() =>
          expect(hrefs(within(row).getAllByRole('link'))).toEqual(
            ['audit', 'accessMap'].map(pathOf),
          ),
        )
        const menu = await openWithKeyboard(
          within(row).getByRole('button', { name: /More/ }),
        )
        expect(
          hrefs(within(menu).getAllByRole('menuitem')).slice(0, 2),
        ).toEqual(['logs', 'evals'].map(pathOf))
      } finally {
        if (saved.offset)
          Object.defineProperty(
            HTMLElement.prototype,
            'offsetWidth',
            saved.offset,
          )
        if (saved.width)
          Object.defineProperty(Element.prototype, 'clientWidth', saved.width)
      }
    },
  )
})

describe('the Sessions place in the shell header', () => {
  it('keeps Work and Channels beside the title, with less-used pages under More', async () => {
    licensed()
    await at(
      '/sessions',
      <SessionsListHeader
        count={0}
        countLabel=""
        views={[]}
        onView={() => {}}
        streamFailed={false}
      />,
    )
    const row = document.querySelector(
      '[data-slot="destination-sections"]',
    ) as HTMLElement
    // The list is the title itself, never a second Sessions in the row.
    const title = document.querySelector(
      '[data-slot="topbar-title"]',
    ) as HTMLElement
    expect(
      within(title).getByRole('link', { name: 'Sessions' }),
    ).toHaveAttribute('href', '/sessions')
    expect(within(row).queryByRole('link', { name: 'Sessions' })).toBeNull()
    if (!HOLDS_EDITION_FOLDERS) {
      // Work and Channels are pages of edition folders: a Community console holds neither,
      // and its less-used page, Git publication, is under More.
      expect(within(row).queryByRole('link', { name: 'Work' })).toBeNull()
      expect(within(row).queryByRole('link', { name: 'Channels' })).toBeNull()
      const menu = await openWithKeyboard(
        within(row).getByRole('button', { name: 'More' }),
      )
      expect(
        within(menu).getByRole('menuitem', { name: 'Git publication' }),
      ).toHaveAttribute('href', '/git-publication')
      return
    }
    expect(within(row).getByRole('link', { name: 'Work' })).toHaveAttribute(
      'href',
      '/work',
    )
    expect(within(row).getByRole('link', { name: 'Channels' })).toHaveAttribute(
      'href',
      '/communications',
    )
    const menu = await openWithKeyboard(
      within(row).getByRole('button', { name: 'More' }),
    )
    expect(
      within(menu).getByRole('menuitem', { name: 'Voice' }),
    ).toHaveAttribute('href', '/voice')
    expect(
      within(menu).getByRole('menuitem', { name: 'Sandbox' }),
    ).toHaveAttribute('href', '/sandbox')
  })
})

// S7 (the shell half of 4939 V1): while a session is open its thread owns the bar, so
// the place's pages step aside; the thread's head then takes the bar (4939).
describe('the Sessions place while a session is open', () => {
  const row = () => document.querySelector('[data-slot="destination-sections"]')

  it('draws no pages of the place while a session is open, and its name leads back to the list', async () => {
    await at('/sessions?session=run:r1&pane=narrative')
    expect(row()).toBeNull()
    const back = screen.getByRole('link', { name: 'Sessions' })
    expect(back).toHaveAttribute('href', '/sessions')
    expect(back).not.toHaveAttribute('aria-current')
    cleanup()
    // The list itself keeps them.
    await at('/sessions')
    expect(row()).not.toBeNull()
    cleanup()
    // A document page keeps its row whatever its address carries.
    await at('/audit?session=run:r1')
    expect(
      await screen.findByRole('navigation', { name: 'Audit' }),
    ).toBeInTheDocument()
  })
})

// S2: what a higher edition adds to a work-frame place (Sessions, Files) is not a strip
// under its surface (business-rows.tsx draws none there): it is the end of the place's More
// menu, one item per closed row, its name then the edition, for a system administrator.
// The closed pages are pages of edition folders: destination-sections.placed.test.tsx, placed
// with them above Community, holds what an administrator is offered; here, that no one else
// is offered any, in every tree.
describe('the closed pages of a work-frame place', () => {
  /** A Community build with every placed module off: each closed row is drawn. */
  const community = () => {
    server.answer = {
      isSuccess: true,
      data: { edition: 'community', license: { status: 'none' } },
    }
    useModulesStore.getState().setOff(Object.keys(PLACED_MODULES))
  }

  it('offers none to anyone else', async () => {
    community()
    auth.superadmin = false
    for (const address of ['/sessions', pathOf('workspaceDashboard')]) {
      await at(address)
      // The place's own More, where it has one, holds its pages and nothing closed.
      const more = document
        .querySelector('[data-slot="destination-sections"]')
        ?.querySelector('button')
      if (more) {
        const menu = await openWithKeyboard(more)
        expect(within(menu).queryByRole('separator')).toBeNull()
      }
      expect(document.body).not.toHaveTextContent(/Olivares AI/)
      cleanup()
    }
  })
})
