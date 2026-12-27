// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { FEATURE_EXTENSIONS } from '@/features/extensions'
import { renderWithProviders } from '@/test/intel'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { clientAtEdition } from '@/test/edition-tree'
import { screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'

vi.mock('@tanstack/react-router', () => ({
  //useUrlState follows the location, so the mock has to answer it.
  useRouterState: () => '',
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
}))
vi.mock('@/features/killswitch/api', () => ({
  killswitchApi: { state: vi.fn() },
  killswitchKeys: { state: (t: string | null) => ['ks', t, 'state'] },
}))
vi.mock('@/features/governance/api', () => ({
  governanceApi: { getApproval: vi.fn() },
}))

import { governanceApi } from '@/features/governance/api'
import { killswitchApi } from '@/features/killswitch/api'
import { GovernancePanel } from './governance-panel'

// The cost view is the licensed overlay's FinOps where it registers one, else the stored
// budgets (registry COST_VIEW), which features/finops/edition-views.tsx declares: the
// Community export withholds that folder and offers no budget link to anyone.
const business = FEATURE_EXTENSIONS.some((view) => view.id === 'finops')
let grants: Set<string>

const baseRun: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run-x',
  transport: 'stream-json',
  permission_mode: 'bypassPermissions',
  isolation: 'native',
  state: 'running',
  agent_ref: 'agent:a1',
  approval_ref: 'appr-1',
  last_event_seq: 1,
  pep_provisioned: true,
  record_io: true,
  critical: true,
}

function renderPanel(run: RunDTO) {
  return renderWithProviders(<GovernancePanel run={run} />, {
    queryClient: clientAtEdition('business'),
    auth: {
      activeTenant: 't1',
      can: (permission) => grants.has(permission),
    },
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  grants = new Set(['governance:killswitch:read', 'governance:approval:read'])
})

describe('GovernancePanel', () => {
  it.each([
    ['finops:budget:read', HOLDS_EDITION_FOLDERS && !business],
    ['finops:spend:read', business],
  ])(
    'offers stored budgets only with the destination permission %s',
    (permission, visible) => {
      grants = new Set([permission])
      renderPanel(baseRun)
      const link = screen.queryByRole('link', { name: /finops|budgets/i })
      if (visible)
        expect(link).toHaveAttribute(
          'href',
          business ? '/finops' : '/stored-budgets',
        )
      else expect(link).toBeNull()
    },
  )
  it('shows the governed/recording posture from the run facts and live HITL status', async () => {
    vi.mocked(killswitchApi.state).mockResolvedValue({
      estate_stopped: false,
      active: [],
    })
    vi.mocked(governanceApi.getApproval).mockResolvedValue({
      id: 'appr-1',
      status: 'approved',
      required_approvals: 2,
      approve_count: 2,
      reject_count: 0,
      escalated: false,
    } as never)

    renderPanel(baseRun)
    // The session has a check for its tool calls.
    expect(
      await screen.findByText('Each one is checked before it runs'),
    ).toBeInTheDocument()
    // Recording on.
    expect(
      screen.getByText(/anchored as signed ledger evidence/i),
    ).toBeInTheDocument()
    // Kill switch clear (live read).
    expect(await screen.findByText(/no active stop/i)).toBeInTheDocument()
    // HITL approval resolved live to approved.
    expect(await screen.findByText('Approved')).toBeInTheDocument()
  })

  it('surfaces an engaged estate kill switch as frozen', async () => {
    vi.mocked(killswitchApi.state).mockResolvedValue({
      estate_stopped: true,
      active: [],
    })
    vi.mocked(governanceApi.getApproval).mockResolvedValue({
      id: 'appr-1',
      status: 'pending',
      required_approvals: 2,
      approve_count: 0,
      reject_count: 0,
      escalated: false,
    } as never)

    renderPanel(baseRun)
    await waitFor(() =>
      expect(screen.getByText(/this session is frozen/i)).toBeInTheDocument(),
    )
  })

  it('never shows a green "clear" when the kill-switch read fails (deny-closed honesty)', async () => {
    vi.mocked(killswitchApi.state).mockRejectedValue(
      new Error('killswitch unreachable'),
    )
    vi.mocked(governanceApi.getApproval).mockResolvedValue({
      id: 'appr-1',
      status: 'approved',
      required_approvals: 2,
      approve_count: 2,
      reject_count: 0,
      escalated: false,
    } as never)
    renderPanel(baseRun)
    // The errored read is surfaced as not-provably-clear — NOT "no active stop".
    await waitFor(() =>
      expect(
        screen.getByText('Could not be read, so it may be on'),
      ).toBeInTheDocument(),
    )
    expect(screen.queryByText(/no active stop/i)).not.toBeInTheDocument()
  })

  it('says every tool call is refused when the session has no check for them', async () => {
    vi.mocked(killswitchApi.state).mockResolvedValue({
      estate_stopped: false,
      active: [],
    })
    renderPanel({ ...baseRun, pep_provisioned: false, approval_ref: undefined })
    expect(
      await screen.findByText(
        'All refused: this session has no check for them',
      ),
    ).toBeInTheDocument()
  })
})
