// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { type ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  createTestQueryClient,
  renderIntel,
  screen,
  waitFor,
  within,
} from '@/test/intel'
// NO hand-registered namespaces here. This file used to import `@/features/_intel`
// and `@/features/executive/i18n` for their side effect — which is precisely what
// home-view.tsx does NOT do, so the test read real English copy while the shipped
// front door printed `cost.deltaUp`. The modules that translate now register their
// own namespaces; if that regresses, this test goes red with the raw key.
import { governanceApi } from '@/features/governance/api'
import { agentToolsApi } from '@/features/agent-tools/api'
import { useTenantStore } from '@/stores/tenant'
import { sessionsApi } from '@/features/sessions/api'
import { agentOpsApi } from '@/lib/api/sessions/api'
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
  // The Today strip's figures link through AppLink, which asks for the router and does
  // without one.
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

  vi.restoreAllMocks()
  navigate.mockReset()
  authState.can = () => true
  authState.isSuperadmin = true
  authState.principal = { superadmin: true, grants: [] }
  vi.useRealTimers()
})

const page = (items: unknown[], has_more = false) =>
  ({ items, has_more }) as never

// V6: the limits of the person's accounts, one meter per window of each login a
// tool reported, on Overview.
describe('Overview: Account limits', () => {
  const login = (over: Record<string, unknown>) => ({
    instance: 'default',
    driver: 'claude',
    default: true,
    config_dir: '/home/x/.claude',
    state: 'ready',
    installed: true,
    email: 'a***@example.com',
    limits: [
      { label: '5-hour', percent: 91 },
      { label: 'Weekly', percent: 34 },
    ],
    models: [],
    checked_at: new Date().toISOString(),
    source: 'native',
    ...over,
  })
  const stub = (providers: unknown[]) => {
    authState.can = () => true
    useTenantStore.setState({ activeTenant: 'demo' })
    vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
    vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
    vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
    vi.spyOn(agentToolsApi, 'providers').mockResolvedValue({
      providers,
    } as never)
  }

  it('shows a meter for each window a login reported, named by the login and the window', async () => {
    stub([
      login({}),
      login({
        instance: 'work',
        default: false,
        email: 'w***@example.com',
        limits: [{ label: '5-hour', percent: 100 }],
      }),
    ])
    renderIntel(<HomeView />)
    const limits = await screen.findByRole('region', {
      name: 'Account limits',
    })
    const meters = await within(limits).findAllByRole('meter')
    expect(meters).toHaveLength(3)
    expect(
      within(limits).getByRole('meter', { name: /a\*\*\*@example\.com.*5h/ }),
    ).toHaveAttribute('aria-valuenow', '91')
    expect(
      within(limits).getByRole('meter', { name: /w\*\*\*@example\.com.*5h/ }),
    ).toHaveAttribute('aria-valuenow', '100')
    expect(limits).toHaveTextContent('91%')
    expect(limits).toHaveTextContent('34%')
  })

  // Overview's right column is 20rem: on one line the windows took the row and left the
  // tool's name and login no width, so a Claude Code login and a Codex one read as two bare
  // marks. Each row names its tool and login on a line of its own, by its own vendor mark.
  it('names each login by its tool, its own mark and the login, above its windows', async () => {
    stub([
      login({}),
      login({
        driver: 'codex',
        instance: 'work',
        default: false,
        email: 'w***@example.com',
        limits: [{ label: 'Weekly', percent: 12 }],
      }),
    ])
    renderIntel(<HomeView />)
    const limits = await screen.findByRole('region', {
      name: 'Account limits',
    })
    await within(limits).findAllByRole('meter')
    const rows = [
      ...limits.querySelectorAll<HTMLElement>('[data-slot="boxed-list-row"]'),
    ]
    expect(rows.map((row) => row.dataset.driver)).toEqual(['claude', 'codex'])
    const [claude, codex] = rows
    const head = (row: HTMLElement) => row.firstElementChild as HTMLElement
    expect(head(claude)).toHaveTextContent('Claude Code · a***@example.com')
    expect(head(codex)).toHaveTextContent('Codex · w***@example.com')
    // The name line holds no window: the windows sit on the line under it.
    expect(within(head(claude)).queryByRole('meter')).toBeNull()
    const mark = (row: HTMLElement) =>
      within(head(row)).getByTestId('tool-mark').getAttribute('data-vendor')
    expect(mark(claude)).not.toBe(mark(codex))
  })

  it('leaves a tool that reported nothing out, and the whole section when none did', async () => {
    stub([
      login({ limits: [] }),
      login({ driver: 'codex', state: 'not_signed_in', limits: [] }),
    ])
    const queryClient = createTestQueryClient()
    renderIntel(<HomeView />, { queryClient })
    await waitFor(() => expect(agentToolsApi.providers).toHaveBeenCalled())
    await waitFor(() => expect(queryClient.isFetching()).toBe(0))
    expect(screen.queryByRole('region', { name: 'Account limits' })).toBeNull()
  })
})
