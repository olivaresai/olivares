// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  renderIntel,
  screen,
  userEvent,
  waitFor,
  within,
} from '@/test/intel'
import { expectNoRawI18nKeys } from '@/test/i18n-keys'
import { switchSessionTenant } from '@/test/tenant-switch'
import { onlineManager } from '@tanstack/react-query'
import { useTenantStore } from '@/stores/tenant'
// NO hand-registered namespaces here. This file used to import `@/features/_intel`
// and `@/features/executive/i18n` for their side effect — which is precisely what
// home-view.tsx does NOT do, so the test read real English copy while the shipped
// front door printed `cost.deltaUp`. The modules that translate now register their
// own namespaces; if that regresses, this test goes red with the raw key.
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { auditApi, authApi } from '@/lib/api/endpoints'
import { governanceApi } from '@/features/governance/api'
import { sessionsApi } from '@/features/sessions/api'
import { agentOpsApi } from '@/lib/api/sessions/api'
import engineToolsFixture from '@/features/agentops/engine-tools.fixture.json'
import {
  sessionTools,
  setEngineTools,
  toolName,
} from '@/lib/api/sessions/engine-tools'
import { EngineToolsComing } from '@/lib/api/sessions/engine-tools-coming'
import { useNewSessionDialog } from '@/features/first-hour/new-session-store'
import { useStepUpStore } from '@/stores/step-up'
import { useClientSettings } from '@/features/settings/preferences'
import {
  HOLDS_EDITION_FOLDERS,
  serverInfoWithLicense,
} from '@/test/edition-tree'
import { HomeView } from './home-view'
import {
  engineListWorkspaces,
  registeredFolders,
} from '@/features/first-hour/folders.fixture'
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
  // The Overview's figures link through AppLink, which asks for the router and does without one.
  useRouter: () => undefined,
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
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
  useTenantStore.getState().clear()
  authState.activeTenant = 'demo'

  vi.restoreAllMocks()
  navigate.mockReset()
  authState.can = () => true
  authState.isSuperadmin = true
  authState.principal = { superadmin: true, grants: [] }
  vi.useRealTimers()
})

/** The licensed build at Engineer: the Usage place opens, so the Overview tells its day's cost.
 * A pending or Community answer closes Usage (a pending license is closed). */
const usageOpens = () =>
  vi
    .spyOn(authApi, 'serverInfo')
    .mockResolvedValue(serverInfoWithLicense('engineer') as never)

/** The home at 15:00 local time: the greeting is the afternoon's. */
const atAfternoon = () => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(new Date(2026, 10, 12, 15, 0))
}

const page = (items: unknown[], has_more = false) =>
  ({ items, has_more }) as never

/** A pending approval the Overview lists under Needs you. */
const pendingApproval = (id: string) => ({
  id,
  action: 'claude.hook.tool',
  subject_kind: 'claude.tool',
  requested_by: 'user:sam',
  review: { tool: 'Command', text: 'pnpm test' },
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  escalated: false,
})

describe('Overview: what needs you, what runs, what ended', () => {
  const now = () => new Date().toISOString()
  const run = (over: Record<string, unknown>) => ({
    tenant_id: 'demo',
    state: 'running',
    provider_driver: 'claude',
    created_at: now(),
    last_activity_at: now(),
    proof: { ledger_entries: 4, chain_verified: true },
    ...over,
  })
  const estate = () => {
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(
      page([
        run({
          run_ref: 'r1',
          name: 'Refactor cart totals',
          cost_micro_usd: 1_420_000,
          acts_for: { kind: 'user', user_id: 'u-lena' },
        }),
        run({
          run_ref: 'r2',
          name: 'Reconcile invoice export',
          cost_micro_usd: 880_000,
          acts_for: { kind: 'user', user_id: 'u-marc' },
        }),
        run({
          run_ref: 'r3',
          name: 'Nightly dependency audit',
          cost_micro_usd: 120_000,
          acts_for: { kind: 'automation' },
        }),
      ]),
    )
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(
      page([
        {
          id: 'ap-migrate',
          action: 'claude.hook.tool',
          subject_kind: 'claude.tool',
          requested_by: 'user:marc',
          review: {
            tool: 'Command',
            text: 'pnpm db:migrate --env payments-staging',
          },
          status: 'pending',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
        },
        {
          id: 'ap-network',
          action: 'claude.hook.tool',
          subject_kind: 'claude.tool',
          requested_by: 'user:sam',
          review: {
            tool: 'Command',
            text: 'curl -sI https://registry.terraform.io/v1/providers',
          },
          status: 'pending',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
        },
      ]),
    )
    vi.spyOn(auditApi, 'recent').mockResolvedValue({
      items: [],
      head_seq: 12408,
    })
  }

  it('Overview is the day in a sentence, Needs you, At work now and Finished today', async () => {
    usageOpens()
    estate()
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue(
      page([
        run({ run_ref: 'r1', name: 'Refactor cart totals' }),
        run({
          run_ref: 'r4',
          state: 'failed',
          name: 'Cart rounding',
          cost_micro_usd: 100_000,
        }),
      ]),
    )
    renderIntel(<HomeView />)
    const day = await screen.findByTestId('home-day')
    await waitFor(() => {
      expect(day).toHaveTextContent('2 things wait for you.')
      expect(day).toHaveTextContent('1 session is at work.')
      expect(day).toHaveTextContent('1 session failed today.')
    })
    // Money is told only where Usage opens: a tree without the Usage page says none, under
    // any license.
    if (HOLDS_EDITION_FOLDERS)
      await waitFor(() =>
        expect(day).toHaveTextContent('Today’s sessions cost $0.10.'),
      )
    else expect(day).not.toHaveTextContent(/cost/)
    expect(
      screen.getByRole('heading', { name: 'Needs you' }),
    ).toBeInTheDocument()
    const running = screen.getByRole('region', { name: 'At work now' })
    expect(running).toHaveTextContent('Refactor cart totals')
    const finished = screen.getByRole('region', { name: 'Finished today' })
    expect(finished).toHaveTextContent('Cart rounding')
    expect(screen.queryByTestId('estate-summary')).toBeNull()
    expect(screen.queryByTestId('now-start')).toBeNull()
    expect(screen.queryByText(/reported no cost/)).toBeNull()
    expect(screen.queryByTestId('estate-swimlane')).toBeNull()
  })

  it('the request takes one click', async () => {
    estate()
    const { container } = renderIntel(<HomeView />)
    // The flagged request, decided from here.
    const flagged = await screen.findByTestId('now-flagged-request')
    expect(flagged).toHaveTextContent('pnpm db:migrate --env payments-staging')
    expect(
      within(flagged).getByRole('button', { name: 'Approve once' }),
    ).toBeInTheDocument()
    expectNoRawI18nKeys(container)
  })

  it('one filled orange control: the first request, and New session only when none waits', async () => {
    estate()
    const { container } = renderIntel(<HomeView />)
    await screen.findByTestId('now-flagged-request')
    const orange = () =>
      [...container.querySelectorAll('button, a')].filter((el) =>
        el.classList.contains('bg-accent'),
      )
    await waitFor(() => expect(orange()).toHaveLength(1))
    expect(orange()[0]).toHaveTextContent('Approve once')
    expect(screen.getByRole('button', { name: 'New session' })).not.toHaveClass(
      'bg-accent',
    )
  })

  it('with nothing to decide, New session is the filled orange control', async () => {
    estate()
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
    const { container } = renderIntel(<HomeView />)
    await within(await screen.findByTestId('now-needs')).findByText(
      'Nothing waits for you.',
    )
    const orange = [...container.querySelectorAll('button, a')].filter((el) =>
      el.classList.contains('bg-accent'),
    )
    expect(orange).toHaveLength(1)
    expect(orange[0]).toHaveTextContent('New session')
  })

  it('a request the person raised steps aside: the next one they may decide carries Approve once', async () => {
    estate()
    // The first request was raised by user:marc (estate()); here Marc is signed in.
    authState.principal = {
      superadmin: true,
      grants: [],
      actor: 'user:marc',
      kind: 'user',
    }
    const { container } = renderIntel(<HomeView />)
    const flagged = await screen.findByTestId('now-flagged-request')
    expect(flagged).toHaveTextContent('registry.terraform.io')
    await waitFor(() =>
      expect(
        [...container.querySelectorAll('.bg-accent')].filter((el) =>
          el.matches('button, a'),
        ),
      ).toHaveLength(1),
    )
    expect(
      within(flagged).getByRole('button', { name: 'Approve once' }),
    ).toBeInTheDocument()
  })

  it('with only requests the person raised, nothing waits for them', async () => {
    estate()
    authState.principal = {
      superadmin: true,
      grants: [],
      actor: 'user:marc',
      kind: 'user',
    }
    const all = await governanceApi.listApprovals({ status: 'pending' })
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(
      page(all.items.filter((a) => a.requested_by === 'user:marc')),
    )
    renderIntel(<HomeView />)
    // Somebody else decides it, in the approval queue: it asks nothing of them here.
    expect(
      await within(await screen.findByTestId('now-needs')).findByText(
        'Nothing waits for you.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('now-approvals')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
  })

  // S1: the bar names the place on every page, so the page's one h1 is «Overview»; the
  // greeting and the sentence are the first lines of the content, a paragraph each.
  it('names the page Overview in its one h1 and greets the person in the content', async () => {
    estate()
    atAfternoon()
    authState.principal = {
      superadmin: true,
      grants: [],
      display_name: 'Ana Beltran',
      email: 'ana@example.com',
    }
    const { container } = renderIntel(<HomeView />)
    const headings = screen.getAllByRole('heading', { level: 1 })
    expect(headings).toHaveLength(1)
    expect(headings[0]).toHaveTextContent(/^Overview$/)
    expect(headings[0]).not.toHaveClass('sr-only')
    const greeting = container.querySelector('[data-slot="home-greeting"]')!
    expect(greeting).not.toBeNull()
    expect(greeting).toHaveTextContent('Good afternoon, Ana Beltran')
    await waitFor(() =>
      expect(greeting).toHaveTextContent('2 things wait for you.'),
    )
    // The greeting is a line of the page, before its first section, and no heading holds it.
    expect(greeting.querySelector('h1, h2, h3, h4, h5, h6')).toBeNull()
    for (const heading of screen.getAllByRole('heading'))
      expect(heading).not.toHaveTextContent(/Good afternoon/)
    expect(container.querySelector('[data-slot="page-header"] p')).toBeNull()
  })

  it('greets a person whose account has no name without one, never by an address', () => {
    estate()
    atAfternoon()
    authState.principal = {
      superadmin: true,
      grants: [],
      email: 'ana@example.com',
    }
    const { container } = renderIntel(<HomeView />)
    expect(
      container.querySelector('[data-slot="home-greeting"] p'),
    ).toHaveTextContent(/^Good afternoon$/)
    expect(screen.queryByText(/ana@example\.com/)).toBeNull()
  })

  it('offers New session as its one verb, opening the start composer the shell opens', async () => {
    estate()
    useNewSessionDialog.setState({ composing: false })
    renderIntel(<HomeView />)
    await userEvent.click(screen.getByRole('button', { name: 'New session' }))
    expect(useNewSessionDialog.getState().composing).toBe(true)
    expect(navigate).toHaveBeenCalledWith({ to: '/sessions' })
    useNewSessionDialog.setState({ composing: false })
  })

  it('a person who may not start a session is offered no New session', () => {
    estate()
    authState.can = (p) => p !== 'sessions:run:write'
    renderIntel(<HomeView />)
    expect(screen.queryByRole('button', { name: 'New session' })).toBeNull()
  })

  it('shows the last signed entries, and checks the chain only when the person asks', async () => {
    estate()
    vi.mocked(auditApi.recent).mockResolvedValue({
      items: [
        {
          id: 'e-1',
          seq: 12408,
          occurred_at: now(),
          actor: 'session:osn_01a0f8bd-e095-7203-b4fa-2b332c008029',
          actor_kind: 'agent',
          action: 'governance.approval.create',
          prev_hash: 'aaaaaaaaaaaa',
          hash: '4f9c21d07be3',
        },
      ],
      head_seq: 12408,
    })
    const verify = vi.spyOn(auditApi, 'verify').mockResolvedValue({
      ok: true,
      chain: { ok: true, checked: 12408 },
      checkpoints: { status: 'ok', checked: 3, latest_attested_seq: 12400 },
    } as never)
    renderIntel(<HomeView />)
    const record = await screen.findByRole('region', { name: 'Signed record' })
    // The entry of a session names it by its reference, never by what was said in it.
    expect(
      await within(record).findByText(/Session …2b332c008029/),
    ).toBeVisible()
    expect(within(record).getByText('4f9c21')).toHaveAttribute(
      'title',
      '4f9c21d07be3',
    )
    expect(verify).not.toHaveBeenCalled()
    await userEvent.click(
      within(record).getByRole('button', { name: 'Check it now' }),
    )
    expect(await within(record).findByText('Chain verified')).toBeVisible()
    expect(verify).toHaveBeenCalledTimes(1)
  })

  it('a role that may not read the ledger is shown neither the signed record nor the protection', async () => {
    estate()
    const recent = vi.mocked(auditApi.recent)
    authState.can = (p) => p !== 'audit:read'
    renderIntel(<HomeView />)
    await screen.findByRole('region', { name: 'At work now' })
    expect(screen.queryByTestId('home-signed-record')).toBeNull()
    expect(screen.queryByTestId('home-protection')).toBeNull()
    expect(recent).not.toHaveBeenCalled()
  })

  // The owner's ruling of 2026-11-15 (enterprise, area A2 row 2.4): one admin Overview
  // holds the license, health, people and findings. This case once pinned
  // «Overview reads nothing of health or spend» for every console; that holds now for a
  // Community console and for a role without the reads, and the licensed administrator's
  // Overview reads Health and Security (the case after it).
  it('on a Community console asks nothing of what the licensed Overview reads: inventory, security, compliance, health, kill switch, spend', async () => {
    estate()
    // By route, not by the owning module's client: the front door of a console that does
    // not hold those modules' folders must also read none of them.
    const get = vi.spyOn(http, 'get')
    const queryClient = createTestQueryClient()
    renderIntel(<HomeView />, { queryClient })
    await screen.findByTestId('now-flagged-request')
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    const left = [
      '/v1/m/inventory',
      '/v1/m/security',
      '/v1/m/compliance',
      '/v1/m/health',
      '/v1/m/governance/killswitch',
      '/v1/m/finops',
    ]
    const asked = get.mock.calls.map(([path]) => String(path))
    expect(
      asked.filter((path) => left.some((prefix) => path.startsWith(prefix))),
    ).toEqual([])
  })

  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'on the licensed build an administrator reads Health and Security findings here, of FinOps only the daily budget, and nothing of inventory, compliance or the kill switch',
    async () => {
      estate()
      vi.spyOn(authApi, 'serverInfo').mockResolvedValue({
        version: '1.0',
        engine: 'sqlite',
        setup_required: false,
        edition: 'enterprise',
        licensed_edition: 'business',
        license: { status: 'valid', licensee: 'Acme' },
      } as never)
      // By route, as the case above: the tiles come from the health and security folders.
      const real = http.get.bind(http)
      const get = vi
        .spyOn(http, 'get')
        .mockImplementation(((path: string, ...rest: never[]) =>
          path.startsWith('/v1/m/health/status')
            ? Promise.resolve({ items: [{ id: 'a', state: 'healthy' }] })
            : path.startsWith('/v1/m/security/findings')
              ? Promise.resolve({ items: [] })
              : real(path, ...rest)) as never)
      const queryClient = createTestQueryClient()
      renderIntel(<HomeView />, { queryClient })
      await screen.findByRole('link', {
        name: /^Health Healthy\s*Healthy: 1 of 1$/,
      })
      await waitFor(() => expect(queryClient.isFetching()).toBe(0))
      const asked = get.mock.calls.map(([path]) => String(path))
      expect(
        asked.filter((p) => p.startsWith('/v1/m/health/status')),
      ).toHaveLength(1)
      expect(
        asked.filter((p) => p.startsWith('/v1/m/security/findings')),
      ).toHaveLength(1)
      const left = [
        '/v1/m/inventory',
        '/v1/m/compliance',
        '/v1/m/governance/killswitch',
      ]
      expect(
        get.mock.calls
          .map(([path]) => String(path))
          .filter((path) => left.some((prefix) => path.startsWith(prefix))),
      ).toEqual([])
      // The Today box compares spend with the daily budget for the administrator
      // too, so the only FinOps read is that budget's (the list and a budget's status).
      expect(
        asked.filter(
          (p) =>
            p.startsWith('/v1/m/finops') &&
            !p.startsWith('/v1/m/finops/budgets'),
        ),
      ).toEqual([])
    },
  )

  // The Usage page is a licensed-build page: a tree without it says no cost.
  it.skipIf(!HOLDS_EDITION_FOLDERS)(
    'tells an administrator the sessions working and the cost of today once, in the sentence',
    async () => {
      estate()
      usageOpens()
      renderIntel(<HomeView />)
      const day = await screen.findByTestId('home-day')
      await waitFor(() => {
        expect(day).toHaveTextContent('3 sessions are at work.')
        expect(day).toHaveTextContent('Today’s sessions cost $2.42.')
      })
      expect(
        within(day).getByRole('link', { name: '3 sessions are at work.' }),
      ).toHaveAttribute('href', '/sessions')
      expect(screen.queryByRole('link', { name: /^Sessions \d+/ })).toBeNull()
      expect(screen.queryByRole('link', { name: /^Spend / })).toBeNull()
    },
  )
})

describe('Overview (RBAC gating + honest states)', () => {
  it('tells a role that reads the approval queue and decides nothing in it that nothing waits for it', async () => {
    authState.can = (p) => p === 'governance:approval:read'
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue({
      items: [
        {
          id: 'ap-9',
          action: 'deploy.promote',
          requested_by: 'user:grace',
          status: 'pending',
          required_approvals: 2,
          approve_count: 1,
          reject_count: 0,
          escalated: false,
        },
      ],
      has_more: false,
    } as never)
    renderIntel(<HomeView />)
    // The request waits for somebody else: it is in the approval queue, not here.
    expect(
      await within(await screen.findByTestId('now-needs')).findByText(
        'Nothing waits for you.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByTestId('now-approvals')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
    expect(screen.queryByText(/Nothing to show yet/i)).toBeNull()
  })

  it('shows the honest empty state when the role can read nothing', () => {
    authState.can = () => false
    renderIntel(<HomeView />)
    expect(screen.getByText(/Nothing to show yet/i)).toBeInTheDocument()
    // No regions, no fabricated numbers.
    expect(screen.queryByRole('link')).toBeNull()
  })

  it('does not add a 16 px stack gap above the work', () => {
    authState.can = () => false
    const { container } = renderIntel(<HomeView />)
    const page = container.querySelector('.gap-0')
    expect(page).not.toBeNull()
    expect(page!.className).not.toMatch(/\bgap-4\b/)
  })
})

describe('Overview — At work now and Recent rows', () => {
  // Overview reads two pages: the runs Olivares operates and the live sessions it observes.
  // A live session is an At work row and an ended one a Recent row. The header holds no lone
  // report button.
  const role = (p: string) =>
    p === 'sessions:live:read' ||
    p === 'sessions:run:read' ||
    p === 'sessions:account:read'
  const page = (items: unknown[]) => ({ items, has_more: false }) as never
  const today = () => new Date().toISOString()
  const running = () => ({
    run_ref: 'run-live',
    tenant_id: 'demo',
    state: 'running',
    name: 'Fix the flaky login test',
    provider_driver: 'claude',
    cost_micro_usd: 420_000,
    created_at: today(),
  })
  const ended = () => ({
    run_ref: 'run-done',
    tenant_id: 'demo',
    state: 'stopped',
    name: 'Nightly report',
    cost_micro_usd: 80_000,
    created_at: today(),
  })
  const stub = (runs: unknown[], live: unknown[] = []) => {
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page(live))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page(runs))
  }

  it('the header holds no lone Executive report button', async () => {
    authState.can = role
    stub([running(), ended()])
    const queryClient = createTestQueryClient()
    renderIntel(<HomeView />, { queryClient })
    expect(await screen.findByText('Nightly report')).toBeInTheDocument()
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(screen.queryByRole('link', { name: /Executive report/ })).toBeNull()
  })

  it('a live session is an At work row and one that ended today a Finished today row, each once', async () => {
    authState.can = role
    stub([running(), ended()])
    renderIntel(<HomeView />)
    const live = await screen.findByRole('region', { name: 'At work now' })
    expect(
      within(live).getByText('Fix the flaky login test'),
    ).toBeInTheDocument()
    expect(within(live).queryByText('Nightly report')).toBeNull()
    const finished = await screen.findByRole('region', {
      name: 'Finished today',
    })
    expect(within(finished).getByText('Nightly report')).toBeInTheDocument()
    expect(within(finished).queryByText('Fix the flaky login test')).toBeNull()
  })

  it('an idle session is not at work: the list counts what the sentence counts, the idle one is Recent', async () => {
    authState.can = role
    stub([
      running(),
      {
        ...running(),
        run_ref: 'run-idle',
        state: 'idle',
        name: 'Answered, awaiting input',
      },
    ])
    renderIntel(<HomeView />)
    const live = await screen.findByRole('region', { name: 'At work now' })
    expect(
      within(live).getByText('Fix the flaky login test'),
    ).toBeInTheDocument()
    expect(within(live).queryByText('Answered, awaiting input')).toBeNull()
    const recent = await screen.findByRole('region', { name: 'Recent' })
    expect(
      within(recent).getByText('Answered, awaiting input'),
    ).toBeInTheDocument()
  })

  it('when every session is live At work now is the one list: no empty Recent, and it links to all', async () => {
    authState.can = role
    stub([running()])
    renderIntel(<HomeView />)
    const live = await screen.findByRole('region', { name: 'At work now' })
    expect(
      within(live).getByText('Fix the flaky login test'),
    ).toBeInTheDocument()
    expect(
      within(live).getByRole('link', { name: /All sessions/ }),
    ).toHaveAttribute('href', '/sessions')
    expect(screen.queryByRole('region', { name: 'Recent' })).toBeNull()
  })

  it('a failed Recent read can be retried beside At work now', async () => {
    authState.can = role
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(
      page([
        {
          session_ref: 'sess-observed',
          attribution: 'legacy',
          cc_state: 'active',
          engine: 'codex',
          input_tokens: 0,
          output_tokens: 0,
          cost_micro_usd: 0,
          event_count: 1,
          tool_call_count: 0,
          first_event_at: today(),
          last_event_at: today(),
          duration_seconds: 1,
          critical: false,
        },
      ]),
    )
    const runs = vi
      .spyOn(agentOpsApi, 'listRuns')
      .mockRejectedValue(new ApiError(500, 'server_error', 'boom'))
    renderIntel(<HomeView />)
    await screen.findByRole('region', { name: 'At work now' })
    expect(
      await screen.findByText('Couldn’t load recent work'),
    ).toBeInTheDocument()
    runs.mockResolvedValue(page([]))
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await waitFor(() =>
      expect(screen.queryByText('Couldn’t load recent work')).toBeNull(),
    )
    expect(runs).toHaveBeenCalledTimes(2)
    expect(
      screen.getByRole('region', { name: 'At work now' }),
    ).toBeInTheDocument()
  })
  it.each([
    ['archived', { archived_at: '2026-10-20T09:00:00Z' }],
    ['snoozed', { snoozed_until: '2999-01-01T00:00:00Z' }],
    ['done', { done: true }],
  ] as const)(
    'leaves a %s session out of Needs you and the sentence',
    async (_, mark) => {
      authState.can = role
      stub(
        [
          {
            run_ref: 'run-snoozed',
            tenant_id: 'demo',
            state: 'running',
            claude_session_id: 'sess-snoozed',
            needs_person: {
              code: 'repeated_policy_denials',
              consecutive_denials: 3,
              total_denials: 3,
              reasons: ['Bash'],
            },
            ...mark,
            created_at: today(),
          },
        ],
        [
          {
            session_ref: 'sess-snoozed',
            live_ref: 'live-snoozed',
            attribution: 'legacy',
            cc_state: 'silent_evasion',
            input_tokens: 0,
            output_tokens: 0,
            cost_micro_usd: 0,
            event_count: 1,
            tool_call_count: 0,
            first_event_at: today(),
            last_event_at: today(),
            duration_seconds: 0,
          },
        ],
      )
      const queryClient = createTestQueryClient()
      renderIntel(<HomeView />, { queryClient })
      const needs = await screen.findByTestId('now-needs')
      await waitFor(() => expect(queryClient.isFetching()).toBe(0))
      expect(agentOpsApi.listRuns).toHaveBeenCalled()
      expect(within(needs).queryByTestId('now-needs-row')).toBeNull()
      expect(
        within(needs).getByText('Nothing waits for you.'),
      ).toBeInTheDocument()
      expect(screen.getByTestId('home-day')).toHaveTextContent(
        'Nothing waits for you.',
      )
    },
  )

  it('the sentence and Needs you count the same rows', async () => {
    usageOpens()
    authState.can = () => true
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(
      page([pendingApproval('ap-one'), pendingApproval('ap-two')]),
    )
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(
      page([
        {
          session_ref: 'sess-silent',
          attribution: 'legacy',
          cc_state: 'silent_evasion',
          engine: 'claude',
          input_tokens: 0,
          output_tokens: 0,
          cost_micro_usd: 0,
          event_count: 1,
          tool_call_count: 0,
          first_event_at: today(),
          last_event_at: today(),
          duration_seconds: 1,
          critical: false,
        },
      ]),
    )
    renderIntel(<HomeView />)
    const needs = await screen.findByTestId('now-needs')
    // Two pending approvals and one silent session: the box's count and the sentence's
    // read the same rows, so they say the same number.
    await waitFor(() => {
      const heading = within(needs).getByRole('heading', { name: 'Needs you' })
      expect(heading.nextElementSibling?.textContent).toBe('3')
      expect(screen.getByTestId('home-day')).toHaveTextContent(
        '3 things wait for you.',
      )
    })
  })

  it('the sentence says no waiting count when the live read fails but runs and approvals answer', async () => {
    authState.can = () => true
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(
      page([pendingApproval('ap-one'), pendingApproval('ap-two')]),
    )
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
    vi.spyOn(sessionsApi, 'live').mockRejectedValue(
      new ApiError(500, 'server_error', 'boom'),
    )
    renderIntel(<HomeView />)
    const needs = await screen.findByTestId('now-needs')
    await within(needs).findByText('The sessions could not be read.')
    await screen.findByTestId('now-approvals')
    expect(document.querySelector('[data-fact="waiting"]')).toBeNull()
    expect(
      within(needs).getByRole('heading', { name: 'Needs you' })
        .nextElementSibling,
    ).toBeNull()
  })

  it('the sentence says no waiting count while the approvals read has failed', async () => {
    authState.can = () => true
    vi.spyOn(governanceApi, 'listApprovals').mockRejectedValue(
      new ApiError(500, 'server_error', 'boom'),
    )
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(
      page([
        {
          session_ref: 'sess-silent',
          attribution: 'legacy',
          cc_state: 'silent_evasion',
          engine: 'claude',
          input_tokens: 0,
          output_tokens: 0,
          cost_micro_usd: 0,
          event_count: 1,
          tool_call_count: 0,
          first_event_at: today(),
          last_event_at: today(),
          duration_seconds: 1,
          critical: false,
        },
      ]),
    )
    renderIntel(<HomeView />)
    // The approvals failed: the sentence must not say a count that leaves them out.
    await screen.findByTestId('now-approvals-error')
    expect(document.querySelector('[data-fact="waiting"]')).toBeNull()
  })
})

describe('Now counts sessions, not the rows each one wrote', () => {
  it('one launch with its hook and usage rows is one live session', async () => {
    const RUN = '01a0f8bd-e094-7cfd-ace2-5e36665dca8b'
    const OSN = 'osn_01a0f8bd-e095-7203-b4fa-2b332c008029'
    const base = {
      cc_state: 'active',
      input_tokens: 0,
      output_tokens: 0,
      cost_micro_usd: 0,
      event_count: 0,
      tool_call_count: 0,
      first_event_at: '2026-10-01T18:33:08Z',
      last_event_at: '2026-10-01T18:33:08Z',
      duration_seconds: 0,
    }
    vi.spyOn(sessionsApi, 'live').mockResolvedValue({
      items: [
        {
          ...base,
          session_ref: 'claude-sid',
          live_ref: 'lr-m',
          attribution: 'managed',
          canonical_sid: OSN,
          run_ref: RUN,
          provider_profile_ref: 'ppf_1',
        },
        {
          ...base,
          session_ref: RUN,
          live_ref: 'lr-hook',
          attribution: 'legacy',
        },
        {
          ...base,
          session_ref: OSN,
          live_ref: 'lr-usage',
          attribution: 'legacy',
        },
      ],
      has_more: false,
    } as never)
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
      items: [
        {
          run_ref: RUN,
          state: 'running',
          transport: 'stream-json',
          provider_profile_ref: 'ppf_1',
          live_ref: 'lr-m',
          claude_session_id: 'claude-sid',
        },
      ],
      has_more: false,
    } as never)
    renderIntel(<HomeView />)
    const live = await screen.findByRole('region', { name: 'At work now' })
    await waitFor(() =>
      expect(within(live).getAllByRole('listitem')).toHaveLength(1),
    )
  })
})

describe('Overview: the folders of a person who is given them', () => {
  // The set the engine gives a member (memberModulePerms): its sessions and
  // its folders, with no folder administration, no provider account and no
  // organization read.
  const MEMBER_SET = new Set([
    'sessions:workspace:read',
    'sessions:workspace:write',
    'sessions:run:read',
    'sessions:run:write',
    'sessions:stop:write',
    'sessions:output:read',
    'sessions:live:read',
    'sessions:profile:read',
  ])
  const member = (p: string) => MEMBER_SET.has(p)
  const folder = (over: Record<string, unknown> = {}) => ({
    workspace_ref: 'ws-invoices',
    name: 'Invoices 2026',
    root_path: '/srv/finance/invoices-2026',
    mount_mode: 'rw',
    max_read_bytes: 0,
    dlp_mode: 'off',
    state: 'active',
    ...over,
  })
  const sessions = () => {
    const at = new Date().toISOString()
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(
      page([
        {
          run_ref: 'r1',
          tenant_id: 'demo',
          state: 'running',
          name: 'Payment reminders',
          provider_driver: 'claude',
          cost_micro_usd: 1_420_000,
          created_at: at,
          last_activity_at: at,
        },
      ]),
    )
  }
  // A session the engine observes at work, with what it reported it cost.
  const observed = () => {
    const at = new Date().toISOString()
    return {
      session_ref: 'sess-observed',
      attribution: 'legacy',
      cc_state: 'active',
      engine: 'claude',
      summary: 'Draft the March reminders',
      input_tokens: 0,
      output_tokens: 0,
      cost_micro_usd: 2_750_000,
      event_count: 2,
      tool_call_count: 2,
      first_event_at: at,
      last_event_at: at,
      duration_seconds: 0,
      critical: false,
    }
  }

  afterEach(() => {
    useNewSessionDialog.setState({
      open: false,
      draft: null,
      opener: null,
      advanced: null,
    })
  })

  it('lists each folder with what a session may do there, and Start opens New session on it', async () => {
    authState.can = member
    sessions()
    const list = vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(
      page([
        folder(),
        folder({
          workspace_ref: 'ws-templates',
          name: 'Document templates',
          root_path: '/srv/finance/templates',
          mount_mode: 'ro',
        }),
      ]),
    )
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    const start = await within(folders).findByRole('button', {
      name: 'Invoices 2026 Can work Start',
    })
    expect(
      within(folders).getByRole('button', {
        name: 'Document templates Read only Start',
      }),
    ).toBeInTheDocument()
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({
        state: 'active',
        limit: 200,
        pagination: 'cursor',
      }),
      expect.objectContaining({ tenant: 'demo' }),
    )
    // The folders come first; the person's sessions follow them.
    expect(await screen.findByText('Payment reminders')).toBeInTheDocument()
    await userEvent.click(start)
    // Each fact apart: a deep match of the store walks the opener's whole DOM
    // and React graph, and that walk does not end.
    const dialog = useNewSessionDialog.getState()
    expect(dialog.open).toBe(true)
    expect(dialog.draft).toEqual({ workspace: 'ws-invoices' })
    // Focus returns to the Start the person pressed.
    expect(dialog.opener).toBe(start)
  })

  it('pages through every registered folder: with 201, the 201st can be started from Home', async () => {
    authState.can = member
    sessions()
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockImplementation(engineListWorkspaces(registeredFolders(201)))
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    await userEvent.click(
      await within(folders).findByRole('button', {
        name: 'Show all folders (201)',
      }),
    )
    const last = await within(folders).findByRole('button', {
      name: 'Folder 201 Can work Start',
    })
    await userEvent.click(last)
    expect(useNewSessionDialog.getState().draft).toEqual({
      workspace: 'ws_201',
    })
    // Two reads of 200 and 1, each for the signed-in organization.
    expect(list).toHaveBeenCalledTimes(2)
    for (const call of list.mock.calls)
      expect(call[1]).toMatchObject({ tenant: 'demo' })
  })

  it('says Can work wherever a session writes, a folder it may not erase in too, and Read only where it only reads', async () => {
    authState.can = member
    sessions()
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(
      page([
        folder(),
        folder({
          workspace_ref: 'ws-contracts',
          name: 'Contracts',
          root_path: '/srv/finance/contracts',
          mount_mode: 'write_no_delete',
        }),
        folder({
          workspace_ref: 'ws-templates',
          name: 'Document templates',
          root_path: '/srv/finance/templates',
          mount_mode: 'ro',
        }),
      ]),
    )
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    expect(
      await within(folders).findByRole('button', {
        name: 'Contracts Can work Start',
      }),
    ).toBeInTheDocument()
    expect(
      within(folders).getByRole('button', {
        name: 'Invoices 2026 Can work Start',
      }),
    ).toBeInTheDocument()
    expect(
      within(folders).getByRole('button', {
        name: 'Document templates Read only Start',
      }),
    ).toBeInTheDocument()
  })

  it('a person with no folder yet is told who gives one, and offered nothing to start', async () => {
    authState.can = member
    sessions()
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    expect(
      await within(folders).findByText('You have no folders yet'),
    ).toBeInTheDocument()
    expect(
      within(folders).getByText(
        'When your administrator gives you access to a folder, it will show here.',
      ),
    ).toBeInTheDocument()
    expect(within(folders).queryByRole('button')).toBeNull()
    // Its sessions still show beside it.
    expect(await screen.findByText('Payment reminders')).toBeInTheDocument()
  })

  it('a folders read that failed says so with Retry, never that there are none', async () => {
    authState.can = member
    sessions()
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockRejectedValueOnce(
        new ApiError(500, 'server_error', 'boom', 'req-folders-1'),
      )
      .mockResolvedValue(page([folder()]))
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    const failure = await within(folders).findByRole('alert')
    expect(failure).toHaveTextContent('Couldn’t load your folders')
    expect(failure).toHaveTextContent('req-folders-1')
    expect(within(folders).queryByText('You have no folders yet')).toBeNull()
    await userEvent.click(
      within(failure).getByRole('button', { name: 'Retry' }),
    )
    expect(
      await within(folders).findByRole('button', {
        name: 'Invoices 2026 Can work Start',
      }),
    ).toBeInTheDocument()
    expect(list).toHaveBeenCalledTimes(2)
  })

  it('a refused folders read says so without Retry, never a failure', async () => {
    authState.can = member
    sessions()
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockRejectedValue(
      new ApiError(403, 'forbidden', 'denied', 'req-folders-2'),
    )
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    expect(
      await within(folders).findByText('You do not have access to this.'),
    ).toBeInTheDocument()
    expect(within(folders).queryByRole('alert')).toBeNull()
    expect(within(folders).queryByRole('button', { name: 'Retry' })).toBeNull()
    expect(within(folders).queryByText('You have no folders yet')).toBeNull()
  })

  it('says, while the read is out, that it is loading the folders', async () => {
    authState.can = member
    sessions()
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockReturnValue(
      new Promise(() => {}),
    )
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    expect(within(folders).getByRole('status')).toHaveTextContent(
      'Loading your folders',
    )
  })

  it('a person without the Usage place reads what each of their sessions cost on its row (U1)', async () => {
    authState.can = member
    sessions()
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([observed()]))
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
    renderIntel(
      <main>
        <HomeView />
      </main>,
    )
    const running = await screen.findByRole('region', { name: 'At work now' })
    await within(running).findByText(/2 tool calls/)
    expect(within(running).getByTestId('home-running-cost')).toHaveTextContent(
      '$2.75',
    )
  })

  it("a member's home tells the cost of their own sessions and no figure of the organisation", async () => {
    authState.can = member
    sessions()
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([observed()]))
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
    renderIntel(
      <main>
        <HomeView />
      </main>,
    )
    const running = await screen.findByRole('region', { name: 'At work now' })
    await within(running).findByText(/2 tool calls/)
    const main = screen.getByRole('main')
    // The one amount on the page is that session's own; no spend of the organisation.
    expect(main.textContent?.match(/\$\s?\d[\d.,]*/g)).toEqual(['$2.75'])
    // The sentence counts the sessions the person's own reads hold, and says no cost of theirs
    // together: that is told only where Usage opens.
    expect(document.querySelector('[data-fact="cost"]')).toBeNull()
  })

  it('a person without the Usage place is told no cost of the day: the boxes below tell the work', async () => {
    authState.can = member
    sessions()
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'At work now' })
    expect(within(running).getByText('Payment reminders')).toBeInTheDocument()
    expect(screen.getByTestId('home-day')).toHaveTextContent(
      '1 session is at work.',
    )
    expect(screen.getByTestId('home-day')).not.toHaveTextContent(/cost/)
  })

  it('a person who can open Usage reads what each session cost on its row, as before', async () => {
    authState.can = () => true
    sessions()
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([observed()]))
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'At work now' })
    await within(running).findByText(/2 tool calls/)
    await waitFor(() =>
      expect(
        within(running)
          .getAllByTestId('home-running-cost')
          .map((cost) => cost.textContent),
      ).toContain('$2.75'),
    )
  })

  it('a person given many folders sees the eight newest above their sessions, and the rest on Show all', async () => {
    authState.can = member
    sessions()
    const rows = Array.from({ length: 10 }, (_, i) =>
      folder({ workspace_ref: `ws-${i}`, name: `Folder ${i}` }),
    )
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page(rows))
    const queryClient = createTestQueryClient()
    renderIntel(<HomeView />, { queryClient })
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    await within(folders).findByRole('button', {
      name: 'Folder 0 Can work Start',
    })
    expect(
      within(folders).getAllByRole('button', {
        name: /^Folder \d+ Can work Start$/,
      }),
    ).toHaveLength(8)
    expect(
      within(folders).queryByRole('button', {
        name: 'Folder 8 Can work Start',
      }),
    ).toBeNull()
    await userEvent.click(
      within(folders).getByRole('button', { name: 'Show all folders (10)' }),
    )
    expect(
      within(folders).getAllByRole('button', {
        name: /^Folder \d+ Can work Start$/,
      }),
    ).toHaveLength(10)
    // The focus Show all held moves to the first folder it opened.
    expect(
      within(folders).getByRole('button', { name: 'Folder 8 Can work Start' }),
    ).toHaveFocus()
    expect(
      within(folders).queryByRole('button', { name: /^Show all/ }),
    ).toBeNull()
    const chosen = within(folders).getByRole('button', {
      name: 'Folder 0 Can work Start',
    })
    act(() => chosen.focus())
    await act(async () => {
      queryClient.setQueriesData(
        { predicate: (query) => query.queryKey.includes('workspaces') },
        // The folders entry is an infinite query now: its cache holds pages.
        {
          pages: [page([...rows.slice(1), rows[0]])],
          pageParams: [undefined],
        },
      )
    })
    // A refreshed order must not repeat the focus handoff from Show all.
    expect(chosen).toHaveFocus()
  })

  it('an administrator, who registers the folders, keeps the Overview as it is: its cost, and no folder list or read', async () => {
    usageOpens()
    authState.can = () => true
    sessions()
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
    const list = vi.spyOn(agentOpsApi, 'listWorkspaces')
    renderIntel(<HomeView />)
    const running = await screen.findByRole('region', { name: 'At work now' })
    await within(running).findByText('Payment reminders')
    // A tree without the Usage page tells no cost of the day.
    if (HOLDS_EDITION_FOLDERS)
      await waitFor(() =>
        expect(screen.getByTestId('home-day')).toHaveTextContent(
          'Today’s sessions cost $1.42.',
        ),
      )
    else expect(screen.getByTestId('home-day')).not.toHaveTextContent(/cost/)
    expect(screen.queryByRole('region', { name: 'Your folders' })).toBeNull()
    expect(list).not.toHaveBeenCalled()
  })
})

describe('Overview: the accounts a person makes their own', () => {
  // A person who starts sessions in their folders, on an engine that gives
  // each person an account of their own (POST /provider-accounts/mine).
  const BASE = [
    'sessions:workspace:read',
    'sessions:run:read',
    'sessions:run:write',
    'sessions:output:read',
    'sessions:live:read',
  ]
  const OWN = new Set([
    ...BASE,
    'sessions:account:read',
    'sessions:own-account:write',
  ])
  const at = new Date().toISOString()
  const account = (over: Record<string, unknown> = {}) => ({
    account_ref: 'ppf_ana',
    name: 'Ana',
    driver: 'claude',
    environment_ref: 'env_1',
    state: 'active',
    home_mode: 'managed',
    home_generation: 1,
    home_relative: '',
    isolation_level: 'dedicated',
    auth_source: 'login',
    identity: '',
    identity_source: 'none',
    created_at: at,
    updated_at: at,
    ...over,
  })
  const quiet = () => {
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
  }
  const ana = () => {
    switchSessionTenant('demo', authState)
    authState.can = (p) => OWN.has(p)
    authState.isSuperadmin = false
    authState.principal = { superadmin: false, grants: [], user_id: 'u-ana' }
  }
  const NOTICE =
    'You have no account of your own for Claude Code yet. Sessions you start work with your own account, and nobody else can use it.'
  const WAITING =
    'Not signed in. Signing in to your own account is not available on this server yet.'

  // A member makes and signs in their own account, and
  // reads no account of the organization. Their own come from the own list, never the
  // organization's.
  it('a member, who reads no account of the organization, finds their own in the own list', async () => {
    const member = new Set([...BASE, 'sessions:own-account:write'])
    authState.can = (p) => member.has(p)
    authState.isSuperadmin = false
    authState.principal = { superadmin: false, grants: [], user_id: 'u-avery' }
    quiet()
    const organization = vi.spyOn(agentOpsApi, 'listAccounts')
    const own = vi
      .spyOn(agentOpsApi, 'listOwnAccounts')
      .mockResolvedValue(page([account({ owner_id: 'u-avery' })]))
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    expect(within(list).getByRole('listitem')).toHaveTextContent('Claude Code')
    expect(own).toHaveBeenCalled()
    expect(organization).not.toHaveBeenCalled()
  })

  // A member confined to one department holds no account of their own: whoami leaves
  // sessions:own-account:write out of their grant, because the engine refuses every door of
  // it to them. Home follows the set: no «Your accounts», and no account is asked for.
  it('a member confined to one department meets no accounts of their own, and none is asked for', async () => {
    const member = new Set(BASE)
    const state = authState as typeof authState & {
      confinedWorkspace?: string | null
    }
    authState.can = (p) => member.has(p)
    authState.isSuperadmin = false
    state.confinedWorkspace = 'ws-acc'
    authState.principal = {
      superadmin: false,
      user_id: 'u-riley',
      grants: [
        {
          tenant: 'demo',
          role: 'member',
          permissions: [...member],
          confined_workspace: 'ws-acc',
          confined_workspace_name: 'Accounting',
        },
      ] as never[],
    }
    try {
      quiet()
      const organization = vi.spyOn(agentOpsApi, 'listAccounts')
      const own = vi.spyOn(agentOpsApi, 'listOwnAccounts')
      const create = vi.spyOn(http, 'post')
      renderIntel(<HomeView />)
      // The page is drawn: the person's folders are there, their accounts are not.
      await screen.findByRole('region', { name: 'Your folders' })
      expect(screen.queryByRole('region', { name: 'Your accounts' })).toBeNull()
      expect(
        screen.queryByRole('button', { name: 'Create my account' }),
      ).toBeNull()
      expect(own).not.toHaveBeenCalled()
      expect(organization).not.toHaveBeenCalled()
      expect(create).not.toHaveBeenCalled()
    } finally {
      state.confinedWorkspace = undefined
    }
  })

  it('a person with no account of their own meets one notice, and Create my account makes it', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts')
      // The organization's account is not theirs.
      .mockResolvedValueOnce(page([account({ account_ref: 'ppf_team' })]))
      .mockResolvedValue(page([account({ owner_id: 'u-ana' })]))
    const create = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account({ owner_id: 'u-ana' }))
    renderIntel(<HomeView />)
    expect(await screen.findByText(NOTICE)).toBeInTheDocument()
    const buttons = screen.getAllByRole('button', { name: 'Create my account' })
    expect(buttons).toHaveLength(1)
    await userEvent.click(buttons[0])
    expect(create).toHaveBeenCalledWith(
      '/v1/m/sessions/provider-accounts/mine',
      { driver: 'claude' },
      expect.objectContaining({ tenant: 'demo' }),
    )
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    // An account that runs on no tool login of its own has no sign-in to offer. The row says
    // it in one short word under the name, and keeps the whole sentence for the pointer and
    // the screen reader: in the 20rem column the sentence was cut to «Not signed in. Si…».
    const row = within(list).getByRole('listitem')
    expect(row).toHaveTextContent('Claude CodeNot signed in')
    expect(within(row).getByText(WAITING)).toHaveClass('sr-only')
    expect(
      within(row).getByText('Not signed in').closest('[title]'),
    ).toHaveAttribute('title', WAITING)
    expect(screen.queryByText(NOTICE)).toBeNull()
    expect(within(list).queryByRole('button', { name: /Sign in/ })).toBeNull()
  })

  it('the notice never offers an account of a default tool no account can be made for', async () => {
    const before = useClientSettings.getState().sessionDefaults
    try {
      for (const tool of ['gemini-cli', 'qwen-code']) {
        ana()
        quiet()
        useClientSettings.setState({
          sessionDefaults: {
            tool,
            account: '',
            model: '',
            effort: '',
            folder: '',
          },
        })
        vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
          page([account({ account_ref: 'ppf_team' })]),
        )
        const create = vi
          .spyOn(http, 'post')
          .mockResolvedValue(account({ owner_id: 'u-ana' }))
        const view = renderIntel(<HomeView />)
        expect(await screen.findByText(NOTICE)).toBeInTheDocument()
        await userEvent.click(
          screen.getByRole('button', { name: 'Create my account' }),
        )
        expect(create).toHaveBeenCalledWith(
          '/v1/m/sessions/provider-accounts/mine',
          { driver: 'claude' },
          expect.objectContaining({ tenant: 'demo' }),
        )
        view.unmount()
        vi.restoreAllMocks()
      }
    } finally {
      useClientSettings.setState({ sessionDefaults: before })
    }
  })

  // Every person signs in their own account, whoever else they are: one who may also add
  // the organization's accounts (an editor, an administrator) meets theirs on Overview too.
  it('a person who may also add accounts still meets their own and makes it', async () => {
    ana()
    authState.can = (p) => OWN.has(p) || p === 'sessions:account:write'
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts')
      .mockResolvedValueOnce(page([account({ account_ref: 'ppf_team' })]))
      .mockResolvedValue(page([account({ owner_id: 'u-ana' })]))
    const create = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account({ owner_id: 'u-ana' }))
    renderIntel(<HomeView />)
    expect(await screen.findByText(NOTICE)).toBeInTheDocument()
    await userEvent.click(
      screen.getByRole('button', { name: 'Create my account' }),
    )
    expect(create).toHaveBeenCalledWith(
      '/v1/m/sessions/provider-accounts/mine',
      { driver: 'claude' },
      expect.objectContaining({ tenant: 'demo' }),
    )
  })

  it("Create my account, then its owner signs it in through the tool's own login on the account's own routes (J5.4)", async () => {
    ana()
    quiet()
    const own = account({
      owner_id: 'u-ana',
      auth_source: 'provider_account_home',
    })
    vi.spyOn(agentOpsApi, 'listAccounts')
      .mockResolvedValueOnce(page([]))
      .mockResolvedValue(page([own]))
    const OWN_SIGN_IN = '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
    let signedIn = false
    const flow = {
      id: 'flow-1',
      driver: 'claude',
      account_ref: 'ppf_ana',
      url: 'https://claude.com/cai/oauth/authorize?code=true',
    }
    const realGet = http.get.bind(http)
    const get = vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === OWN_SIGN_IN
        ? Promise.resolve({
            driver: 'claude',
            installed: true,
            signed_in: signedIn,
            account_ref: 'ppf_ana',
            ...(signedIn ? { account: 'ana@conservas.example' } : {}),
          })
        : path === `${OWN_SIGN_IN}/flow-1`
          ? Promise.resolve({
              ...flow,
              state: signedIn ? 'signed_in' : 'needs_code',
            })
          : realGet(path, options as never)) as never)
    const post = vi.spyOn(http, 'post').mockImplementation(((path: string) => {
      if (path === '/v1/m/sessions/provider-accounts/mine')
        return Promise.resolve(own)
      if (path === OWN_SIGN_IN)
        return Promise.resolve({ ...flow, state: 'needs_code' })
      if (path === `${OWN_SIGN_IN}/flow-1/code`) {
        signedIn = true
        return Promise.resolve({ ...flow, state: 'signed_in' })
      }
      return Promise.reject(new Error(`unexpected POST ${path}`))
    }) as never)
    renderIntel(<HomeView />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Create my account' }),
    )
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(await within(row).findByText('Not signed in')).toBeInTheDocument()
    await userEvent.click(
      within(row).getByRole('button', { name: 'Sign in with Claude' }),
    )
    // The person's own account's route, with no tool, tenant or account in the body: the
    // account names them, and the operator's system route is never asked.
    expect(post).toHaveBeenCalledWith(OWN_SIGN_IN, {}, expect.anything())
    expect(
      await within(row).findByRole('link', { name: 'Open the sign-in page' }),
    ).toHaveAttribute('href', flow.url)
    await userEvent.type(
      within(row).getByLabelText('Code from the sign-in page'),
      'good-code',
    )
    await userEvent.click(within(row).getByRole('button', { name: 'Continue' }))
    expect(post).toHaveBeenCalledWith(
      `${OWN_SIGN_IN}/flow-1/code`,
      { code: 'good-code' },
      expect.anything(),
    )
    expect(
      await within(row).findByText('Signed in as ana@conservas.example'),
    ).toBeInTheDocument()
    // The row's actions sit together at its end, on one line: Settings never wraps under
    // the name (it did beside Sign out in Overview's 20rem column).
    const actions = within(row).getByRole('button', {
      name: 'Sign out',
    }).parentElement!
    expect(actions).toHaveClass('whitespace-nowrap', 'shrink-0')
    // Settings is a gear beside Sign out, so the name keeps room for a whole «Claude Code»
    // in that column: its name says which account, its tooltip what it opens.
    const settings = within(actions).getByRole('button', {
      name: 'Settings for Claude Code',
    })
    expect(settings).toHaveTextContent('')
    expect(settings.querySelector('svg')).not.toBeNull()
    act(() => settings.focus())
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Settings')
    const asked = [...get.mock.calls, ...post.mock.calls].map((c) =>
      String(c[0]),
    )
    expect(asked.filter((p) => p.startsWith('/v1/m/agenttools/'))).toEqual([])
    expectNoRawI18nKeys(row)
  })

  // Kimi Code, Qwen Code and Mistral Vibe have no login the engine runs (no `sign_in` in its
  // tool table): their sign-in routes answer 400, three console errors on every Overview, and
  // the rows drew no line under the name. Their rows ask nothing and say they are not signed in.
  // Qwen Code, Mistral Vibe and GLM Agent run on an API key their vendor issues, not on a
  // login the engine runs: their row offers the person's own key on Providers, never a
  // sign-in that cannot happen ("Signing in to your own account is not available").
  it.each(['qwen-code', 'mistral-vibe', 'glm-agent'])(
    'an own %s account, a tool that runs on an API key, offers Add an API key and asks no sign-in',
    async (driver) => {
      ana()
      quiet()
      vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
        page([
          account({
            account_ref: 'ppf_own',
            driver,
            owner_id: 'u-ana',
            auth_source: 'provider_account_home',
          }),
        ]),
      )
      const get = vi.spyOn(http, 'get')
      renderIntel(<HomeView />)
      const list = await screen.findByRole('list', { name: 'Your accounts' })
      const row = within(list).getByRole('listitem')
      const name = toolName(driver)
      expect(row).toHaveTextContent(`${name}Not signed in`)
      expect(
        within(row).getByText(`${name} runs on an API key, not a sign-in.`),
      ).toHaveClass('sr-only')
      expect(row).not.toHaveTextContent(WAITING)
      expect(within(row).queryByRole('button', { name: /Sign in/ })).toBeNull()
      const add = within(row).getByRole('link', {
        name: `Add an API key for ${name}`,
      })
      const kind = engineToolsFixture.tools.find((t) => t.key === driver)
        ?.bindings[0]?.kind
      const href = new URL(add.getAttribute('href') ?? '', 'https://x')
      expect(href.pathname).toBe('/providers')
      expect(href.searchParams.get('add')).toBe(kind)
      expect(href.searchParams.get('returnTo')).toBeTruthy()
      expect(
        within(row).getByRole('button', { name: `Settings for ${name}` }),
      ).toBeInTheDocument()
      await new Promise((r) => setTimeout(r, 50))
      const asked = get.mock.calls.map((c) => String(c[0]))
      expect(asked.filter((p) => p.includes('/sign-in'))).toEqual([])
      expectNoRawI18nKeys(row)
    },
  )

  it('an own account whose tool was withdrawn says the tool is not assigned, never a failed read or a sign-in', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      ]),
    )
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
        ? Promise.reject(
            new ApiError(
              403,
              'module_error',
              'this provider profile or tool is not assigned to you; ask an administrator for access',
            ),
          )
        : realGet(path, options as never)) as never)
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(
      await within(row).findByText(
        'Claude Code is not assigned to you, so you cannot sign in to your account for it. Ask an administrator.',
      ),
    ).toBeInTheDocument()
    expect(within(row).queryByRole('button')).toBeNull()
    expect(row.textContent).not.toMatch(/could not be read|request access from/)
    expectNoRawI18nKeys(row)
  })

  it('an own account whose tool is also omitted from the engine tool table still asks sign-in and shows the not-assigned notice without Settings', async () => {
    ana()
    quiet()
    setEngineTools(engineToolsFixture.tools.filter((t) => t.key !== 'claude'))
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      ]),
    )
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
        ? Promise.reject(
            new ApiError(
              403,
              'module_error',
              'this provider profile or tool is not assigned to you; ask an administrator for access',
            ),
          )
        : realGet(path, options as never)) as never)
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(
      await within(row).findByText(
        'claude is not assigned to you, so you cannot sign in to your account for it. Ask an administrator.',
      ),
    ).toBeInTheDocument()
    expect(within(row).queryByRole('button')).toBeNull()
    expect(row.textContent).not.toMatch(/could not be read|request access from/)
    expectNoRawI18nKeys(row)
  })

  it('a person with no account of their own meets one orange control: New session, not Create my account', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
    const { container } = renderIntel(<HomeView />)
    const create = await screen.findByRole('button', {
      name: 'Create my account',
    })
    expect(create).not.toHaveClass('bg-accent')
    const orange = [...container.querySelectorAll('button, a')].filter((el) =>
      el.classList.contains('bg-accent'),
    )
    expect(orange).toHaveLength(1)
    expect(orange[0]).toHaveTextContent('New session')
  })

  it("lists the person's own accounts with their state and limits, never money", async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({
          owner_id: 'u-ana',
          identity: 'ana@conservas.example',
          identity_source: 'tool',
          usage: [
            {
              window: 'five_hour',
              label: '5 h',
              utilization: 58,
              credit: { balance: '$12.40', unlimited: false },
              observed_at: at,
            },
          ],
        }),
      ]),
    )
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(row).toHaveTextContent('Signed in as ana@conservas.example')
    expect(row).toHaveTextContent('5 h: 58% used')
    expect(row.textContent).not.toContain('$')
    expect(screen.queryByText(NOTICE)).toBeNull()
  })

  it('a retired account of their own is listed with what to do, and Create my account makes a new one (B1 row 48)', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account({ owner_id: 'u-ana', state: 'retired' })]),
    )
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    expect(within(list).getByRole('listitem')).toHaveTextContent(
      'Claude CodeRetired. Create my account makes a new one of your own.',
    )
    expect(screen.getByText(NOTICE)).toBeInTheDocument()
    expect(
      screen.getAllByRole('button', { name: 'Create my account' }),
    ).toHaveLength(1)
  })

  // The page paints before the engine's tool table is here (engine-tools-coming.ts), and
  // the table says which tool an account can be made for.
  it("lists their accounts before the engine's tool table is here, and offers one only after", async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account({ owner_id: 'u-ana', state: 'retired' })]),
    )
    setEngineTools([])
    const home = (coming: boolean) => (
      <EngineToolsComing.Provider value={coming}>
        <HomeView />
      </EngineToolsComing.Provider>
    )
    const { rerender } = renderIntel(home(true))
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    expect(within(list).getByRole('listitem')).toHaveTextContent(
      'claudeRetired.',
    )
    expect(screen.queryByText(/^You have no account of your own/)).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Create my account' }),
    ).toBeNull()

    setEngineTools(engineToolsFixture.tools)
    rerender(home(false))
    expect(await screen.findByText(NOTICE)).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: 'Create my account' }),
    ).toBeInTheDocument()
  })

  // A Sign out or a Create my account pressed offline waits; resumed after the
  // person switched tenant, it is refused, never sent to the tenant switched to.
  it('refuses a Sign out pressed offline in one tenant and resumed after a switch', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      ]),
    )
    const OWN_SIGN_IN = '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === OWN_SIGN_IN
        ? Promise.resolve({
            driver: 'claude',
            installed: true,
            signed_in: true,
            account_ref: 'ppf_ana',
          })
        : realGet(path, options as never)) as never)
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account({ owner_id: 'u-ana' }) as never)
    const view = renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    const signOut = await within(row).findByRole('button', { name: 'Sign out' })
    onlineManager.setOnline(false)
    try {
      await userEvent.click(signOut)
      expect(post).not.toHaveBeenCalled()
      switchSessionTenant('other', authState)
      view.rerender(<HomeView />)
    } finally {
      act(() => onlineManager.setOnline(true))
    }
    await new Promise((r) => setTimeout(r, 50))
    expect(
      post.mock.calls.filter((c) => String(c[0]).endsWith('/sign-out')),
    ).toEqual([])
  })

  it('refuses a Create my account pressed offline in one tenant and resumed after a switch', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account({ owner_id: 'u-ana' }) as never)
    const view = renderIntel(<HomeView />)
    const create = await screen.findByRole('button', {
      name: 'Create my account',
    })
    onlineManager.setOnline(false)
    try {
      await userEvent.click(create)
      expect(post).not.toHaveBeenCalled()
      switchSessionTenant('other', authState)
      view.rerender(<HomeView />)
    } finally {
      act(() => onlineManager.setOnline(true))
    }
    await new Promise((r) => setTimeout(r, 50))
    expect(
      post.mock.calls.filter((c) => String(c[0]).endsWith('/mine')),
    ).toEqual([])
  })

  // B1 row 57: a signed-in account of one's own is signed out here, on its own route; a
  // session still on it holds the sign-out and the page says so; a server that cannot keep
  // the login apart says that, not a failed read.
  it('signs out a signed-in account of their own on its own route, and says when a session holds it', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      ]),
    )
    const OWN_SIGN_IN = '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
    let signedIn = true
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === OWN_SIGN_IN
        ? Promise.resolve({
            driver: 'claude',
            installed: true,
            signed_in: signedIn,
            account_ref: 'ppf_ana',
          })
        : realGet(path, options as never)) as never)
    let busy = true
    const post = vi.spyOn(http, 'post').mockImplementation(((path: string) => {
      if (path !== '/v1/m/sessions/provider-accounts/ppf_ana/sign-out')
        return Promise.reject(new Error(`unexpected POST ${path}`))
      if (busy)
        return Promise.reject(
          new ApiError(
            409,
            'conflict',
            'a session on this account is still running',
          ),
        )
      signedIn = false
      return Promise.resolve(
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      )
    }) as never)
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    await userEvent.click(
      await within(row).findByRole('button', { name: 'Sign out' }),
    )
    expect(
      await within(row).findByText(
        'A session on this account is still running. It was asked to stop: sign out again once it has ended.',
      ),
    ).toBeInTheDocument()
    busy = false
    await userEvent.click(within(row).getByRole('button', { name: 'Sign out' }))
    expect(await within(row).findByText('Not signed in')).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: 'Sign out' })).toBeNull()
    expect(post).toHaveBeenCalledWith(
      '/v1/m/sessions/provider-accounts/ppf_ana/sign-out',
      {},
      expect.objectContaining({ tenant: 'demo' }),
    )
    const asked = post.mock.calls.map((c) => String(c[0]))
    expect(asked.filter((p) => p.startsWith('/v1/m/agenttools/'))).toEqual([])
    expectNoRawI18nKeys(row)
  })

  it('an account of their own on a server that cannot keep logins apart says so, with the check that names the cause', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({ owner_id: 'u-ana', auth_source: 'provider_account_home' }),
      ]),
    )
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
        ? Promise.reject(
            new ApiError(
              502,
              'bad_gateway',
              'this server cannot confine sessions; enable Landlock on the engine host and run olivares doctor',
            ),
          )
        : realGet(path, options as never)) as never)
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(
      await within(row).findByText(
        "This server cannot keep your login apart from other people's, so signing in is refused. An administrator runs olivares doctor (the session confinement check) to fix it.",
      ),
    ).toBeInTheDocument()
    expect(within(row).queryByRole('button')).toBeNull()
    expectNoRawI18nKeys(row)
  })

  it.each([
    [
      409,
      'conflict',
      'You already have an account of your own for Claude Code, so another cannot be made. Ask an administrator if you cannot use it.',
    ],
    [
      403,
      'forbidden',
      'Your role does not let you create an account of your own. Ask an administrator.',
    ],
    [
      404,
      'module_not_enabled',
      'Accounts of your own are not available on this server.',
    ],
    [500, 'internal', 'Your account could not be created.'],
  ])(
    "a Create my account the engine refuses with %i says so in the page's own words",
    async (status, code, sentence) => {
      ana()
      quiet()
      vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
      vi.spyOn(http, 'post').mockRejectedValue(
        new ApiError(status, code, 'the engine answer, in English'),
      )
      renderIntel(<HomeView />)
      await userEvent.click(
        await screen.findByRole('button', { name: 'Create my account' }),
      )
      expect(await screen.findByRole('alert')).toHaveTextContent(sentence)
      expect(screen.queryByText('the engine answer, in English')).toBeNull()
    },
  )

  // A 403 is not one thing: only a refusal by role reads as the role's.
  const ROLE =
    'Your role does not let you create an account of your own. Ask an administrator.'
  const refuseCreate = async (err: ApiError) => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
    vi.spyOn(http, 'post').mockRejectedValue(err)
    renderIntel(<HomeView />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Create my account' }),
    )
  }

  it('a Create my account that needs a step-up asks for it, never a role refusal', async () => {
    useStepUpStore.setState({ request: null })
    await refuseCreate(
      new ApiError(403, 'step_up_required', 'assurance level too low'),
    )
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText(ROLE)).toBeNull()
    useStepUpStore.setState({ request: null })
  })

  it('a Create my account asked again after its step-up is sent once more, and only once', async () => {
    useStepUpStore.setState({ request: null })
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
    const post = vi
      .spyOn(http, 'post')
      .mockRejectedValueOnce(
        new ApiError(403, 'step_up_required', 'assurance level too low'),
      )
      .mockResolvedValue(account({ owner_id: 'u-ana' }))
    renderIntel(<HomeView />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Create my account' }),
    )
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    const { request } = useStepUpStore.getState()
    // The ceremony is done: its dialog asks the request's retry, here twice.
    act(() => {
      request?.retry?.()
      request?.retry?.()
    })
    await waitFor(() => expect(post).toHaveBeenCalledTimes(2))
    await act(async () => {})
    expect(post).toHaveBeenCalledTimes(2)
    // The same request: path, body and the tenant it was asked in (each send has its own guard).
    expect(post.mock.calls[1].slice(0, 2)).toEqual(
      post.mock.calls[0].slice(0, 2),
    )
    for (const call of post.mock.calls)
      expect(call[2]).toMatchObject({ tenant: 'demo' })
    expect(useStepUpStore.getState().request).toBeNull()
  })

  it('a Create my account refused for a person not admitted to the tenant says so in the shared words', async () => {
    await refuseCreate(
      new ApiError(403, 'tenant_admission_required', 'not admitted'),
    )
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('Tenant admission required')
    expect(alert).toHaveTextContent(
      'Sign in with a tenant-admitted directory identity.',
    )
    expect(screen.queryByText(ROLE)).toBeNull()
  })

  it('a Create my account whose step-up the person cancels is never sent again', async () => {
    useStepUpStore.setState({ request: null })
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([]))
    const post = vi
      .spyOn(http, 'post')
      .mockRejectedValue(
        new ApiError(403, 'step_up_required', 'assurance level too low'),
      )
    renderIntel(<HomeView />)
    await userEvent.click(
      await screen.findByRole('button', { name: 'Create my account' }),
    )
    await waitFor(() =>
      expect(useStepUpStore.getState().request).not.toBeNull(),
    )
    const { instance } = useStepUpStore.getState().request!
    // The person closes the ceremony: the host clears the request, and an elevation that
    // lands after it asks nothing more.
    act(() => {
      useStepUpStore.getState().clear(instance)
      useStepUpStore.getState().consume(instance)
    })
    await act(async () => {})
    expect(post).toHaveBeenCalledTimes(1)
    expect(useStepUpStore.getState().request).toBeNull()
  })

  it('a Create my account refused because the tool is not assigned to the person says so, never the role', async () => {
    await refuseCreate(
      new ApiError(
        403,
        'module_error',
        'this provider profile or tool is not assigned to you; ask an administrator for access',
      ),
    )
    expect((await screen.findByRole('alert')).textContent).toBe(
      'Claude Code is not assigned to you, so an account of your own cannot be made for it. Ask an administrator.',
    )
    expect(screen.queryByText(ROLE)).toBeNull()
    expect(screen.queryByText(/request access from/)).toBeNull()
  })

  it('a Create my account refused as not assigned directs to a department administrator on Business and an administrator on Engineer', async () => {
    vi.spyOn(authApi, 'serverInfo').mockResolvedValue(
      serverInfoWithLicense('business') as never,
    )
    await refuseCreate(
      new ApiError(
        403,
        'module_error',
        'this provider profile or tool is not assigned to you; request access from a department admin or owner',
      ),
    )
    expect((await screen.findByRole('alert')).textContent).toBe(
      'Claude Code is not assigned to you, so an account of your own cannot be made for it. Ask a department administrator.',
    )
  })

  it('a person signed in without an identity of their own is offered no account of their own', async () => {
    ana()
    authState.principal = { superadmin: false, grants: [] }
    quiet()
    const list = vi
      .spyOn(agentOpsApi, 'listAccounts')
      .mockResolvedValue(page([]))
    renderIntel(<HomeView />)
    await waitFor(() => expect(list).toHaveBeenCalled())
    expect(screen.queryByText(NOTICE)).toBeNull()
    expect(
      screen.queryByRole('button', { name: 'Create my account' }),
    ).toBeNull()
  })

  it('a Create my account the edition refuses says the edition line, never a role refusal', async () => {
    await refuseCreate(
      new ApiError(403, 'edition_required', 'needs a license', undefined, {
        edition: 'business',
      }),
    )
    expect(
      await screen.findByText(
        'This is part of Olivares AI Business. Ask an administrator.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText(ROLE)).toBeNull()
  })

  it('a Create my account a policy refuses names the policy, never the role', async () => {
    await refuseCreate(
      new ApiError(403, 'forbidden', 'denied', undefined, {
        policy_name: 'Accounts are made by an administrator',
      }),
    )
    expect((await screen.findByRole('alert')).textContent).toBe(
      'The policy “Accounts are made by an administrator” denies it. An owner or administrator of this organization can change it.',
    )
    expect(screen.queryByText(ROLE)).toBeNull()
  })

  it.each([
    ['an engine before own accounts (no such permission)', 'permission'],
    ['an accounts read the engine does not have (404)', '404'],
  ])('%s leaves the home as it was', async (_, why) => {
    ana()
    if (why === 'permission')
      authState.can = (p) => p !== 'sessions:own-account:write' && OWN.has(p)
    quiet()
    const list = vi
      .spyOn(agentOpsApi, 'listAccounts')
      .mockRejectedValue(new ApiError(404, 'not_found', 'not found'))
    renderIntel(<HomeView />)
    expect(
      await screen.findByRole('region', { name: 'Your folders' }),
    ).toBeInTheDocument()
    if (why === 'permission') expect(list).not.toHaveBeenCalled()
    else await waitFor(() => expect(list).toHaveBeenCalled())
    await waitFor(() =>
      expect(
        screen.queryByRole('region', { name: 'Your accounts' }),
      ).toBeNull(),
    )
    expect(screen.queryByText(NOTICE)).toBeNull()
    expect(screen.queryByRole('button', { name: 'Retry' })).toBeNull()
  })

  it('an accounts read that failed says so with Retry, and claims no missing account', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockRejectedValue(
      new ApiError(500, 'internal', 'boom'),
    )
    renderIntel(<HomeView />)
    const accounts = await screen.findByRole('region', {
      name: 'Your accounts',
    })
    expect(
      await within(accounts).findByRole('button', { name: 'Retry' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(NOTICE)).toBeNull()
  })

  it('a refused accounts read says so without Retry, never a failure or a missing account', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockRejectedValue(
      new ApiError(403, 'forbidden', 'denied', 'req-accounts-2'),
    )
    renderIntel(<HomeView />)
    const accounts = await screen.findByRole('region', {
      name: 'Your accounts',
    })
    expect(
      await within(accounts).findByText('You do not have access to this.'),
    ).toBeInTheDocument()
    expect(within(accounts).queryByRole('alert')).toBeNull()
    expect(within(accounts).queryByRole('button', { name: 'Retry' })).toBeNull()
    expect(screen.queryByText(NOTICE)).toBeNull()
  })

  it('an account that was signed in and whose tool now says it is not reads as ended or expired (B1 §2.6)', async () => {
    ana()
    quiet()
    const own = account({
      owner_id: 'u-ana',
      auth_source: 'provider_account_home',
      identity: 'ana@conservas.example',
      identity_source: 'tool',
    })
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(page([own]))
    const OWN_SIGN_IN = '/v1/m/sessions/provider-accounts/ppf_ana/sign-in'
    const realGet = http.get.bind(http)
    vi.spyOn(http, 'get').mockImplementation(((
      path: string,
      options?: unknown,
    ) =>
      path === OWN_SIGN_IN
        ? Promise.resolve({
            driver: 'claude',
            installed: true,
            signed_in: false,
            account_ref: 'ppf_ana',
          })
        : realGet(path, options as never)) as never)
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    expect(
      await within(list).findByText(
        'Your sign-in has ended or expired. Sign in again.',
      ),
    ).toBeInTheDocument()
  })

  it('every other tool the engine drives has its own row, not signed in, and its Sign in makes the account (B1 §2.6)', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account({ owner_id: 'u-ana' })]),
    )
    // Gemini CLI is not offered: Google's official tool is Antigravity.
    const others = sessionTools().filter(
      (d) => d !== 'claude' && d !== 'gemini-cli',
    )
    expect(others.length).toBeGreaterThan(0)
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue(account({ owner_id: 'u-ana', driver: others[0] }))
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your other tools' })
    const rows = within(list).getAllByRole('listitem')
    // One row per tool, the one with an account of theirs not among them.
    expect(rows).toHaveLength(others.length)
    expect(list).not.toHaveTextContent('Gemini CLI')
    expect(rows[0]).toHaveTextContent(`${toolName(others[0])}Not signed in.`)
    await userEvent.click(
      within(rows[0]).getByRole('button', {
        name: `Sign in to ${toolName(others[0])}`,
      }),
    )
    expect(post.mock.calls[0].slice(0, 2)).toEqual([
      '/v1/m/sessions/provider-accounts/mine',
      { driver: others[0] },
    ])
  })

  // On 1.0.0: «Create my account», then the person's API key bound to it; sessions ran
  // on it while the row said «Not signed in. Signing in to your own account is not available».
  it("an own account that runs on the person's API key says so, never not signed in", async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({
          account_ref: 'ppf_luka',
          owner_id: 'u-ana',
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_luka',
          provider_kind: 'anthropic',
          provider_name: 'Luka key',
        }),
      ]),
    )
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const row = within(list).getByRole('listitem')
    expect(row).toHaveTextContent('Claude CodeAPI key · Luka key')
    expect(within(row).getByText('Runs on your API key Luka key.')).toHaveClass(
      'sr-only',
    )
    expect(row).not.toHaveTextContent('Not signed in')
    expect(within(row).queryByRole('button', { name: /Sign in/ })).toBeNull()
    expect(
      within(row).queryByRole('link', { name: /Add an API key/ }),
    ).toBeNull()
    expectNoRawI18nKeys(row)
  })

  it('two accounts of one tool are told apart: each row by its key, each Settings by its account', async () => {
    ana()
    quiet()
    const onKey = (ref: string, name: string) =>
      account({
        account_ref: ref,
        name: ref,
        display_name: name,
        driver: 'opencode',
        owner_id: 'u-ana',
        auth_source: 'managed_injection',
        provider_record_ref: `prv_${ref}`,
        provider_name: name,
      })
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        onKey('ppf_one', 'Anthropic key'),
        account({ account_ref: 'ppf_claude', owner_id: 'u-ana' }),
        onKey('ppf_two', 'DeepSeek key'),
      ]),
    )
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your accounts' })
    const settings = within(list)
      .getAllByRole('button', { name: /^Settings for/ })
      .map((button) => button.getAttribute('aria-label'))
    expect(settings).toEqual([
      'Settings for OpenCode, Anthropic key',
      'Settings for OpenCode, DeepSeek key',
      // One account of its tool needs no more than the tool's name.
      'Settings for Claude Code',
    ])
    // The two of one tool stand together, its name drawn once and said for both.
    const names = within(list).getAllByText('OpenCode')
    expect(names).toHaveLength(2)
    expect(names[0]).not.toHaveClass('sr-only')
    expect(names[1]).toHaveClass('sr-only')
  })

  // At a restart the server names the profiles that have no name, the ones on a key or on a
  // local model included, and they come in the person's list of accounts from then on.
  it('a profile on a key or on a local model does not take the place of an own account of its tool', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([
        account({
          account_ref: 'ppf_key',
          owner_id: 'u-ana',
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_key',
          provider_name: 'Ana key',
        }),
        account({
          account_ref: 'ppf_ollama',
          driver: 'opencode',
          owner_id: 'u-ana',
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_ollama',
          provider_name: 'Ollama',
        }),
        account({
          account_ref: 'ppf_qwen',
          driver: 'qwen-code',
          owner_id: 'u-ana',
          auth_source: 'managed_injection',
          provider_record_ref: 'prv_qwen',
          provider_name: 'Qwen key',
        }),
        account({
          account_ref: 'ppf_codex',
          driver: 'codex',
          owner_id: 'u-ana',
        }),
      ]),
    )
    const post = vi
      .spyOn(http, 'post')
      .mockResolvedValue({ account_ref: 'ppf_new' })
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your other tools' })
    for (const driver of ['claude', 'opencode'])
      expect(
        within(list).getByRole('button', {
          name: `Sign in to ${toolName(driver)}`,
        }),
      ).toBeInTheDocument()
    // Codex has its own account, and Qwen Code only ever runs on a key.
    for (const driver of ['codex', 'qwen-code'])
      expect(within(list).queryByText(toolName(driver))).toBeNull()
    await userEvent.click(
      within(list).getByRole('button', { name: 'Sign in to Claude Code' }),
    )
    expect(post.mock.calls[0].slice(0, 2)).toEqual([
      '/v1/m/sessions/provider-accounts/mine',
      { driver: 'claude' },
    ])
    // The profiles on a key stay in the list, as what they are.
    expect(
      screen.getByRole('list', { name: 'Your accounts' }),
    ).toHaveTextContent('Ana key')
  })

  it('a tool that runs on an API key is offered as Add an API key among the other tools, and makes no account', async () => {
    ana()
    quiet()
    vi.spyOn(agentOpsApi, 'listAccounts').mockResolvedValue(
      page([account({ owner_id: 'u-ana' })]),
    )
    const post = vi.spyOn(http, 'post')
    renderIntel(<HomeView />)
    const list = await screen.findByRole('list', { name: 'Your other tools' })
    for (const driver of ['qwen-code', 'mistral-vibe', 'glm-agent']) {
      const name = toolName(driver)
      const row = within(list)
        .getAllByRole('listitem')
        .find((r) => within(r).queryByText(name, { exact: true }))
      expect(row, name).toBeDefined()
      expect(
        within(row!).queryByRole('button', { name: `Sign in to ${name}` }),
      ).toBeNull()
      expect(
        within(row!).getByRole('link', { name: `Add an API key for ${name}` }),
      ).toBeInTheDocument()
    }
    // Kimi Code and Muse Code sign in with their own device login.
    for (const driver of ['kimi-code', 'muse-code']) {
      expect(
        within(list).getByRole('button', {
          name: `Sign in to ${toolName(driver)}`,
        }),
      ).toBeInTheDocument()
    }
    expect(post).not.toHaveBeenCalled()
  })
})
