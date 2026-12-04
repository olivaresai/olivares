// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, waitFor, within } from '@/test/intel'
// NO hand-registered namespaces here. This file used to import `@/features/_intel`
// and `@/features/executive/i18n` for their side effect — which is precisely what
// home-view.tsx does NOT do, so the test read real English copy while the shipped
// front door printed `cost.deltaUp`. The modules that translate now register their
// own namespaces; if that regresses, this test goes red with the raw key.
import { auditApi } from '@/lib/api/endpoints'
import { ApiError } from '@/lib/api/errors'
import { governanceApi } from '@/features/governance/api'
import { gitpublishApi } from '@/features/gitpublish/api'
import { sessionsApi } from '@/features/sessions/api'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { authApi } from '@/lib/api/endpoints'
import {
  HOLDS_EDITION_FOLDERS,
  serverInfoWithLicense,
} from '@/test/edition-tree'
import { HomeView } from './home-view'
import './i18n'

// Render TanStack Router <Link> as a plain anchor (no RouterProvider in jsdom) — the
// established pattern across the view tests.
const panels = vi.hoisted(() => ({
  complianceView: undefined as undefined | (() => null),
}))
vi.mock('@/features/extensions', () => ({
  PANEL_EXTENSIONS: panels,
  FEATURE_EXTENSIONS: [],
}))

const navigate = vi.hoisted(() => vi.fn())
vi.mock('@tanstack/react-router', () => ({
  //useUrlState follows the location, so the mock has to answer it.
  useRouterState: () => '',
  // Home mounts `WorkComposer`, which navigates to the started run.
  useNavigate: () => navigate,
  // The organization's figures link through AppLink, which asks for the router and does
  // without one.
  useRouter: () => undefined,
  // The double renders what the router would: the href with its search and the props a
  // tile or a row puts on its link (its test id among them), never `to` alone.
  Link: ({
    children,
    to,
    search,
    ...rest
  }: {
    children: ReactNode
    to: string
    search?: Record<string, string>
  } & Record<string, unknown>) => {
    const query = new URLSearchParams(search ?? {}).toString()
    return (
      <a href={query ? `${to}?${query}` : to} {...rest}>
        {children}
      </a>
    )
  },
}))

// A mutable auth value the container reads — flip `can` per test to assert RBAC gating.
const authState = vi.hoisted(() => ({
  can: (_p: string): boolean => true,
  activeTenant: 'demo' as string | null,
  // The tools' own status is a system administrator's read (useToolStatus).
  isSuperadmin: true,
  principal: { superadmin: true, grants: [] } as {
    superadmin: boolean
    grants: never[]
    actor?: string
    kind?: string
    user_id?: string
    display_name?: string
    email?: string
  },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))

afterEach(() => {
  panels.complianceView = undefined

  vi.restoreAllMocks()
  navigate.mockReset()
  authState.can = () => true
  authState.isSuperadmin = true
  authState.principal = { superadmin: true, grants: [] }
  vi.useRealTimers()
})

const page = (items: unknown[], has_more = false) =>
  ({ items, has_more }) as never

// V3-V5: the Overview's Running tiles, its Finished today rows with the result and
// the pull request, and its Today column.
/** The licensed build at Engineer: the Usage place opens, so a session's cost is told. A pending or
 * Community answer closes Usage (a pending licence is closed) and the Overview tells no money. */
const usageOpens = () =>
  vi
    .spyOn(authApi, 'serverInfo')
    .mockResolvedValue(serverInfoWithLicense('engineer') as never)

describe('Overview: Running tiles, Finished today and Today', () => {
  const at = () => new Date().toISOString()
  const daysAgo = (n: number) =>
    new Date(Date.now() - n * 86_400_000).toISOString()
  const run = (over: Record<string, unknown>) => ({
    tenant_id: 'demo',
    state: 'running',
    provider_driver: 'claude',
    created_at: at(),
    last_activity_at: at(),
    cost_micro_usd: 420_000,
    ...over,
  })
  const live = (over: Record<string, unknown>) => ({
    attribution: 'legacy',
    cc_state: 'active',
    engine: 'claude',
    summary: '',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 2,
    tool_call_count: 2,
    first_event_at: at(),
    last_event_at: at(),
    duration_seconds: 0,
    critical: false,
    ...over,
  })
  const stub = (runs: unknown[], observed: unknown[] = []) => {
    authState.can = () => true
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page(observed))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page(runs))
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue(page([]))
    vi.spyOn(auditApi, 'blocks').mockResolvedValue({
      count: 0,
      since: new Date().toISOString(),
    })
  }

  it('shows Running as three tiles at most, each with its last words and its cost, and the way to all', async () => {
    usageOpens()
    stub(
      [1, 2, 3].map((n) => run({ run_ref: `r${n}`, name: `Run ${n}` })),
      [
        live({
          session_ref: 'sess-obs',
          summary: 'Draft the March reminders',
          cost_micro_usd: 2_750_000,
        }),
      ],
    )
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'Running' })
    const tiles = await within(running).findAllByTestId('home-running-tile')
    expect(tiles).toHaveLength(3)
    expect(
      within(running).getByRole('link', { name: /All sessions/ }),
    ).toHaveAttribute('href', '/sessions')
    const withWords = tiles.find((tile) =>
      tile.textContent?.includes('Draft the March reminders'),
    )
    // The observed session is one of the three most recent only by luck of the order:
    // when it is shown, its tile tells its cost.
    if (withWords) expect(withWords).toHaveTextContent('$2.75')
    // A launched session's cost is told where the Usage place opens (useUsagePath), a
    // licensed-build page: a tree without it tells none.
    expect(tiles.some((tile) => tile.textContent?.includes('$0.42'))).toBe(
      HOLDS_EDITION_FOLDERS,
    )
  })

  // Money is told where the Usage place opens, a licensed-build page: a tree without it
  // tells no launched session's cost (the case after the Today column's).
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'tells a launched session its cost on the tile, and a partly priced one as partial',
    async () => {
      usageOpens()
      stub([
        run({ run_ref: 'r-paid', name: 'Paid run' }),
        // Two runs of one session: one reported a cost, the other none.
        run({
          run_ref: 'r-a',
          name: 'Half priced',
          claude_session_id: 'sid-half',
          cost_micro_usd: 1_500_000,
        }),
        run({
          run_ref: 'r-b',
          name: 'Half priced',
          claude_session_id: 'sid-half',
          cost_micro_usd: undefined,
        }),
      ])
      renderIntel(<HomeView />)
      const running = await screen.findByRole('region', { name: 'Running' })
      const tiles = await within(running).findAllByTestId('home-running-tile')
      const cost = (name: string) =>
        within(
          tiles.find((tile) => tile.textContent?.includes(name)) as HTMLElement,
        ).queryByTestId('home-running-cost')
      expect(cost('Paid run')).toHaveTextContent('$0.42')
      expect(cost('Paid run')).not.toHaveTextContent('partial')
      // A subtotal is never printed as the whole cost.
      expect(cost('Half priced')).toHaveTextContent('$1.50 (partial)')
    },
  )

  it('tells what a running session said last on two lines, beside its tool', async () => {
    stub(
      [],
      [
        live({
          session_ref: 'sess-obs',
          summary: 'Draft the March reminders',
          cost_micro_usd: 2_750_000,
        }),
      ],
    )
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'Running' })
    const tile = await within(running).findByTestId('home-running-tile')
    expect(tile).toHaveTextContent('Draft the March reminders')
    expect(tile).toHaveTextContent('$2.75')
    const words = within(tile).getByTestId('home-running-words')
    expect(words.className).toMatch(/line-clamp-2/)
    expect(within(tile).getByTestId('home-running-tool')).toBeInTheDocument()
  })

  it('lists what ended today as Finished today, each once, with its result in a sentence', async () => {
    stub(
      [
        run({
          run_ref: 'r-done',
          state: 'stopped',
          name: 'Nightly report',
          claude_session_id: 'sess-done',
          last_activity_at: at(),
        }),
        run({
          run_ref: 'r-old',
          state: 'stopped',
          name: 'Last week report',
          created_at: daysAgo(3),
          last_activity_at: daysAgo(3),
        }),
      ],
      [
        live({
          session_ref: 'sess-done',
          cc_state: 'ended',
          summary: 'Sent the 14 reminders',
        }),
      ],
    )
    renderIntel(<HomeView />)
    const finished = await screen.findByRole('region', {
      name: 'Finished today',
    })
    const row = within(finished).getByText('Nightly report').closest('li')!
    expect(row).toHaveTextContent('Sent the 14 reminders')
    expect(within(finished).queryByText('Last week report')).toBeNull()
    const recent = await screen.findByRole('region', { name: 'Recent' })
    expect(within(recent).getByText('Last week report')).toBeInTheDocument()
    expect(within(recent).queryByText('Nightly report')).toBeNull()
  })

  it('tags a finished session with the pull request its work opened', async () => {
    stub([
      run({
        run_ref: 'r-done',
        state: 'stopped',
        name: 'Nightly report',
        last_activity_at: at(),
      }),
    ])
    vi.spyOn(gitpublishApi, 'targets').mockResolvedValue(
      page([{ id: 'tgt-1', repository: 'acme/web', host: 'github' }]),
    )
    vi.spyOn(gitpublishApi, 'intents').mockResolvedValue(
      page([
        {
          id: 'int-1',
          target_id: 'tgt-1',
          effect: 'pull_request',
          state: 'applied',
          session_run: 'r-done',
          requested: {},
          observed: {
            present: true,
            merged: false,
            number: 42,
            url: 'https://github.com/acme/web/pull/42',
          },
        },
        {
          id: 'int-2',
          target_id: 'tgt-1',
          effect: 'pull_request',
          state: 'applied',
          session_run: 'another-run',
          requested: {},
          observed: {
            present: true,
            merged: false,
            number: 7,
            url: 'https://github.com/acme/web/pull/7',
          },
        },
      ]),
    )
    renderIntel(<HomeView />)
    const finished = await screen.findByRole('region', {
      name: 'Finished today',
    })
    const tag = await within(finished).findByRole('link', { name: /PR #42/ })
    expect(tag).toHaveAttribute('href', 'https://github.com/acme/web/pull/42')
    expect(within(finished).queryByText(/PR #7/)).toBeNull()
  })

  // Usage opens from Engineer, and only the licensed build (server-info edition «enterprise»)
  // holds an edition above Community; that build draws the organization's figures, whose
  // Sessions and Spend are the Usage place's. So no real server has Usage open without them
  // (the Community build has no Usage, the case below for a tree without it): at Engineer the
  // Today column holds what the organization strip does not (the sessions of today among it),
  // and the strip tells the sessions working now and the cost.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'at Engineer the Today column holds the sessions of today, approvals waiting and failed, and the organization strip tells the sessions working now and the cost',
    async () => {
      usageOpens()
      stub([
        run({ run_ref: 'r1', name: 'One', cost_micro_usd: 1_000_000 }),
        run({
          run_ref: 'r2',
          name: 'Two',
          state: 'failed',
          cost_micro_usd: 500_000,
        }),
      ])
      renderIntel(<HomeView />)
      const organization = await screen.findByRole('region', {
        name: 'Your organization',
      })
      expect(
        await within(organization).findByRole('link', {
          name: /^Sessions\s+\d+\s*Working now$/,
        }),
      ).toBeInTheDocument()
      expect(
        await within(organization).findByRole('link', {
          name: /^Spend\s+\$1\.50\s*Spent today by sessions$/,
        }),
      ).toHaveAttribute('href', '/usage')
      const today = await screen.findByRole('region', { name: 'Today' })
      const figure = (label: string) =>
        within(today).getByText(label).closest('[data-slot="figure"]')
      await waitFor(() => expect(figure('Failed')).toHaveTextContent('1'))
      expect(figure('Approvals waiting')).toHaveTextContent('0')
      // The sessions of today are not the organization's «working now»: the strip keeps them,
      // as on every console. The cost is the organization's, told once.
      expect(figure('Sessions')).toHaveTextContent('2')
      expect(within(today).queryByText('Cost')).toBeNull()
      expect(today).not.toHaveTextContent(/\$/)
    },
  )

  // The Community tree has no Usage place: the Overview tells no money there but what an
  // observed session reported itself; the Today column still holds the sessions, the
  // approvals waiting and the failures.
  it.skipIf(HOLDS_EDITION_FOLDERS)(
    'on a tree without the Usage place the tiles and the Today column tell no launched cost, and the other figures stay',
    async () => {
      stub([
        run({ run_ref: 'r1', name: 'One', cost_micro_usd: 1_000_000 }),
        run({
          run_ref: 'r2',
          name: 'Two',
          state: 'failed',
          cost_micro_usd: 500_000,
        }),
      ])
      const { container } = renderIntel(<HomeView />)
      const today = await screen.findByRole('region', { name: 'Today' })
      const figure = (label: string) =>
        within(today).getByText(label).closest('[data-slot="figure"]')
      await waitFor(() => expect(figure('Sessions')).toHaveTextContent('2'))
      expect(figure('Approvals waiting')).toHaveTextContent('0')
      expect(figure('Failed')).toHaveTextContent('1')
      expect(within(today).queryByText('Cost')).toBeNull()
      const running = screen.getByRole('region', { name: 'Running' })
      expect(within(running).getByText('One')).toBeInTheDocument()
      expect(screen.queryByTestId('home-running-cost')).toBeNull()
      expect(container).not.toHaveTextContent(/\$/)
    },
  )

  // Overview has two columns. The organization's figures (admin-figures.tsx, ruling
  // A2 row 2.4) stay in the main column on the licensed build; the Today column then holds
  // what they do not show (the sessions of today among it: they tell the ones working now),
  // and on any other console it holds the cost too: every figure is drawn once, none is dropped.
  const info = (edition: 'enterprise' | 'community') =>
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      version: '1.0',
      engine: 'sqlite',
      setup_required: false,
      edition,
      licensed_edition: edition === 'enterprise' ? 'business' : undefined,
      license: { status: 'valid', licensee: 'Acme' },
    } as never)
  const twoRuns = () =>
    stub([
      run({ run_ref: 'r1', name: 'One', cost_micro_usd: 1_000_000 }),
      run({
        run_ref: 'r2',
        name: 'Two',
        state: 'failed',
        cost_micro_usd: 500_000,
      }),
    ])

  // The organization's Spend tile is the Usage page's, a licensed-build page.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'for an administrator of the licensed build the Today column holds the sessions of today, approvals waiting and failed, and the organization figures keep the sessions working now and the cost in the main column',
    async () => {
      info('enterprise')
      twoRuns()
      renderIntel(<HomeView />)
      const organization = await screen.findByRole('region', {
        name: 'Your organization',
      })
      expect(
        within(organization).getByRole('link', {
          name: /^Sessions \d+\s*Working now$/,
        }),
      ).toBeInTheDocument()
      expect(
        await within(organization).findByRole('link', { name: /^Spend / }),
      ).toBeInTheDocument()
      const today = await screen.findByRole('region', { name: 'Today' })
      await waitFor(() =>
        expect(
          within(today).getByText('Failed').closest('[data-slot="figure"]'),
        ).toHaveTextContent('1'),
      )
      expect(
        within(today)
          .getByText('Approvals waiting')
          .closest('[data-slot="figure"]'),
      ).toHaveTextContent('0')
      // The figures a member's strip has: the sessions of today stay (the organization tells
      // the ones working now); the cost is the organization's, told once.
      expect(
        within(today).getByText('Sessions').closest('[data-slot="figure"]'),
      ).toHaveTextContent('2')
      expect(within(today).queryByText('Cost')).toBeNull()
      expect(today).not.toHaveTextContent(/\$/)
      // Two columns: the organization sits in the main one, Today beside it.
      expect(today.contains(organization)).toBe(false)
      expect(organization.contains(today)).toBe(false)
    },
  )

  // The Today column's Cost is the Usage place's too (the case above for a tree without it),
  // and Usage, the usage across sessions, is Olivares AI Engineer (EDITIONS U2): a Community
  // server's Today column tells the sessions and no cost; a session's own cost stays in that
  // session (U1).
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'for everyone else on Community the Today column shows the sessions and no cost, and there is no organization section',
    async () => {
      info('community')
      twoRuns()
      renderIntel(<HomeView />)
      const today = await screen.findByRole('region', { name: 'Today' })
      const figure = (label: string) =>
        within(today).getByText(label).closest('[data-slot="figure"]')
      await waitFor(() => expect(figure('Sessions')).toHaveTextContent('2'))
      expect(within(today).queryByText('Cost')).toBeNull()
      expect(today).not.toHaveTextContent(/\$/)
      expect(figure('Approvals waiting')).toHaveTextContent('0')
      expect(figure('Failed')).toHaveTextContent('1')
      expect(
        screen.queryByRole('region', { name: 'Your organization' }),
      ).toBeNull()
    },
  )

  it('leaves the cost out of the Today column for a person Usage does not open for', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    // The set the engine gives a member: its sessions, no Usage.
    const member = new Set([
      'sessions:workspace:read',
      'sessions:workspace:write',
      'sessions:run:read',
      'sessions:run:write',
      'sessions:stop:write',
      'sessions:output:read',
      'sessions:live:read',
      'sessions:profile:read',
    ])
    authState.can = (p) => member.has(p)
    renderIntel(<HomeView />)
    const today = await screen.findByRole('region', { name: 'Today' })
    expect(today).not.toHaveTextContent(/\$/)
  })

  // V5 «blocks»: the engine counts the tool calls the policy refused since the
  // person's midnight (the ledger read that is not itself recorded).
  it('tells the blocked calls of today in the Today column, asked since local midnight', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    const blocks = vi
      .spyOn(auditApi, 'blocks')
      .mockResolvedValue({ count: 3, since: new Date().toISOString() })
    renderIntel(<HomeView />)
    const today = await screen.findByRole('region', { name: 'Today' })
    await waitFor(() =>
      expect(
        within(today)
          .getByText('Blocked calls')
          .closest('[data-slot="figure"]'),
      ).toHaveTextContent('3'),
    )
    const midnight = new Date()
    midnight.setHours(0, 0, 0, 0)
    expect(blocks).toHaveBeenCalledWith({ since: midnight.toISOString() })
  })

  // The organization figures do not tell the blocked calls: for an administrator of the
  // licensed build they stay in the Today column, beside approvals waiting and failed.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'keeps the blocked calls in the Today column of an administrator of the licensed build, not in the organization figures',
    async () => {
      info('enterprise')
      stub([run({ run_ref: 'r1', name: 'One' })])
      vi.spyOn(auditApi, 'blocks').mockResolvedValue({
        count: 4,
        since: new Date().toISOString(),
      })
      renderIntel(<HomeView />)
      const organization = await screen.findByRole('region', {
        name: 'Your organization',
      })
      const today = await screen.findByRole('region', { name: 'Today' })
      await waitFor(() =>
        expect(
          within(today)
            .getByText('Blocked calls')
            .closest('[data-slot="figure"]'),
        ).toHaveTextContent('4'),
      )
      expect(within(today).getByText('Approvals waiting')).toBeInTheDocument()
      // The sessions of today stay beside them: the organization tells the ones working now.
      expect(within(today).getByText('Sessions')).toBeInTheDocument()
      expect(within(organization).queryByText('Blocked calls')).toBeNull()
    },
  )

  it('does not ask for the blocked calls of a person the ledger does not open for, and draws no figure', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    const blocks = vi.spyOn(auditApi, 'blocks')
    const member = new Set([
      'sessions:workspace:read',
      'sessions:workspace:write',
      'sessions:run:read',
      'sessions:run:write',
      'sessions:stop:write',
      'sessions:output:read',
      'sessions:live:read',
      'sessions:profile:read',
    ])
    authState.can = (p) => member.has(p)
    renderIntel(<HomeView />)
    const today = await screen.findByRole('region', { name: 'Today' })
    expect(within(today).queryByText('Blocked calls')).toBeNull()
    expect(blocks).not.toHaveBeenCalled()
  })

  it('leaves the blocked calls out, not at zero, when the count cannot be read', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    vi.spyOn(auditApi, 'blocks').mockRejectedValue(
      new ApiError(501, 'audit_filter_unavailable', 'unavailable'),
    )
    renderIntel(<HomeView />)
    const today = await screen.findByRole('region', { name: 'Today' })
    await within(today).findByText('Sessions')
    await waitFor(() => expect(auditApi.blocks).toHaveBeenCalled())
    expect(within(today).queryByText('Blocked calls')).toBeNull()
  })
})
