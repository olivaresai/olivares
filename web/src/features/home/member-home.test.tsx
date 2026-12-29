// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Your folders lists each folder a
// member is given with the department it comes through, what a session may do there and Start,
// and the Overview shows no figures of the day. The department is the label on the folder the server authorized.
import type { ReactNode } from 'react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, within } from '@/test/intel'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { http } from '@/lib/api'
import { governanceApi } from '@/features/governance/api'
import { sessionsApi } from '@/features/sessions/api'
import { HomeView } from './home-view'
import './i18n'

vi.mock('@/features/extensions', () => ({
  PANEL_EXTENSIONS: {},
  FEATURE_EXTENSIONS: [],
}))
// The boxes other folders add are read in their own tests; here only the page's own are drawn.
vi.mock('./overview-figures', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./overview-figures')>()),
  OVERVIEW_BOXES: [],
}))
vi.mock('@tanstack/react-router', () => ({
  useRouter: () => null,
  useRouterState: () => '',
  useNavigate: () => vi.fn(),
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
}))

// The engine's member role (core/auth/permission.go memberModulePerms).
const MEMBER_SET = new Set([
  'sessions:workspace:read',
  'sessions:workspace:write',
  'sessions:run:read',
  'sessions:run:write',
  'sessions:stop:write',
  'sessions:output:read',
  'sessions:live:read',
  'sessions:profile:read',
  'governance:session-secret:read',
  'consoleviews:view:read',
])
const ANA = 'u-ana'
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    can: (p: string) => MEMBER_SET.has(p),
    activeTenant: 'demo',
    isSuperadmin: false,
    principal: {
      kind: 'user',
      user_id: ANA,
      actor: `user:${ANA}`,
      display_name: 'Ana',
      superadmin: false,
      grants: [],
    },
  }),
}))

afterEach(() => {
  facts.answered = true
  facts.licensed = 'business'
  vi.restoreAllMocks()
})

const page = (items: unknown[]) => ({ items, has_more: false }) as never

const folder = (ref: string, name: string, mount_mode = 'rw') => ({
  workspace_ref: ref,
  name,
  root_path: `/srv/${ref}`,
  mount_mode,
  max_read_bytes: 0,
  dlp_mode: 'off',
  state: 'active',
})

const facts = vi.hoisted(() => ({ answered: true, licensed: 'business' }))
vi.mock('@/features/console/commercial-edition', async (importOriginal) => ({
  ...(await importOriginal<
    typeof import('@/features/console/commercial-edition')
  >()),
  useHeldEdition: () => facts,
}))

function memberEstate() {
  const at = new Date().toISOString()
  vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
  vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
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
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(
    page([
      {
        ...folder('ws-invoices', 'Invoices 2026'),
        through_label: 'Accounting',
      },
      {
        ...folder('ws-templates', 'Document templates', 'ro'),
        through_label: 'Finance',
      },
      folder('ws-handbook', 'Handbook', 'ro'),
    ]),
  )
}

describe("a member's home (J6: sees only theirs)", () => {
  it('names the department each folder comes through, what a session may do there, and Start', async () => {
    memberEstate()
    const gets = vi.spyOn(http, 'get')
    renderIntel(<HomeView />)
    const folders = await screen.findByRole('region', { name: 'Your folders' })
    expect(
      await within(folders).findByRole('button', {
        name: HOLDS_EDITION_FOLDERS
          ? 'Invoices 2026 Can work Through Accounting Start'
          : 'Invoices 2026 Can work Start',
      }),
    ).toBeInTheDocument()
    expect(
      await within(folders).findByRole('button', {
        name: HOLDS_EDITION_FOLDERS
          ? 'Document templates Read only Through Finance Start'
          : 'Document templates Read only Start',
      }),
    ).toBeInTheDocument()
    if (!HOLDS_EDITION_FOLDERS) {
      expect(within(folders).queryByText(/Through/)).toBeNull()
    }
    // A folder that comes through the role alone names no department.
    expect(
      within(folders).getByRole('button', {
        name: 'Handbook Read only Start',
      }),
    ).toBeInTheDocument()
    expect(gets.mock.calls.map(([path]) => path)).not.toContain(
      '/v1/console/reach',
    )
  })

  it('says no cost of the day', async () => {
    memberEstate()
    const gets = vi.spyOn(http, 'get')
    renderIntel(<HomeView />)
    await screen.findByRole('region', { name: 'Your folders' })
    expect(await screen.findByText('Payment reminders')).toBeInTheDocument()
    expect(
      document.querySelector('[data-testid="home-day"] [data-fact="cost"]'),
    ).toBeNull()
    expect(screen.queryByText(/\$1\.42/)).toBeNull()
    expect(gets.mock.calls.map(([path]) => path)).not.toContain(
      '/v1/console/reach',
    )
  })

  it.each([
    [true, 'community'],
    [true, 'engineer'],
    [false, 'business'],
  ] as const)(
    'keeps Start and hides labels when edition facts are %s/%s',
    async (answered, licensed) => {
      facts.answered = answered
      facts.licensed = licensed
      memberEstate()
      const gets = vi.spyOn(http, 'get')
      renderIntel(<HomeView />)
      const folders = await screen.findByRole('region', {
        name: 'Your folders',
      })
      await within(folders).findByRole('button', {
        name: 'Invoices 2026 Can work Start',
      })
      expect(gets.mock.calls.map(([path]) => path)).not.toContain(
        '/v1/console/reach',
      )
      expect(within(folders).queryByRole('alert')).toBeNull()
      expect(within(folders).queryByText(/Through/)).toBeNull()
    },
  )
})
