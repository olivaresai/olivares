// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The status bar: one thin row under the work that says how things stand. The
// engine with a dot and a word, the sessions open (not yet ended), each tool's usage windows when the
// tool reported them, agent stops only while one is active, and the version the release
// gate reads at every width. Stop all leaves the permanent chrome: it shows here only while
// a session runs, as a quiet control whose confirmation says how many sessions stop.
import { act, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderIntel, screen } from '@/test/intel'

const state = vi.hoisted(() => ({
  version: '1.0' as string | undefined,
  /** The build the engine reports (server-info `edition`). */
  edition: 'community' as string | undefined,
  /** The edition the live license entitles (server-info `licensed_edition`). */
  licensedEdition: undefined as string | undefined,
  engineError: false,
  usagePercent: 58,
  /** Whether the Claude login that reports its use is the tool's default. */
  claudeDefault: true,
  refreshing: false,
  live: 0,
  /** Open sessions waiting for the person. */
  needsYou: 0,
  /** What the list shows; null: the same sessions as `live`. */
  open: null as number | null,
  /** What Stop all would end, idle ones too; null: the same sessions as `live`. */
  running: null as number | null,
  estate: false,
  agentStops: 0,
  denied: new Set<string>(),
  superadmin: false,
  aboutAvailable: true,
}))
const engage = vi.hoisted(() => vi.fn())
const providersRead = vi.hoisted(() => vi.fn())
/** The status-bar items an edition registers (none in the default console). */
const registered = vi.hoisted(() => ({
  items: [] as { id: string; Component: () => unknown }[],
}))

vi.mock('@/features/settings/sections', async (importOriginal) => {
  const original =
    await importOriginal<typeof import('@/features/settings/sections')>()
  return {
    ...original,
    settingsSections: (...args: Parameters<typeof original.settingsSections>) =>
      original
        .settingsSections(...args)
        .filter((section) => state.aboutAvailable || section.id !== 'about'),
  }
})

vi.mock('@/features/extensions', async (importOriginal) => {
  const original =
    await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...original,
    PANEL_EXTENSIONS: {
      ...original.PANEL_EXTENSIONS,
      get statusBarItems() {
        return registered.items
      },
    },
  }
})

vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    data: state.engineError
      ? undefined
      : {
          version: state.version,
          edition: state.edition,
          licensed_edition: state.licensedEdition,
          engine: 'sqlite',
        },
    isError: state.engineError,
  }),
}))
vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => vi.fn(),
  useRouterState: ({ select }: { select: (s: unknown) => unknown }) =>
    select({ location: { pathname: '/console', search: {} } }),
  Link: ({ children, to, ...props }: ComponentProps<'a'> & { to?: string }) => (
    <a href={to} {...props}>
      {children}
    </a>
  ),
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    status: 'authenticated',
    principal: {
      actor: 'user:operator',
      superadmin: state.superadmin,
      grants: [{ tenant: 't1', role: 'owner' }],
    },
    grants: [{ tenant: 't1', role: 'owner' }],
    activeTenant: 't1',
    activeRole: 'owner',
    isSuperadmin: state.superadmin,
    isAuthenticated: true,
    can: (p: string) => !state.denied.has(p),
    logout: async () => {},
    setActiveTenant: () => {},
  }),
}))
vi.mock('./use-session-rail', () => ({
  useSessionRail: () => ({
    sessionCounts: {
      needsYou: state.needsYou,
      live: state.live,
      active: state.live,
      running: state.running ?? state.live,
      open: state.open ?? state.live,
    },
  }),
}))
vi.mock('./use-killswitch-state', () => ({
  useKillSwitchState: () => ({
    permitted: true,
    posture: {
      estate: state.estate,
      active: state.agentStops + (state.estate ? 1 : 0),
      agentStops: state.agentStops,
    },
  }),
}))
vi.mock('@/features/killswitch/api', () => ({
  killswitchKeys: {
    all: (t: string | null) => ['killswitch', t],
    state: (t: string | null) => ['killswitch', t, 'state'],
  },
  killswitchApi: { engage },
}))
vi.mock('@/features/console/api', () => ({
  consoleKeys: { members: (t: string | null) => ['members', t] },
  consoleApi: { listMembers: async () => ({ items: [], has_more: false }) },
}))
vi.mock('@/features/agent-tools/api', () => ({
  agentToolsKeys: { all: ['agent-tools'] },
  agentToolsApi: {
    providers: async (...args: unknown[]) => {
      providersRead(...args)
      return {
        refreshing: state.refreshing,
        providers: [
          {
            instance: 'claude-default',
            driver: 'claude',
            default: state.claudeDefault,
            state: 'ready',
            limits: [
              { label: '5-hour', percent: state.usagePercent },
              { label: 'Weekly', percent: 41 },
              { label: 'Weekly (Opus)', percent: 12 },
            ],
          },
          {
            instance: 'codex-default',
            driver: 'codex',
            default: true,
            state: 'not_signed_in',
            limits: [],
          },
        ],
      }
    },
  },
}))

import { toast } from '@/components/ui/toaster'
import engineTools from '@/features/agentops/engine-tools.fixture.json'
import { http } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'
import { StatusBar } from './status-bar'

// The engine's tool table, as the shell reads it (GET /v1/m/sessions/tools).
const realGet = http.get.bind(http)
const toolsRead = vi.hoisted(() => ({
  answer: null as null | (() => Promise<unknown>),
}))
beforeEach(() => {
  toolsRead.answer = () => Promise.resolve(engineTools)
  vi.spyOn(http, 'get').mockImplementation(((
    path: string,
    ...rest: unknown[]
  ) =>
    path === '/v1/m/sessions/tools'
      ? toolsRead.answer!()
      : (realGet as (...a: unknown[]) => unknown)(path, ...rest)) as never)
})

afterEach(() => {
  Object.assign(state, {
    version: '1.0',
    edition: 'community',
    licensedEdition: undefined,
    engineError: false,
    usagePercent: 58,
    claudeDefault: true,
    refreshing: false,
    live: 0,
    needsYou: 0,
    open: null,
    running: null,
    estate: false,
    agentStops: 0,
    superadmin: false,
    aboutAvailable: true,
  })
  state.denied.clear()
  registered.items = []
  engage.mockReset()
  providersRead.mockReset()
  useTenantStore.setState({ activeTenant: null })
  vi.restoreAllMocks()
})

const bar = () => screen.getByRole('contentinfo', { name: 'Status' })

describe('the status bar says how things stand', () => {
  it('paints no version: Settings › About and the account menu carry it', () => {
    // The server reports 1.0, and the bar still says nothing of it.
    renderIntel(<StatusBar />)
    expect(within(bar()).queryByTestId('deployment-identity')).toBeNull()
    expect(bar()).not.toHaveTextContent(/Version|1\.0/)
  })

  // At 760 px and narrower the status bar is hidden; the bottom bar and the
  // wrapped header are the phone's chrome. «Hidden» is out of sight, not out of the accessibility tree: the
  // engine's state and a stopped estate stay there, so a person on a phone who uses a screen reader is
  // still told. What is a control or a figure (Stop all, the sessions link, the tools' use, the
  // signature) leaves the tree at that width (display: none). Stop all stays within two actions through
  // the palette (the top bar's search button) and the kill switch page.
  it('is out of sight at 760 px and narrower and keeps the engine and the estate stop in the accessibility tree', () => {
    state.estate = true
    renderIntel(<StatusBar />)
    expect(bar()).toHaveClass('max-[760px]:sr-only')
    expect(bar()).not.toHaveClass('max-[760px]:hidden')
    const removed = (el: Element) =>
      el.closest('[class~="max-[760px]:hidden"]') !== null
    const engine = bar().querySelector('[data-engine-state]')
    expect(engine).not.toBeNull()
    expect(removed(engine!)).toBe(false)
    expect(removed(within(bar()).getByTestId('killswitch-status'))).toBe(false)
  })

  it('takes the controls and the figures out of the accessibility tree at 760 px and narrower', async () => {
    state.live = 1
    state.superadmin = true
    useTenantStore.setState({ activeTenant: 't1' })
    renderIntel(<StatusBar />)
    const removed = (el: Element) =>
      el.closest('[class~="max-[760px]:hidden"]') !== null
    expect(
      removed(within(bar()).getByRole('button', { name: 'Stop all' })),
    ).toBe(true)
    expect(removed(within(bar()).getByRole('link', { name: /1/ }))).toBe(true)
    expect(
      removed(
        await within(bar()).findByRole('group', { name: 'Claude Code usage' }),
      ),
    ).toBe(true)
    expect(removed(within(bar()).getByText('Olivares AI Community'))).toBe(true)
  })

  // row 5 («the status bar says only what is live») and visual row 14 («store,
  // edition»): the store and the edition are shown to an administrator who can read
  // Settings > About, where they live, and to nobody else. A member sees neither.
  it('says only what is live, at the quiet 12 px step: a member sees no store, product or edition', () => {
    const { rerender } = renderIntel(<StatusBar />)
    expect(bar()).toHaveClass('text-metadata', 'text-text-3')
    for (const edition of ['community', 'enterprise', undefined]) {
      state.edition = edition
      rerender(<StatusBar />)
      expect(bar()).not.toHaveTextContent(/Olivares AI|SQLite/)
    }
  })

  it('shows an administrator the store and the edition, with the mark', () => {
    state.superadmin = true
    const { rerender } = renderIntel(<StatusBar />)
    expect(within(bar()).getByText('SQLite')).toBeVisible()
    const signature = within(bar()).getByText('Olivares AI Community')
    // The mark is decoration beside the name it signs.
    expect(
      signature.parentElement?.querySelector('svg[aria-hidden="true"]'),
    ).not.toBeNull()
    state.edition = 'enterprise'
    rerender(<StatusBar />)
    expect(within(bar()).getByText('Olivares AI Business')).toBeVisible()
    // An engine that names no edition: the product's name alone, never a guess.
    state.edition = undefined
    rerender(<StatusBar />)
    expect(within(bar()).getByText('Olivares AI')).toBeVisible()
  })

  it('shows neither to an administrator who cannot read Settings About', () => {
    state.superadmin = true
    state.aboutAvailable = false
    renderIntel(<StatusBar />)
    expect(bar()).not.toHaveTextContent(/Olivares AI|SQLite/)
  })

  it('offers tool-read recovery without exposing installation diagnostics', async () => {
    toolsRead.answer = () =>
      Promise.reject(new Error('Internal tool registry failure'))
    renderIntel(<StatusBar />)
    const retry = await within(bar()).findByRole('button', {
      name: 'AI tools not read · Retry',
    })
    expect(retry).not.toHaveAttribute('title')
    expect(bar()).not.toHaveTextContent('SQLite')
    expect(bar()).not.toHaveTextContent('Internal tool registry failure')
    toolsRead.answer = () => Promise.resolve(engineTools)
    await userEvent.click(retry)
    await vi.waitFor(() => expect(retry).not.toBeInTheDocument())
  })

  it('offers tool-read recovery only where Settings About is available', () => {
    state.aboutAvailable = false
    const read = vi
      .fn()
      .mockRejectedValue(new Error('Internal tool registry failure'))
    toolsRead.answer = read
    renderIntel(<StatusBar />)
    expect(
      within(bar()).queryByRole('button', {
        name: 'AI tools not read · Retry',
      }),
    ).toBeNull()
    expect(read).not.toHaveBeenCalled()
  })

  // Settings and the status bar show an administrator the licensed edition and any
  // additional contractual scope. A member sees neither.
  it.each([
    ['engineer', 'Olivares AI Engineer'],
    ['business', 'Olivares AI Business'],
    ['enterprise', 'Olivares AI Business (Olivares AI Enterprise contract)'],
  ])(
    'is signed with the licensed edition for an administrator: %s',
    (licensed, name) => {
      state.superadmin = true
      state.edition = 'enterprise'
      state.licensedEdition = licensed
      renderIntel(<StatusBar />)
      expect(within(bar()).getByText(name)).toBeVisible()
    },
  )

  it.each(['engineer', 'business', 'enterprise'])(
    'names no edition to a member on the licensed build holding a %s license',
    (licensed) => {
      state.edition = 'enterprise'
      state.licensedEdition = licensed
      renderIntel(<StatusBar />)
      expect(bar()).not.toHaveTextContent(
        /Olivares AI|Engineer|Business|Enterprise/,
      )
    },
  )

  it('stays signed Community for an administrator on a Community build that holds an Engineer license', () => {
    state.superadmin = true
    state.licensedEdition = 'engineer'
    renderIntel(<StatusBar />)
    expect(within(bar()).getByText('Olivares AI Community')).toBeVisible()
  })

  //: the bar is on every screen, so an item an edition registers here must not be
  // able to paint over an approval or consent dialog. It gets a container of its own.
  it('renders a registered item in its own panel container, inside the bar', () => {
    registered.items = [
      {
        id: 'hostile',
        Component: () => (
          <div
            data-testid="hostile-item"
            style={{ position: 'fixed', inset: 0, zIndex: 2147483647 }}
          />
        ),
      },
    ]
    renderIntel(<StatusBar />)
    const slot = screen.getByTestId('hostile-item').closest('[data-panel-slot]')
    expect(slot).not.toBeNull()
    expect(bar().contains(slot)).toBe(true)
  })

  it('names the engine state with a dot and a word', () => {
    const { rerender } = renderIntel(<StatusBar />)
    expect(within(bar()).getByRole('status')).toHaveTextContent('Engine ready')
    state.engineError = true
    rerender(<StatusBar />)
    expect(within(bar()).getByRole('status')).toHaveTextContent(
      'Engine not reachable',
    )
  })

  it('counts the open sessions, and says nothing of them when none is open', () => {
    const { rerender } = renderIntel(<StatusBar />)
    expect(within(bar()).queryByText(/open/)).toBeNull()
    state.live = 3
    rerender(<StatusBar />)
    // Open, not running: the count includes idle sessions, which are not working.
    expect(within(bar()).getByText('3 sessions open')).toBeVisible()
    expect(bar()).not.toHaveTextContent(/running/)
    expect(bar()).not.toHaveTextContent(/need/)
  })

  // The line's links draw the focus outline 2 px out: nothing between them and the bar may
  // clip it above or below (the left group only gives way sideways).
  it('clips no focus ring above or below its links', () => {
    state.live = 3
    renderIntel(<StatusBar />)
    const link = within(bar()).getByRole('link', { name: '3 sessions open' })
    let box = link.parentElement
    while (box && box !== bar()) {
      expect(box).not.toHaveClass('overflow-hidden')
      box = box.parentElement
    }
  })

  it('says beside the open sessions how many need the person', () => {
    state.live = 7
    state.needsYou = 2
    renderIntel(<StatusBar />)
    expect(within(bar()).getByText('7 sessions open')).toBeVisible()
    expect(within(bar()).getByText('2 need you')).toHaveClass(
      'font-medium',
      'text-warn',
    )
  })

  it('counts the sessions the list shows, while Stop all still stops an archived one that runs', () => {
    // One session runs and the person archived it: the list and the total leave it out,
    // and Stop all, which would end it, stays.
    state.live = 1
    state.open = 0
    renderIntel(<StatusBar />)
    expect(within(bar()).queryByText(/open/)).toBeNull()
    expect(
      within(bar()).getByRole('button', { name: 'Stop all' }),
    ).toBeVisible()
  })

  it('shows agent stops only while there are any, and an estate stop above all', () => {
    const { rerender } = renderIntel(<StatusBar />)
    expect(within(bar()).queryByTestId('killswitch-status')).toBeNull()
    state.agentStops = 2
    rerender(<StatusBar />)
    expect(within(bar()).getByTestId('killswitch-status')).toHaveTextContent(
      '2 agents stopped',
    )
    // Agent stops hold a few named agents back and break nothing else: quiet, never an
    // alarm, and the title says what they mean.
    expect(within(bar()).getByTestId('killswitch-status')).toHaveAttribute(
      'data-tone',
      'neutral',
    )
    expect(within(bar()).getByTestId('killswitch-status')).toHaveAttribute(
      'title',
      '2 agents stopped. Their sessions cannot start until an administrator releases the stop on Kill switch.',
    )
    state.estate = true
    rerender(<StatusBar />)
    expect(within(bar()).getByTestId('killswitch-status')).toHaveTextContent(
      'ALL AGENTS STOPPED',
    )
    expect(within(bar()).getByTestId('killswitch-status')).toHaveAttribute(
      'data-tone',
      'danger',
    )
  })

  it("shows a tool's use from the login that reported it when the default login did not", async () => {
    state.superadmin = true
    state.claudeDefault = false
    useTenantStore.setState({ activeTenant: 't1' })
    renderIntel(<StatusBar />)
    const usage = await within(bar()).findByRole('group', {
      name: 'Claude Code usage',
    })
    expect(usage).toHaveTextContent('58% 5h')
    expect(usage).toHaveTextContent('41% wk')
  })

  it("shows each tool's 5-hour and weekly use as the tool reported it, and no guess", async () => {
    state.superadmin = true
    useTenantStore.setState({ activeTenant: 't1' })
    renderIntel(<StatusBar />)
    const usage = await within(bar()).findByRole('group', {
      name: 'Claude Code usage',
    })
    expect(usage).toHaveTextContent('58% 5h')
    expect(usage).toHaveTextContent('41% wk')
    // The tool is its mark (the group's name says it), each window a figure and a meter.
    expect(within(usage).getByTestId('tool-mark')).toBeInTheDocument()
    expect(usage.querySelectorAll('[data-slot="meter"]')).toHaveLength(2)
    // A model-scoped window is the tool's detail, not the bar's.
    expect(usage).not.toHaveTextContent('12%')
    // A tool that reported nothing has no usage: never 0%.
    expect(
      within(bar()).queryByRole('group', { name: 'Codex usage' }),
    ).toBeNull()
  })
})

// S3: a window at or past its limit is drawn over the limit, in the failure tone, beside
// the figure that says it; one near its limit stays amber.
it('draws a window at or past 100 % as over the limit', async () => {
  state.superadmin = true
  state.usagePercent = 104
  useTenantStore.setState({ activeTenant: 't1' })
  renderIntel(<StatusBar />)
  const usage = await within(bar()).findByRole('group', {
    name: 'Claude Code usage',
  })
  expect(usage).toHaveTextContent('104% 5h')
  const [fiveHours, week] = [
    ...usage.querySelectorAll('[data-slot="meter"]'),
  ].map((m) => m.firstElementChild!)
  expect(fiveHours).toHaveClass('bg-bad')
  expect(fiveHours).not.toHaveClass('bg-warn')
  expect(week).toHaveClass('bg-text-2')
})

describe('the status bar asks nothing tenant-scoped before an organization is chosen', () => {
  it("reads the tools' usage only once an organization is active", async () => {
    state.superadmin = true
    const { rerender } = renderIntel(<StatusBar />)
    // A first-run estate with no organization: the engine would answer "tenant required".
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(providersRead).not.toHaveBeenCalled()
    useTenantStore.setState({ activeTenant: 't1' })
    rerender(<StatusBar />)
    await vi.waitFor(() => expect(providersRead).toHaveBeenCalled())
  })
})

it('refreshes usage every minute while visible and stops polling after unmount', async () => {
  vi.useFakeTimers()
  const visible = vi
    .spyOn(document, 'visibilityState', 'get')
    .mockReturnValue('visible')
  try {
    state.superadmin = true
    useTenantStore.setState({ activeTenant: 't1' })
    const { unmount } = renderIntel(<StatusBar />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(providersRead).toHaveBeenCalledTimes(1)
    state.usagePercent = 73
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(
      within(bar()).getByRole('group', { name: 'Claude Code usage' }),
    ).toHaveTextContent('73% 5h')
    expect(providersRead).toHaveBeenCalledTimes(2)
    expect(providersRead).toHaveBeenLastCalledWith(
      't1',
      expect.any(AbortSignal),
      true,
    )
    visible.mockReturnValue('hidden')
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(providersRead).toHaveBeenCalledTimes(2)
    visible.mockReturnValue('visible')
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(providersRead).toHaveBeenCalledTimes(3)
    unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(providersRead).toHaveBeenCalledTimes(3)
  } finally {
    visible.mockRestore()
    vi.useRealTimers()
  }
})

it('polls pending usage after ten seconds, then returns to the minute interval', async () => {
  vi.useFakeTimers()
  try {
    state.superadmin = true
    state.refreshing = true
    useTenantStore.setState({ activeTenant: 't1' })
    renderIntel(<StatusBar />)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1)
    })
    expect(providersRead).toHaveBeenCalledTimes(1)
    state.refreshing = false
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(providersRead).toHaveBeenCalledTimes(2)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(10_000)
    })
    expect(providersRead).toHaveBeenCalledTimes(2)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(50_000)
    })
    expect(providersRead).toHaveBeenCalledTimes(3)
  } finally {
    vi.useRealTimers()
  }
})

describe('Stop all lives in the status bar while a session runs', () => {
  it('is absent while no session runs', () => {
    renderIntel(<StatusBar />)
    expect(within(bar()).queryByRole('button', { name: 'Stop all' })).toBeNull()
  })

  it('is absent while the only sessions alive are idle, and offered once one works', async () => {
    // Two pinned sessions wait for nothing: alive, so the stop would end them, but none
    // works or waits for a person.
    state.running = 2
    const { rerender } = renderIntel(<StatusBar />)
    expect(within(bar()).queryByRole('button', { name: 'Stop all' })).toBeNull()
    state.live = 1
    state.running = 3
    rerender(<StatusBar />)
    const user = userEvent.setup()
    await user.click(within(bar()).getByRole('button', { name: 'Stop all' }))
    // What it stops is unchanged: every session alive, the idle ones too.
    expect(
      await screen.findByRole('dialog', { name: 'Stop all agents?' }),
    ).toHaveTextContent('3 open sessions stop.')
  })

  it('is present while one runs, as a quiet control', () => {
    state.live = 1
    renderIntel(<StatusBar />)
    const stop = within(bar()).getByRole('button', { name: 'Stop all' })
    // No fill and no outline in the danger or accent colour: red only on hover.
    for (const loud of ['bg-bad', 'bg-danger', 'bg-accent', 'border-bad'])
      expect(stop.classList.contains(loud), loud).toBe(false)
  })

  it('opens a confirmation that says how many sessions stop, and stops on confirm', async () => {
    state.live = 3
    engage.mockResolvedValue({ id: 'ks-1', revoked_approvals: 3 })
    const done = vi.spyOn(toast, 'success')
    const queryClient = createTestQueryClient()
    const invalidate = vi.spyOn(queryClient, 'invalidateQueries')
    const user = userEvent.setup()
    renderIntel(<StatusBar />, { queryClient })
    await user.click(within(bar()).getByRole('button', { name: 'Stop all' }))
    const sheet = await screen.findByRole('dialog', {
      name: 'Stop all agents?',
    })
    expect(sheet).toHaveTextContent('3 open sessions stop.')
    // What the stop cancels, and what it keeps, said before it happens.
    expect(sheet).toHaveTextContent(
      'the pending approval requests of those sessions and of agent actions are canceled',
    )
    expect(sheet).toHaveTextContent(
      'requests a person filed outside a session stay pending',
    )
    expect(engage).not.toHaveBeenCalled()
    await user.click(
      within(sheet).getByRole('button', { name: 'Stop all agents' }),
    )
    // The stop goes to the tenant it was asked in.
    expect(engage).toHaveBeenCalledWith(
      expect.objectContaining({ scope_kind: 'estate' }),
      { tenant: 't1' },
    )
    // The stop answers how many requests it canceled, and the console says it and drops
    // them at once: Now and Rules read the approvals again instead of 30 s later.
    await vi.waitFor(() =>
      expect(done).toHaveBeenCalledWith(
        'Kill switch engaged',
        expect.objectContaining({
          description: expect.stringContaining(
            '3 pending approval requests canceled',
          ),
        }),
      ),
    )
    expect(invalidate).toHaveBeenCalledWith({
      queryKey: ['governance', 't1', 'approvals'],
    })
  })

  it('is not offered to a principal who may not engage the stop', () => {
    state.live = 1
    state.denied.add('governance:killswitch:admin')
    renderIntel(<StatusBar />)
    expect(within(bar()).queryByRole('button', { name: 'Stop all' })).toBeNull()
  })

  it('is not offered while every agent is already stopped', () => {
    state.live = 1
    state.estate = true
    renderIntel(<StatusBar />)
    expect(within(bar()).queryByRole('button', { name: 'Stop all' })).toBeNull()
  })
})

describe('the status bar says when the AI tools could not be read', () => {
  it('says nothing while the tools were read', async () => {
    renderIntel(<StatusBar />)
    await new Promise((resolve) => setTimeout(resolve, 0))
    expect(within(bar()).queryByText(/AI tools not read/)).toBeNull()
  })
})
