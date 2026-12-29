// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A box another folder adds is drawn, and its read made, only for a person who may make that
// read, where its module runs and where its page opens: a box is never a refused read.
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, testUserPrincipal } from '@/test/intel'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { auditApi } from '@/lib/api/endpoints'
import { governanceApi } from '@/features/governance/api'
import { sessionsApi } from '@/features/sessions/api'
import { useModulesStore } from '@/stores/modules'
import { HomeView } from './home-view'
import './i18n'

vi.mock('@/features/extensions', () => ({
  PANEL_EXTENSIONS: {},
  FEATURE_EXTENSIONS: [],
}))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  useNavigate: () => vi.fn(),
  useRouter: () => undefined,
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
}))
vi.mock('./overview-figures', () => ({
  OVERVIEW_FIGURES: [],
  OVERVIEW_BOXES: [
    {
      id: 'sessions',
      order: 10,
      permission: 'boxmodule:thing:read',
      Figure: () => <p>A box of its own</p>,
    },
    {
      id: 'no-such-page',
      order: 20,
      permission: 'boxmodule:thing:read',
      Figure: () => <p>A box with no page</p>,
    },
  ],
}))

const page = (items: unknown[]) => ({ items, has_more: false }) as never
const show = (denied?: string) =>
  renderIntel(<HomeView />, {
    auth: {
      can: (permission) => permission !== denied,
      principal: testUserPrincipal('u-box', 1),
    },
  })

beforeEach(() => {
  vi.spyOn(sessionsApi, 'live').mockResolvedValue(page([]))
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue(page([]))
  vi.spyOn(agentOpsApi, 'listWorkspaces').mockResolvedValue(page([]))
  vi.spyOn(governanceApi, 'listApprovals').mockResolvedValue(page([]))
  vi.spyOn(auditApi, 'recent').mockResolvedValue({ items: [], head_seq: 1 })
})
afterEach(() => {
  vi.restoreAllMocks()
  useModulesStore.setState({ off: new Set() })
})

describe('the boxes other folders add to the Overview', () => {
  it('draws a box for a person who may read it, and none whose page is not in this console', async () => {
    show()
    expect(await screen.findByText('A box of its own')).toBeInTheDocument()
    expect(screen.queryByText('A box with no page')).toBeNull()
  })

  it('draws no box for a person who may not make its read', async () => {
    show('boxmodule:thing:read')
    await screen.findByTestId('home-day')
    expect(screen.queryByText('A box of its own')).toBeNull()
  })

  it('draws no box where its module does not run', async () => {
    useModulesStore.setState({ off: new Set(['boxmodule']) })
    show()
    await screen.findByTestId('home-day')
    expect(screen.queryByText('A box of its own')).toBeNull()
  })
})
