// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ONE LEFT NAVIGATION AS A PERSON USES IT: the person's own sessions under Sessions, then
// Files and Tools, and Settings at the foot with the administrative places one level under it
// (its More toggle), no group headers; one current place, counts read from current state, a
// fold that works from the mouse and the keyboard, and the same items in the same order in
// the narrow drawer.
import type { Page } from '@playwright/test'
import { journeyShellLink } from '../../../e2e/browser-session'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useRef, useState, type ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { clientAtEdition } from '@/test/edition-tree'
import { renderIntel } from '@/test/intel'
import { stubViewportWidth } from '@/test/viewport'

const state = vi.hoisted(() => ({
  pathname: '/now',
  search: {} as Record<string, unknown>,
  needsYou: 0,
  running: 0,
  open: 0,
  approvals: undefined as { items: unknown[]; has_more?: boolean } | undefined,
  groups: [] as { id: string; rows: unknown[] }[],
}))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: ({
    select,
  }: {
    select: (s: {
      location: { pathname: string; search: Record<string, unknown> }
    }) => unknown
  }) =>
    select({ location: { pathname: state.pathname, search: state.search } }),
  Link: ({
    children,
    to,
    search,
    ...props
  }: ComponentProps<'a'> & {
    to?: string
    search?: Record<string, string>
  }) => (
    <a href={search ? `${to}?${new URLSearchParams(search)}` : to} {...props}>
      {children}
    </a>
  ),
}))

const can = vi.fn((_permission: string) => true)
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => can(p),
    grants: [],
    isSuperadmin: false,
    activeTenant: null,
    principal: null,
  }),
}))
vi.mock('./settings-section-navigation', () => ({
  SettingsSectionNavigation: () => <div>Settings sections</div>,
}))
vi.mock('./user-menu', () => ({ UserMenu: () => null }))
vi.mock('./scope-switcher', () => ({ ScopeSwitcher: () => null }))
vi.mock('./new-session', () => ({ useNewSession: () => () => {} }))
vi.mock('./use-session-rail', () => ({
  useSessionRail: () => ({
    sessionCounts: {
      needsYou: state.needsYou,
      live: 0,
      running: state.running,
      open: state.open,
    },
    groups: state.groups,
  }),
}))
vi.mock('@/features/governance/use-pending-approvals', async (actual) => ({
  ...(await actual<object>()),
  usePendingApprovals: () => ({ query: { data: state.approvals } }),
}))

import { usePreferencesStore } from '@/stores/preferences'
import { NavigationDrawer, PhoneNavigation, Sidebar } from './sidebar'

beforeEach(() => usePreferencesStore.setState({ navAll: true }))
afterEach(() => {
  state.pathname = '/now'
  state.search = {}
  state.needsYou = 0
  state.running = 0
  state.open = 0
  state.approvals = undefined
  state.groups = []
  can.mockReset()
  can.mockReturnValue(true)
  usePreferencesStore.setState({ navCollapsed: false })
})

// Usage holds pages of higher editions only (features/usage, features/finops): a console
// built without the edition folders has no Usage place.
const USAGE = HOLDS_EDITION_FOLDERS ? ['Usage'] : []

const PLACES = [
  'Overview',
  'Sessions',
  'Files',
  'Tools',
  'Rules',
  ...USAGE,
  'Audit',
  'People',
  'Security',
  'Operations',
  'Settings',
]

const column = () => screen.getByRole('navigation', { name: 'Main navigation' })
/** Document order: `a` comes before `b` in the navigation. */
const isBefore = (a: Element, b: Element) =>
  !!(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING)
const names = (root: HTMLElement) =>
  within(root)
    .getAllByRole('link')
    .map((a) => a.textContent)

describe('the left navigation', () => {
  it.each([
    ['desktop', 1280, false],
    ['folded desktop', 1280, true],
    ['fixed rail', 900, false],
    ['phone drawer', 390, false],
  ] as const)(
    'the signed-in journey finds Settings on the %s',
    (_layout, width, collapsed) => {
      state.pathname = '/'
      stubViewportWidth(width)
      usePreferencesStore.setState({ navCollapsed: collapsed })
      renderIntel(
        <>
          <nav aria-label="Main navigation shortcuts">
            <a href="#other-settings">Settings</a>
          </nav>
          <main>
            <a href="#page-settings">Settings</a>
          </main>
          {width < 761 ? (
            <NavigationDrawer open onOpenChange={() => {}} />
          ) : (
            <Sidebar />
          )}
        </>,
      )
      const navigation = screen.getByRole('navigation', {
        name: 'Main navigation',
      })
      // Playwright matches accessible names by substring unless exact is requested.
      const byName = ({ name, exact }: { name: string; exact?: boolean }) => ({
        name: exact
          ? name
          : (actual: string) =>
              actual.toLowerCase().includes(name.toLowerCase()),
      })
      const page = {
        getByRole: (
          role: 'navigation' | 'link',
          options: { name: string; exact?: boolean },
        ) => {
          const found = screen.getByRole(role, byName(options))
          return role === 'navigation'
            ? {
                getByRole: (child: 'link', opts: typeof options) =>
                  within(found).getByRole(child, byName(opts)),
              }
            : found
        },
      }
      const competingLink = document.createElement('a')
      competingLink.href = '#billing'
      competingLink.textContent = 'Settings billing'
      navigation.append(competingLink)
      const result = journeyShellLink(page as unknown as Page)
      expect(result).toBe(navigation.querySelector('[data-place="settings"]'))
      expect(result).toHaveAttribute('href', '/settings')
    },
  )

  it('shows the approved places in order without hiding administration behind More', () => {
    usePreferencesStore.setState({ navAll: false })
    renderIntel(<Sidebar />, { queryClient: clientAtEdition('engineer') })
    expect(names(column())).toEqual([
      'Overview',
      'Sessions',
      'Files',
      'Tools',
      'Rules',
      ...USAGE,
      'Audit',
      'People',
      'Security',
      'Operations',
      'Settings',
    ])
    expect(within(column()).queryByRole('button', { name: 'More' })).toBeNull()
  })

  it("lists the person's sessions under Sessions, the ones that need them first, then the working ones, and opens each by its address", () => {
    const row = (
      key: string,
      title: string | null,
      status: string,
      kind = 'session',
    ) => ({
      key,
      kind,
      status,
      title,
      reference: key,
      to: '/sessions',
      search: { session: key },
    })
    state.groups = [
      { id: 'needsYou', rows: [row('s1', 'Fix login', 'needs-you')] },
      {
        id: 'working',
        rows: [
          row('s2', 'Refactor billing', 'working'),
          row('s3', null, 'working'),
        ],
      },
      // An idle session from earlier is the list's, not the navigation's.
      { id: 'earlier', rows: [row('s6', 'Old draft', 'done')] },
      // A handoff is Now's, a snoozed or archived session is out of the list.
      { id: 'snoozed', rows: [row('s4', 'Snoozed one', 'idle')] },
      { id: 'archived', rows: [row('s5', 'Archived one', 'done')] },
    ]
    state.groups[0].rows.push(
      row('h1', 'Handoff from Ana', 'needs-you', 'handoff'),
    )
    renderIntel(<Sidebar />)
    const nav = column()
    const sessionsLink = within(nav).getByRole('link', { name: 'Sessions' })
    const login = within(nav).getByRole('link', { name: /^Fix login/ })
    expect(login).toHaveAttribute('href', '/sessions?session=s1')
    const billing = within(nav).getByRole('link', { name: /^Refactor billing/ })
    const untitled = within(nav).getByRole('link', { name: /^Session s3/ })
    const files = within(nav).getByRole('link', { name: 'Files' })
    expect(isBefore(sessionsLink, login)).toBe(true)
    expect(isBefore(login, billing)).toBe(true)
    expect(isBefore(billing, untitled)).toBe(true)
    expect(isBefore(untitled, files)).toBe(true)
    expect(within(nav).queryByText('Old draft')).toBeNull()
    expect(within(nav).queryByText('Handoff from Ana')).toBeNull()
    expect(within(nav).queryByText('Snoozed one')).toBeNull()
    expect(within(nav).queryByText('Archived one')).toBeNull()
  })

  // V10, on the row people see: a working session is a green dot with a static ring,
  // a session that needs the person is the amber diamond, and nothing in the list moves.
  it('draws a working session as a green dot with a static ring and nothing animated', () => {
    const row = (key: string, title: string, status: string) => ({
      key,
      kind: 'session',
      status,
      title,
      reference: key,
      to: '/sessions',
      search: { session: key },
    })
    state.groups = [
      { id: 'needsYou', rows: [row('s1', 'Fix login', 'needs-you')] },
      { id: 'working', rows: [row('s2', 'Refactor billing', 'working')] },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    const working = within(nav)
      .getByRole('link', { name: /^Refactor billing/ })
      .querySelector('[data-status]')!
    expect(working).toHaveAttribute('data-status', 'working')
    expect(working).toHaveAttribute('data-ring', 'static')
    expect(working).toHaveClass('bg-ok')
    const needs = within(nav)
      .getByRole('link', { name: /^Fix login/ })
      .querySelector('[data-status]')!
    expect(needs).toHaveClass('bg-warning')
    expect(needs).not.toHaveAttribute('data-ring')
    for (const mark of nav.querySelectorAll('[data-status]'))
      expect(mark.getAttribute('class') ?? '').not.toMatch(
        /animate-|transition|pulse|ping|spin/,
      )
  })

  it("draws each session by its tool's mark, with the status on the mark's corner", () => {
    const row = (
      key: string,
      title: string,
      status: string,
      driver: string,
      model: string,
    ) => ({
      key,
      kind: 'session',
      status,
      title,
      reference: key,
      driver,
      model,
      to: '/sessions',
      search: { session: key },
    })
    state.groups = [
      {
        id: 'working',
        rows: [
          row(
            's1',
            'Explain a slow query plan',
            'working',
            'codex',
            'gpt-5-codex',
          ),
          row('s2', 'Write docs', 'working', 'opencode', 'claude-sonnet-5-5'),
        ],
      },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    const codex = within(nav).getByRole('link', {
      name: /^Explain a slow query plan, Codex · GPT-5 Codex, /,
    })
    const mark = codex.querySelector('[data-slot="session-tool-mark"]')!
    expect(mark).toHaveAttribute('data-driver', 'codex')
    expect(mark.querySelector('[data-vendor="openai"]')).not.toBeNull()
    expect(
      mark.querySelector(
        '[data-slot="session-tool-mark-status"] [data-status]',
      ),
    ).toHaveAttribute('data-status', 'working')
    const docs = within(nav).getByRole('link', {
      name: /^Write docs, OpenCode/,
    })
    expect(docs.querySelector('[data-vendor="opencode"]')).not.toBeNull()
    // The hover names the session whole, then its tool and model.
    expect(docs.querySelector('[title]')).toHaveAttribute(
      'title',
      'Write docs\nOpenCode · Claude Sonnet 5.5',
    )
  })

  it('keeps the open session under Sessions when its turn ends, so no place below it moves', () => {
    const row = (key: string, title: string, status: string) => ({
      key,
      kind: 'session',
      status,
      title,
      reference: key,
      to: '/sessions',
      search: { session: key },
    })
    state.pathname = '/sessions'
    state.search = { session: 's2' }
    state.groups = [
      { id: 'working', rows: [row('s1', 'Fix login', 'working')] },
      // Its turn just ended: the open session is an earlier one now.
      {
        id: 'earlier',
        rows: [
          row('s2', 'Refactor billing', 'done'),
          row('s3', 'Old draft', 'done'),
        ],
      },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    const open = within(nav).getByRole('link', { name: /^Refactor billing/ })
    expect(open).toHaveAttribute('aria-current', 'page')
    expect(
      isBefore(within(nav).getByRole('link', { name: /^Fix login/ }), open),
    ).toBe(true)
    // Another idle session is still the list's.
    expect(within(nav).queryByText('Old draft')).toBeNull()
  })

  it('keeps the open session under Sessions while it runs past the first five, as after its turn', () => {
    const row = (key: string, title: string) => ({
      key,
      kind: 'session',
      status: 'working',
      title,
      reference: key,
      to: '/sessions',
      search: { session: key },
    })
    state.pathname = '/sessions'
    state.search = { session: 's6' }
    state.groups = [
      {
        id: 'working',
        rows: ['s1', 's2', 's3', 's4', 's5', 's6'].map((k) =>
          row(k, `Task ${k}`),
        ),
      },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    expect(within(nav).getByRole('link', { name: /^Task s6/ })).toHaveAttribute(
      'aria-current',
      'page',
    )
    expect(within(nav).getByRole('link', { name: /^Task s4/ })).toBeVisible()
    // Still five rows: the open one takes the fifth place.
    expect(within(nav).queryByRole('link', { name: /^Task s5/ })).toBeNull()
  })

  it('marks the open session as the current page, by its weight as well as its fill', () => {
    const row = (key: string, title: string) => ({
      key,
      kind: 'session',
      status: 'working',
      title,
      reference: key,
      to: '/sessions',
      search: { session: key },
    })
    state.pathname = '/sessions'
    state.search = { session: 's2' }
    state.groups = [
      {
        id: 'working',
        rows: [row('s1', 'Fix login'), row('s2', 'Refactor billing')],
      },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    const open = within(nav).getByRole('link', { name: /^Refactor billing/ })
    expect(open).toHaveAttribute('aria-current', 'page')
    expect(open).toHaveClass('aria-[current=page]:font-semibold')
    expect(
      within(nav).getByRole('link', { name: /^Fix login/ }),
    ).not.toHaveAttribute('aria-current')
  })

  // V13 (capture X-state-empty-sessions' rail: «calc-review 4 min»): a working
  // session's row says how long it has run; a row that needs the person does not.
  it('says how long each working session has run, and nothing on a row that needs the person', () => {
    const row = (
      key: string,
      title: string,
      status: string,
      minutes: number,
    ) => ({
      key,
      kind: 'session',
      status,
      title,
      reference: key,
      minutes,
      to: '/sessions',
      search: { session: key },
    })
    state.groups = [
      { id: 'needsYou', rows: [row('s1', 'Fix login', 'needs-you', 30)] },
      {
        id: 'working',
        rows: [
          row('s2', 'Refactor billing', 'working', 4),
          row('s3', 'Nightly build', 'working', 125),
        ],
      },
    ]
    renderIntel(<Sidebar />)
    const nav = column()
    const age = (name: RegExp) =>
      within(nav)
        .getByRole('link', { name })
        .querySelector('[data-slot="session-age"]')
    expect(age(/^Refactor billing/)).toHaveTextContent('4m')
    expect(age(/^Nightly build/)).toHaveTextContent('2h')
    expect(age(/^Fix login/)).toBeNull()
  })

  it('shows at most five sessions, however many the rail holds', () => {
    // The rail keeps up to eight rows in each of its groups; the sidebar is one short list.
    const rows = (group: string) =>
      Array.from({ length: 8 }, (_, i) => ({
        key: `${group}-${i}`,
        kind: 'session',
        status: 'working',
        title: `${group} ${i}`,
        reference: `${group}-${i}`,
        to: '/sessions',
        search: { session: `${group}-${i}` },
      }))
    state.groups = ['needsYou', 'working', 'earlier'].map((id) => ({
      id,
      rows: rows(id),
    }))
    renderIntel(<Sidebar />)
    const shown = within(column())
      .getAllByRole('link')
      .filter((a) => /^(needsYou|working|earlier) \d/.test(a.textContent ?? ''))
    expect(shown).toHaveLength(5)
    // The ones that need the person come first when the list is cut.
    expect(shown.every((a) => a.textContent?.startsWith('needsYou'))).toBe(true)
  })

  it('draws no session rows when the navigation is folded to its icons', () => {
    usePreferencesStore.setState({ navCollapsed: true })
    state.groups = [
      {
        id: 'working',
        rows: [
          {
            key: 's2',
            kind: 'session',
            status: 'working',
            title: 'Refactor billing',
            reference: 's2',
            to: '/sessions',
            search: { session: 's2' },
          },
        ],
      },
    ]
    renderIntel(<Sidebar />)
    expect(within(column()).queryByText('Refactor billing')).toBeNull()
  })

  it('lists every place once, in order, with Settings at the foot and the Work and Oversight groups', () => {
    renderIntel(<Sidebar />, { queryClient: clientAtEdition('engineer') })
    const nav = column()
    expect(within(nav).queryAllByRole('region')).toEqual([])
    // Six to eight top sections (area A2, row 2.1): two named groups, the other places bare.
    expect(
      within(nav)
        .getAllByRole('heading')
        .map((h) => h.textContent),
    ).toEqual(['Work', 'Oversight'])
    expect(nav.querySelectorAll('h2')).toHaveLength(2)
    expect(names(nav)).toEqual(PLACES)
    expect(within(nav).queryByText('All areas')).toBeNull()
  })

  it('marks exactly the place the address belongs to', () => {
    state.pathname = '/providers'
    renderIntel(<Sidebar />)
    const current = within(column()).getAllByRole('link', { current: 'page' })
    expect(current.map((a) => a.textContent)).toEqual(['Tools'])
    // The fill is light on purpose: the current place is also bold, in full ink.
    expect(current[0]).toHaveClass(
      'aria-[current=page]:bg-active',
      'aria-[current=page]:font-bold',
      'aria-[current=page]:text-text',
    )
    // Pressing paints the pressed layer; nothing scales.
    expect(current[0].className).toContain('active:bg-[var(--pressed)]')
    expect(current[0].className).not.toMatch(/scale/)
  })

  it('signs its head with the mark and the traced name, never live text, on the frame with no rule', () => {
    renderIntel(<Sidebar />)
    const nav = column()
    expect(nav).not.toHaveClass('border-r')
    const head = nav.querySelector('[data-slot="sidebar-head"]') as HTMLElement
    expect(head).toHaveClass('h-10')
    const name = within(head).getByRole('img', { name: 'Olivares AI' })
    expect(name.tagName).toBe('svg')
    expect(within(nav).queryByText('Olivares AI')).toBeNull()
    expect(head.querySelector('svg[aria-hidden="true"]')).toHaveClass('size-6')
  })

  // The regression, measured on Business at 1440 × 900: the places scrolled, and the last
  // one in sight («Security») was sliced in half right above Settings. The list fades out
  // over its last 1.5rem, which its own end leaves empty, so a cut place reads as more
  // below and the last place, scrolled to, stands whole above Settings. jsdom has no
  // layout, so the classes are the check.
  it('scrolls its places above Settings, fading the cut one instead of slicing it', () => {
    renderIntel(<Sidebar />)
    const nav = column()
    const places = nav.querySelector(
      '[data-slot="sidebar-places"]',
    ) as HTMLElement
    const classes = places.className.split(/\s+/)
    expect(classes).toEqual(
      expect.arrayContaining([
        'min-h-0',
        'flex-1',
        'overflow-y-auto',
        'pb-6',
        'scroll-pb-6',
        '[mask-image:linear-gradient(to_bottom,#000_calc(100%-1.5rem),transparent)]',
      ]),
    )
    // Every place but Settings is in the scrolling list; Settings stays at the foot.
    const settings = nav.querySelector('[data-place="settings"]')!
    expect(places).not.toContainElement(settings as HTMLElement)
    expect(
      within(places).getByRole('link', { name: /Security/ }),
    ).toBeInTheDocument()
  })

  it('names its group labels in the 12 px bold step', () => {
    renderIntel(<Sidebar />)
    for (const h2 of column().querySelectorAll('h2'))
      expect(h2).toHaveClass('text-overline', 'font-bold', 'text-text-3')
  })

  it('replaces the places with Settings sections on the edition section', () => {
    state.pathname = '/settings'
    state.search = { section: 'edition' }
    renderIntel(<Sidebar />)
    expect(within(column()).getByText('Settings sections')).toBeVisible()
    expect(
      within(column()).queryByRole('link', { name: 'Sessions' }),
    ).toBeNull()
    const back = within(column()).getByRole('link', { name: 'Settings' })
    expect(back).toHaveAttribute('href', '/now')
    expect(back).toHaveClass('h-10', 'text-body-l', 'font-bold')
    // The settings list has its own search: no palette search and no scope here.
    expect(
      within(column()).queryByRole('button', { name: /Search and commands/ }),
    ).toBeNull()
    expect(column().querySelector('[data-slot="sidebar-scope"]')).toBeNull()
  })

  it('opens Rules on the approval queue', () => {
    renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: 'Rules' }),
    ).toHaveAttribute('href', '/permissions?tab=approvals')
  })

  it('counts the open sessions, says when one needs the person, and counts the requests they decide', () => {
    // Stop all would also end an archived one; the badge counts what the list shows.
    state.running = 8
    state.open = 7
    state.needsYou = 2
    state.approvals = {
      items: [
        { may_decide: true },
        { may_decide: true },
        { may_decide: true },
        { may_decide: false },
      ],
    }
    renderIntel(<Sidebar />)
    const nav = column()
    expect(
      within(nav).getByRole('link', {
        name: /^Sessions\s*,\s*7\s*,\s*Needs you$/,
      }),
    ).toBeInTheDocument()
    expect(
      within(nav).getByRole('link', { name: /^Rules\s*,\s*3$/ }),
    ).toBeInTheDocument()
  })

  it('draws no count for requests that somebody else decides', () => {
    state.approvals = {
      items: [{ may_decide: false }, { may_decide: false }],
      has_more: true,
    }
    renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: 'Rules' }),
    ).toBeInTheDocument()
    expect(column().querySelector('[data-slot="count-badge"]')).toBeNull()
  })

  it('counts by the role where the engine does not say who decides', () => {
    state.approvals = { items: [{ requested_by: 'user:ada' }] }
    can.mockImplementation((p) => p !== 'governance:approval:admin')
    const { unmount } = renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: 'Rules' }),
    ).toBeInTheDocument()
    unmount()
    can.mockReturnValue(true)
    renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: /^Rules\s*,\s*1$/ }),
    ).toBeInTheDocument()
  })

  it('draws no count when nothing waits', () => {
    renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: 'Sessions' }),
    ).toBeInTheDocument()
    expect(column().querySelector('[data-slot="count-badge"]')).toBeNull()
  })

  it('offers only the places the principal may open', () => {
    can.mockReturnValue(false)
    renderIntel(<Sidebar />)
    const offered = names(column())
    expect(offered).toContain('Overview')
    expect(offered).toContain('Settings')
    // Sessions stays offered here through Channel administration, whose capability is not
    // known without a workspace (navigation keeps an unknown visible).
    expect(offered).not.toContain('Files')
    expect(offered).not.toContain('Usage')
    expect(offered).not.toContain('Rules')
  })

  it('folds to its icons and opens again, with the mouse and the keyboard', async () => {
    const user = userEvent.setup()
    renderIntel(<Sidebar />)
    await user.click(
      screen.getByRole('button', { name: 'Collapse navigation' }),
    )
    expect(column()).toHaveAttribute('data-folded', 'true')
    expect(usePreferencesStore.getState().navCollapsed).toBe(true)
    // Folded by choice, the rail still opens with the mark, at 26 px.
    expect(
      column().querySelector(
        '[data-slot="sidebar-head"] svg[aria-hidden="true"]',
      ),
    ).toHaveClass('size-[26px]')
    // Folded, every place still has its name, and so does the search icon.
    expect(
      within(column()).getByRole('link', { name: 'Tools' }),
    ).toHaveAttribute('title', 'Tools')
    expect(
      within(column()).getByRole('button', { name: /Search and commands/ }),
    ).toHaveAttribute('title', 'Search and commands')

    const expand = screen.getByRole('button', { name: 'Expand navigation' })
    expand.focus()
    await user.keyboard('{Enter}')
    expect(column()).not.toHaveAttribute('data-folded')
    expect(usePreferencesStore.getState().navCollapsed).toBe(false)
  })

  it('offers all the sessions by their number under the ones it lists', () => {
    state.open = 6
    state.groups = [
      {
        id: 'needsYou',
        rows: [
          {
            key: 'a',
            kind: 'session',
            status: 'needs_you',
            title: 'Review the login fix',
            reference: 'a',
            to: '/sessions',
            search: { session: 'a' },
          },
        ],
      },
    ]
    renderIntel(<Sidebar />)
    expect(
      within(column()).getByRole('link', { name: 'See all 6 sessions' }),
    ).toHaveAttribute('href', '/sessions')
  })

  it('is the rail between 761 and 960 px, with each place named by its tooltip', () => {
    const original = window.matchMedia
    stubViewportWidth(900)
    try {
      usePreferencesStore.setState({ navCollapsed: null })
      renderIntel(<Sidebar />)
      expect(column()).toHaveAttribute('data-folded', 'true')
      expect(
        within(column()).getByRole('link', { name: 'Tools' }),
      ).toHaveAttribute('title', 'Tools')
      // No fold to offer at a width that is always the rail.
      expect(
        screen.queryByRole('button', { name: 'Expand navigation' }),
      ).toBeNull()
    } finally {
      window.matchMedia = original
    }
  })

  it('hints the palette with the chord of the platform', () => {
    Object.defineProperty(window.navigator, 'platform', {
      value: 'MacIntel',
      configurable: true,
    })
    try {
      renderIntel(<Sidebar />)
      // The name starts with what the button shows (WCAG 2.5.3), then the name it had.
      const search = within(column()).getByRole('button', {
        name: 'Search or go to…, Search and commands',
      })
      expect(search).toHaveTextContent(/^Search or go to…$/)
      // The command name remains available on hover in either mode.
      expect(search).toHaveAttribute('title', 'Search and commands')
      expect(search).toHaveClass('border-0', 'text-body', 'text-text-2')
      expect(search.querySelector('kbd')).toHaveAttribute('data-keys', '⌘K')
    } finally {
      delete (window.navigator as { platform?: string }).platform
    }
  })

  // The column is the drawer's list at any width: with no fold chosen it names its places on
  // every page, the work surface included; folding to icons is the person's own choice.
  it.each(['/sessions', '/work', '/communications'])(
    'with no fold chosen, names its places at %s',
    (path) => {
      usePreferencesStore.setState({ navCollapsed: null })
      state.pathname = path
      renderIntel(<Sidebar />)
      expect(column()).not.toHaveAttribute('data-folded')
    },
  )
})

describe('the narrow drawer', () => {
  it('holds the same places in the same order and closes on a choice', async () => {
    const user = userEvent.setup()
    const onOpenChange = vi.fn()
    renderIntel(<NavigationDrawer open onOpenChange={onOpenChange} />, {
      queryClient: clientAtEdition('engineer'),
    })
    const drawer = screen.getByRole('dialog', { name: 'Main navigation' })
    expect(names(drawer)).toEqual(PLACES)
    await user.click(within(drawer).getByRole('link', { name: 'Tools' }))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  it('closes from its own button', async () => {
    const user = userEvent.setup()
    const onOpenChange = vi.fn()
    renderIntel(<NavigationDrawer open onOpenChange={onOpenChange} />)
    await user.click(screen.getByRole('button', { name: 'Close navigation' }))
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  // WCAG 2.4.3: the phone bar's More opens the drawer, so closing it puts the keyboard
  // back on More, not on the page body. Wired as app-layout.tsx wires the two.
  it('returns focus to More when it closes', async () => {
    function Phone() {
      const [open, setOpen] = useState(false)
      const more = useRef<HTMLButtonElement>(null)
      return (
        <>
          <NavigationDrawer
            open={open}
            onOpenChange={setOpen}
            returnFocus={more}
          />
          <PhoneNavigation onMore={() => setOpen(true)} moreRef={more} />
        </>
      )
    }
    const user = userEvent.setup()
    renderIntel(<Phone />)
    const more = screen.getByRole('button', { name: 'More' })
    more.focus()
    await user.keyboard('{Enter}')
    expect(
      screen.getByRole('dialog', { name: 'Main navigation' }),
    ).toBeVisible()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).toBeNull()
    await waitFor(() => expect(more).toHaveFocus())
  })

  // Choosing a place is a navigation: the page gets focus (use-route-focus.ts), not More.
  it('hands focus to the page when a place is chosen', async () => {
    function Phone() {
      const [open, setOpen] = useState(false)
      const more = useRef<HTMLButtonElement>(null)
      return (
        <>
          <NavigationDrawer
            open={open}
            onOpenChange={setOpen}
            returnFocus={more}
          />
          <PhoneNavigation onMore={() => setOpen(true)} moreRef={more} />
          <main id="main-content" tabIndex={-1} />
        </>
      )
    }
    const user = userEvent.setup()
    renderIntel(<Phone />)
    screen.getByRole('button', { name: 'More' }).focus()
    await user.keyboard('{Enter}')
    const drawer = screen.getByRole('dialog', { name: 'Main navigation' })
    await user.click(within(drawer).getByRole('link', { name: 'Tools' }))
    await waitFor(() =>
      expect(document.getElementById('main-content')).toHaveFocus(),
    )
  })
})

describe('the phone bar', () => {
  const bar = () =>
    document.querySelector('[data-slot="phone-navigation"]') as HTMLElement

  it('is five equal columns on the frame, the current place marked and bold, More opening the drawer', async () => {
    const user = userEvent.setup()
    const onMore = vi.fn()
    state.pathname = '/sessions'
    renderIntel(<PhoneNavigation onMore={onMore} />)
    expect(bar()).toHaveClass('grid', 'grid-cols-5', 'bg-frame')
    const sessions = within(bar()).getByRole('link', { name: 'Sessions' })
    expect(sessions).toHaveAttribute('aria-current', 'page')
    expect(sessions).toHaveClass(
      'text-metadata',
      'aria-[current=page]:font-bold',
      'aria-[current=page]:text-text',
    )
    expect(
      within(bar()).getByRole('link', { name: 'Overview' }),
    ).not.toHaveAttribute('aria-current')
    // 44 px targets.
    for (const target of within(bar()).getAllByRole('link'))
      expect(target).toHaveClass('min-h-11')
    await user.click(within(bar()).getByRole('button', { name: 'More' }))
    expect(onMore).toHaveBeenCalledOnce()
  })
})
