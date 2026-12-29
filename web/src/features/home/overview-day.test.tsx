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
// The boxes other folders add are read in their own tests; here only the page's own are drawn.
vi.mock('./overview-figures', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./overview-figures')>()),
  OVERVIEW_BOXES: [],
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

// The Overview's sessions at work, its Finished today rows with the result and the pull
// request, and the day in its sentence.
/** The licensed build at Engineer: the Usage place opens, so a session's cost is told. A pending or
 * Community answer closes Usage (a pending license is closed) and the Overview tells no money. */
const usageOpens = () =>
  vi
    .spyOn(authApi, 'serverInfo')
    .mockResolvedValue(serverInfoWithLicense('engineer') as never)

describe('Overview: At work now, Finished today and the day', () => {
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

  it('shows every session at work, each with its last words and its cost, and the way to all', async () => {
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
    const running = await screen.findByRole('region', { name: 'At work now' })
    const tiles = await within(running).findAllByTestId('home-running-tile')
    expect(tiles).toHaveLength(4)
    expect(
      within(running).getByRole('link', { name: /All sessions/ }),
    ).toHaveAttribute('href', '/sessions')
    const withWords = tiles.find((tile) =>
      tile.textContent?.includes('Draft the March reminders'),
    )
    expect(withWords).toHaveTextContent('$2.75')
    // A launched session's cost is told where the Usage place opens (useUsagePath), a
    // licensed-build page: a tree without it tells none.
    await waitFor(() =>
      expect(running.textContent?.includes('$0.42')).toBe(
        HOLDS_EDITION_FOLDERS,
      ),
    )
  })

  it('folds what is past the sixth under a count, with the way to all', async () => {
    stub(
      Array.from({ length: 8 }, (_, n) =>
        run({ run_ref: `r${n}`, name: `Run ${n}` }),
      ),
    )
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'At work now' })
    expect(
      await within(running).findAllByTestId('home-running-tile'),
    ).toHaveLength(6)
    expect(running).toHaveTextContent('2 more at work')
    expect(
      within(running).getByRole('link', { name: /All sessions/ }),
    ).toHaveAttribute('href', '/sessions')
  })

  // Money is told where the Usage place opens, a licensed-build page: a tree without it
  // tells no launched session's cost.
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
      const running = await screen.findByRole('region', { name: 'At work now' })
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
    const running = await screen.findByRole('region', { name: 'At work now' })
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
  /** The set the engine gives a member: its sessions, no Usage and no ledger. */
  const MEMBER = new Set([
    'sessions:workspace:read',
    'sessions:workspace:write',
    'sessions:run:read',
    'sessions:run:write',
    'sessions:stop:write',
    'sessions:output:read',
    'sessions:live:read',
    'sessions:profile:read',
  ])
  const fact = (key: string) =>
    document.querySelector(`[data-testid="home-day"] [data-fact="${key}"]`)

  // Money is the Usage place's, a licensed-build page.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'where Usage opens, says the day in one sentence, each fact once and linked to its page',
    async () => {
      usageOpens()
      twoRuns()
      renderIntel(<HomeView />)
      const day = await screen.findByTestId('home-day')
      await waitFor(() => {
        expect(day).toHaveTextContent('Nothing waits for you.')
        expect(day).toHaveTextContent('1 session is at work.')
        expect(day).toHaveTextContent('Today’s sessions cost $1.50.')
        expect(day).toHaveTextContent('1 session failed today.')
      })
      expect(
        within(day).getByRole('link', {
          name: 'Today’s sessions cost $1.50.',
        }),
      ).toHaveAttribute('href', '/usage')
      expect(
        within(day).getByRole('link', { name: '1 session failed today.' }),
      ).toHaveAttribute('href', '/sessions')
      // No tile says any of it again.
      const organization = await screen.findByRole('region', {
        name: 'Your organization',
      })
      expect(organization).not.toHaveTextContent(/Sessions|Spend|\$/)
    },
  )

  it('says no cost of the day where the Usage place does not open, and the other facts stay', async () => {
    info('community')
    twoRuns()
    renderIntel(<HomeView />)
    const day = await screen.findByTestId('home-day')
    await waitFor(() => {
      expect(day).toHaveTextContent('1 session is at work.')
      expect(day).toHaveTextContent('1 session failed today.')
    })
    expect(fact('cost')).toBeNull()
    expect(day).not.toHaveTextContent(/\$/)
    expect(screen.queryByTestId('home-running-cost')).toBeNull()
    expect(
      screen.queryByRole('region', { name: 'Your organization' }),
    ).toBeNull()
    expect(screen.queryByTestId('home-license')).toBeNull()
  })

  it('says no cost of the day to a person Usage does not open for', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    authState.can = (p) => MEMBER.has(p)
    renderIntel(<HomeView />)
    const day = await screen.findByTestId('home-day')
    await waitFor(() => expect(day).toHaveTextContent('1 session is at work.'))
    expect(day).not.toHaveTextContent(/\$/)
  })

  it('says nothing works, rather than a zero', async () => {
    stub([])
    renderIntel(<HomeView />)
    const day = await screen.findByTestId('home-day')
    await waitFor(() =>
      expect(day).toHaveTextContent(
        'Nothing waits for you. No session is at work.',
      ),
    )
    expect(day).not.toHaveTextContent(/\b0\b/)
  })

  // The engine counts the tool calls the policy refused since the person's midnight (the
  // ledger read that is not itself recorded).
  it('says how many tool calls the rules refused today, asked since local midnight', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    const blocks = vi
      .spyOn(auditApi, 'blocks')
      .mockResolvedValue({ count: 3, since: new Date().toISOString() })
    renderIntel(<HomeView />)
    const day = await screen.findByTestId('home-day')
    await waitFor(() =>
      expect(day).toHaveTextContent('Your rules refused 3 tool calls today.'),
    )
    const midnight = new Date()
    midnight.setHours(0, 0, 0, 0)
    expect(blocks).toHaveBeenCalledWith({ since: midnight.toISOString() })
  })

  it('does not ask for the refused calls of a person the ledger does not open for, and says none', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    const blocks = vi.spyOn(auditApi, 'blocks')
    authState.can = (p) => MEMBER.has(p)
    renderIntel(<HomeView />)
    await screen.findByRole('region', { name: 'At work now' })
    expect(fact('refused')).toBeNull()
    expect(blocks).not.toHaveBeenCalled()
  })

  it('leaves the refused calls out, not at zero, when the count cannot be read', async () => {
    stub([run({ run_ref: 'r1', name: 'One' })])
    vi.spyOn(auditApi, 'blocks').mockRejectedValue(
      new ApiError(501, 'audit_filter_unavailable', 'unavailable'),
    )
    renderIntel(<HomeView />)
    await screen.findByRole('region', { name: 'At work now' })
    await waitFor(() => expect(auditApi.blocks).toHaveBeenCalled())
    expect(fact('refused')).toBeNull()
  })

  // The license is the last box while there is nothing to do about it, and comes before the
  // work when there is.
  it.each([
    ['last while it is valid', 'valid', false],
    ['first when there is none', 'none', true],
  ] as const)('puts the license %s', async (_, status, first) => {
    twoRuns()
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
      version: '1.0',
      engine: 'sqlite',
      setup_required: false,
      edition: 'enterprise',
      licensed_edition: status === 'none' ? 'community' : 'business',
      license: { status, licensee: status === 'none' ? '' : 'Acme' },
    } as never)
    renderIntel(<HomeView />)
    const license = await screen.findByTestId('home-license')
    const needs = screen.getByTestId('now-needs')
    const before =
      (license.compareDocumentPosition(needs) &
        Node.DOCUMENT_POSITION_FOLLOWING) !==
      0
    expect(before).toBe(first)
    expect(screen.getAllByTestId('home-license')).toHaveLength(1)
  })
})
