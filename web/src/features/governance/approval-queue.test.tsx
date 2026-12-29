// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
//: the Rules place lists each request with the rule that asked and what it reaches,
// the request that needs this person carries the one orange edge whatever row is
// selected, and approving it is one action that records one decision.
import { renderWithProviders } from '@/test/intel'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { useObjectActionsStore } from '@/stores/object-actions'
import type { ApprovalDTO } from './types'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  dismiss: vi.fn(),
}))
import { fakeRouter } from '@/test/fake-router'

vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))
const auth = vi.hoisted(() => ({
  activeTenant: 't1',
  can: (_permission: string): boolean => true,
  principal: { actor: 'user:reviewer', kind: 'user' },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: { ...actual.PANEL_EXTENSIONS, governanceTabs: [] },
  }
})
const api = vi.hoisted(() => ({
  listApprovals: vi.fn(),
  listDecidedApprovals: vi.fn(),
  getApproval: vi.fn(),
  listDecisions: vi.fn(),
  decide: vi.fn(),
  cancelApproval: vi.fn(),
  sweepApprovals: vi.fn(),
  listPolicies: vi.fn(),
  getPolicy: vi.fn(),
  listIdentities: vi.fn(),
  listGroups: vi.fn(),
  listBindings: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: api }
})

import GovernanceView from './governance-view'
import { pauseAcrossSwitch, renderKept } from '@/test/tenant-switch'

const migration: ApprovalDTO = {
  id: 'apr-migrate',
  action: 'claude.tool.use',
  subject_kind: 'claude.tool',
  subject_ref: 'Bash',
  session_ref: 'osn_migrate',
  requested_by: 'session:osn_migrate',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  policy_ref: 'pol-migrations',
  escalated: false,
  review: { tool: 'Bash', text: 'pnpm db:migrate --env payments-staging' },
}

const registry: ApprovalDTO = {
  id: 'apr-registry',
  action: 'network.connect',
  subject_kind: 'network_destination',
  subject_ref: 'registry.terraform.io',
  requested_by: 'user:sam',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  reason: 'Terraform needs the provider registry',
  escalated: false,
}

// The reviewer's own request: it waits, but not for them (separation of duties).
const own: ApprovalDTO = {
  ...registry,
  id: 'apr-own',
  subject_ref: 'github.com',
  requested_by: 'user:reviewer',
  reason: 'Open a pull request',
}

/** The item of the list that holds a request: its row and, while it is open, the request. */
const itemOf = (text: string) =>
  within(screen.getByRole('list', { name: 'Approval queue' }))
    .getAllByRole('listitem')
    .find((item) => item.textContent?.includes(text))!
const rowOf = (text: string) =>
  itemOf(text).querySelector<HTMLElement>('[data-approval-row]')!
/** The request that leads, and its Approve once: the page's one orange button. */
const leading = () => screen.findByRole('complementary', { name: 'Request' })
const approveOnce = async () =>
  within(await leading()).findByRole('button', { name: 'Approve once' })
/** Requests enough to fold the queue: past the fifth, a request is a row that opens. */
const others: ApprovalDTO[] = Array.from({ length: 4 }, (_, i) => ({
  ...registry,
  id: `apr-other-${i}`,
  subject_ref: `host-${i}.example`,
  reason: `Reach host ${i}`,
}))

beforeEach(() => {
  auth.can = () => true
  auth.principal = { actor: 'user:reviewer', kind: 'user' }
  vi.restoreAllMocks()
  for (const fn of Object.values(api)) fn.mockReset()
  for (const t of Object.values(toast)) t.mockReset()
  for (const fn of ['listIdentities', 'listGroups', 'listBindings'] as const)
    api[fn].mockResolvedValue({ items: [], has_more: false })
  api.listPolicies.mockResolvedValue({ items: [], has_more: false })
  api.listDecidedApprovals.mockResolvedValue({ items: [], has_more: false })
  api.getPolicy.mockImplementation((id: string) =>
    id === 'pol-migrations'
      ? Promise.resolve({
          id,
          name: 'Database migrations need a second person',
          kind: 'approval',
        })
      : Promise.reject(new Error('not found')),
  )
  api.listDecisions.mockResolvedValue({ items: [], has_more: false })
  api.getApproval.mockImplementation((id: string) =>
    Promise.resolve(
      [migration, registry, own, ...others].find((a) => a.id === id),
    ),
  )
  vi.spyOn(agentOpsApi, 'listRuns').mockResolvedValue({
    items: [
      {
        run_ref: 'run-1',
        name: 'Payments migration',
        workspace_ref: 'ws-1',
        state: 'running',
        pending_approval_ref: 'apr-migrate',
        reaches: {
          folders: [{ path: '/srv/payments-api', access: 'write' }],
          hosts: ['api.openai.com'],
        },
      } as never,
    ],
    has_more: false,
  })
  vi.spyOn(agentOpsApi, 'getWorkspace').mockResolvedValue({
    workspace_ref: 'ws-1',
    root_path: '/srv/payments-api',
  } as never)
})

// Below the queue: the requests decided since the start of this person's day,
// newest first, each with its state and who decided it.
describe('Approvals: decided today', () => {
  const approved: ApprovalDTO = {
    ...registry,
    id: 'apr-approved',
    reason: 'Read the staging logs',
    status: 'approved',
    approve_count: 1,
    decided_at: '2026-11-16T10:30:00.000000000Z',
    decided_by: [
      {
        user_id: 'u-ana',
        display_name: 'Ana Ruiz',
        decision: 'approve',
      },
    ],
  }
  const rejected: ApprovalDTO = {
    ...registry,
    id: 'apr-rejected',
    reason: 'Push the release branch',
    status: 'rejected',
    reject_count: 1,
    decided_at: '2026-11-16T11:00:00.000000000Z',
    decided_by: [{ user_id: 'u-ben', decision: 'reject' }],
  }
  const decidedSection = async () =>
    (await screen.findByRole('heading', { name: 'Decided today' })).closest(
      'section',
    )!

  it('lists today’s decisions below the queue, newest first, with who decided', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    api.listDecidedApprovals.mockResolvedValue({
      items: [rejected, approved],
      has_more: false,
    })
    api.getApproval.mockImplementation((id: string) =>
      Promise.resolve([migration, approved, rejected].find((a) => a.id === id)),
    )
    renderWithProviders(<GovernanceView />)
    const section = await decidedSection()
    await within(section).findByText('Push the release branch')
    const rows = within(section).getAllByRole('button')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('Push the release branch')
    expect(rows[0]).toHaveTextContent('by u-ben')
    expect(rows[1]).toHaveTextContent('Read the staging logs')
    expect(rows[1]).toHaveTextContent('by Ana Ruiz')

    const midnight = new Date()
    midnight.setHours(0, 0, 0, 0)
    expect(api.listDecidedApprovals).toHaveBeenCalledWith(
      midnight.toISOString(),
    )

    // A decided row opens the request beside the queue, as a queue row does.
    await user.click(rows[1])
    expect(rows[1]).toHaveAttribute('aria-current', 'true')
    expect(api.getApproval).toHaveBeenCalledWith('apr-approved')
  })

  // The read is one page (the store gives no cursor for this order), so a
  // day with more decisions than the page says that more exist.
  it('says that more were decided today when the page is not all of them', async () => {
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    api.listDecidedApprovals.mockResolvedValue({
      items: [rejected, approved],
      has_more: true,
    })
    renderWithProviders(<GovernanceView />)
    const section = await decidedSection()
    await within(section).findByText('Push the release branch')
    expect(
      within(section).getByText(
        'Showing the latest 2. More were decided today.',
      ),
    ).toBeInTheDocument()
  })

  it('says nothing about more when the page holds all of today', async () => {
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    api.listDecidedApprovals.mockResolvedValue({
      items: [rejected, approved],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    const section = await decidedSection()
    await within(section).findByText('Push the release branch')
    expect(within(section).queryByText(/More were decided today/)).toBeNull()
  })

  it('says in one line that nothing was decided today', async () => {
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    renderWithProviders(<GovernanceView />)
    const section = await decidedSection()
    expect(
      await within(section).findByText('Nothing has been decided today.'),
    ).toBeInTheDocument()
    expect(within(section).queryAllByRole('button')).toHaveLength(0)
  })
})

describe('Approvals: the flag stays on the request that needs you', () => {
  it('flags the first request this person may decide, and selecting another row leaves the flag there', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [own, migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    const flagged = () =>
      screen
        .getAllByRole('button')
        .filter((b) => b.getAttribute('data-flagged') === 'true')

    // Their own request waits for someone else: the flag is on the migration.
    expect(flagged()).toEqual([rowOf('pnpm db:migrate')])
    // The flagged request is the one open on the right.
    expect(rowOf('pnpm db:migrate')).toHaveAttribute('aria-current', 'true')

    await user.click(rowOf('Terraform needs the provider registry'))

    // Selection moved (a tone step); the orange edge did not follow it.
    expect(rowOf('Terraform needs the provider registry')).toHaveAttribute(
      'aria-current',
      'true',
    )
    expect(rowOf('pnpm db:migrate')).not.toHaveAttribute('aria-current')
    expect(flagged()).toEqual([rowOf('pnpm db:migrate')])
  })

  it('marks the flagged request without a coloured side border; selection stays a background tone', async () => {
    api.listApprovals.mockResolvedValue({
      items: [own, migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')

    expect(rowOf('pnpm db:migrate')).toHaveAttribute('data-flagged', 'true')
    expect(rowOf('pnpm db:migrate')).not.toHaveClass('border-l-accent')
    expect(rowOf('pnpm db:migrate')).toHaveClass('bg-active')
  })

  it('is the shared boxed list, the request that needs you on its tint', async () => {
    api.listApprovals.mockResolvedValue({
      items: [own, migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    const list = screen.getByRole('list', { name: 'Approval queue' })
    expect(list).toHaveAttribute('data-slot', 'boxed-list')
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(3)
    for (const row of rows)
      expect(row).toHaveAttribute('data-slot', 'boxed-list-row')
    const tinted = rows.filter((r) => r.hasAttribute('data-attention'))
    const needsYou = rowOf('pnpm db:migrate').closest('[role=listitem]')
    expect(tinted).toEqual([needsYou])
  })

  it('flags nothing for a person who may not decide', async () => {
    auth.can = (p) => p !== 'governance:approval:admin'
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    expect(
      screen
        .getAllByRole('button')
        .filter((b) => b.getAttribute('data-flagged') === 'true'),
    ).toEqual([])
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
  })
})

// The engine answers who may decide a request (`may_decide`, `deciders`) and whether an
// approved one was spent (`consumed`): the queue and the open request say what it says
// and derive no right from a role.
describe('Approvals: who may decide is what the engine says', () => {
  const flaggedCount = () =>
    screen
      .getAllByRole('button')
      .filter((b) => b.getAttribute('data-flagged') === 'true').length

  it('flags and offers a request the engine says this person may decide, without the approver permission', async () => {
    auth.can = (p) => p !== 'governance:approval:admin'
    const theirs = { ...migration, may_decide: true }
    api.listApprovals.mockResolvedValue({
      items: [registry, theirs],
      has_more: false,
    })
    api.getApproval.mockResolvedValue(theirs)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByRole('button', { name: 'Approve once' }),
    ).toBeEnabled()
    expect(rowOf('pnpm db:migrate')).toHaveAttribute('data-flagged', 'true')
    expect(flaggedCount()).toBe(1)
  })

  it('neither flags nor offers a request the engine says this person may not decide', async () => {
    const refused = { ...migration, may_decide: false }
    api.listApprovals.mockResolvedValue({
      items: [refused, { ...registry, may_decide: false }],
      has_more: false,
    })
    api.getApproval.mockResolvedValue(refused)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    await within(panel).findByRole('button', { name: 'Cancel' })
    expect(
      within(panel).queryByRole('button', { name: 'Approve once' }),
    ).toBeNull()
    expect(within(panel).queryByRole('button', { name: 'Deny' })).toBeNull()
    expect(flaggedCount()).toBe(0)
  })

  it('offers a request the person raised where the engine says they decide it, without saying they cannot', async () => {
    const proposal = { ...own, may_decide: true }
    api.listApprovals.mockResolvedValue({ items: [proposal], has_more: false })
    api.getApproval.mockResolvedValue(proposal)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByRole('button', { name: 'Approve once' }),
    ).toBeEnabled()
    expect(
      within(panel).queryByText(/cannot approve (your|their) own request/),
    ).toBeNull()
  })

  it('names who may decide a request this person may not', async () => {
    const waiting = {
      ...registry,
      may_decide: false,
      deciders: [
        { user_id: 'u-ana', display_name: 'Ana Ruiz' },
        { user_id: 'u-luis', display_name: 'Luis Gil' },
      ],
    }
    api.listApprovals.mockResolvedValue({ items: [waiting], has_more: false })
    api.getApproval.mockResolvedValue(waiting)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByText(
        'Who can decide it: Ana Ruiz and Luis Gil.',
      ),
    ).toBeInTheDocument()
  })

  it('says so when nobody else may decide it', async () => {
    const alone = { ...own, may_decide: false, deciders: [] }
    api.listApprovals.mockResolvedValue({ items: [alone], has_more: false })
    api.getApproval.mockResolvedValue(alone)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByText('No one else can decide this request.'),
    ).toBeInTheDocument()
    expect(
      within(panel).getByText('You cannot approve your own request.'),
    ).toBeInTheDocument()
    expect(within(panel).queryByText(/Another administrator/)).toBeNull()
    expect(within(panel).queryByText(/Who can decide it/)).toBeNull()
  })

  it('says nothing of who decides where the engine does not say', async () => {
    const unknown = { ...registry, may_decide: false }
    api.listApprovals.mockResolvedValue({ items: [unknown], has_more: false })
    api.getApproval.mockResolvedValue(unknown)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    await within(panel).findByRole('button', { name: 'Cancel' })
    expect(within(panel).queryByText(/Who can decide it/)).toBeNull()
    expect(within(panel).queryByText(/No one else can decide/)).toBeNull()
  })

  it('names a decider the engine sends without a name in neutral words, never as a member', async () => {
    const waiting = {
      ...registry,
      may_decide: false,
      deciders: [
        { user_id: 'u-ana', display_name: 'Ana Ruiz' },
        { user_id: 'u-root' },
      ],
    }
    api.listApprovals.mockResolvedValue({ items: [waiting], has_more: false })
    api.getApproval.mockResolvedValue(waiting)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByText(
        'Who can decide it: Ana Ruiz and someone with approval rights.',
      ),
    ).toBeInTheDocument()
  })

  it('A and D do nothing on a request the engine says this person may not decide', async () => {
    const user = userEvent.setup()
    const refused = { ...migration, may_decide: false }
    api.listApprovals.mockResolvedValue({ items: [refused], has_more: false })
    api.getApproval.mockResolvedValue(refused)
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    await within(panel).findByRole('button', { name: 'Cancel' })
    await user.keyboard('a')
    await user.keyboard('d')
    expect(api.decide).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('says whether an approved request has been used, as the engine records it', async () => {
    const items: ApprovalDTO[] = [
      { ...registry, status: 'approved', approve_count: 1, consumed: false },
      { ...migration, status: 'approved', approve_count: 1, consumed: true },
    ]
    api.listApprovals.mockResolvedValue({ items, has_more: false })
    api.getApproval.mockImplementation((id: string) =>
      Promise.resolve(items.find((a) => a.id === id)),
    )
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Approved, not used')
    expect(
      within(itemOf('Terraform needs the provider registry')).getByText(
        'Approved, not used',
      ),
    ).toBeInTheDocument()
    expect(
      within(itemOf('pnpm db:migrate')).getByText('Approved, used'),
    ).toBeInTheDocument()
  })
})

// The queue reads at a glance how risky each request is and how long it has waited,
// from the engine's derived tier and the time the request was made.
describe('Approvals: each row says its risk and how long it has waited', () => {
  it('shows the risk tier the engine derived and the age of the request in its row', async () => {
    const asked = '2026-11-11T10:00:00Z'
    api.listApprovals.mockResolvedValue({
      items: [
        { ...migration, risk_tier: 'high', created_at: asked },
        { ...registry, risk_tier: 'critical' },
      ],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    expect(
      within(rowOf('pnpm db:migrate')).getByText('High'),
    ).toBeInTheDocument()
    expect(
      within(rowOf('Terraform needs')).getByText('Critical'),
    ).toBeInTheDocument()
    expect(
      rowOf('pnpm db:migrate').querySelector(`time[datetime="${asked}"]`),
    ).not.toBeNull()
  })

  it('keeps the name its room at phone width: the right-hand group wraps under it', async () => {
    api.listApprovals.mockResolvedValue({
      items: [{ ...migration, risk_tier: 'high' }],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findByText('High')
    const row = rowOf('pnpm db:migrate')
    const group = within(row).getByText('High').closest('.ml-auto')
    expect(group).not.toBeNull()
    expect(group?.parentElement).toHaveClass('flex-wrap')
  })
})

describe('Approvals: each request says what runs, what it reaches and the rule that asked', () => {
  it('shows the command, the rule and the reach in a folded row and in the open request', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry, ...others],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)

    const panel = await leading()
    const command = await within(panel).findByText(
      'pnpm db:migrate --env payments-staging',
    )
    expect(command.tagName).toBe('PRE')
    const fact = (label: string) =>
      within(panel).getByText(label, { selector: 'dt' }).parentElement
    await waitFor(() =>
      expect(fact('Rule')).toHaveTextContent(
        'Database migrations need a second person',
      ),
    )
    await waitFor(() =>
      expect(fact('Reaches')).toHaveTextContent(
        '/srv/payments-api (write), api.openai.com',
      ),
    )
    expect(fact('Approved by')).toHaveTextContent('0 of 1')

    // Another request picked, this one folds to its row, which still says all three.
    await user.click(rowOf('Terraform needs the provider registry'))
    const row = rowOf('pnpm db:migrate')
    expect(row).toHaveAttribute('aria-expanded', 'false')
    expect(
      await within(row).findByText(
        'Matched: Database migrations need a second person',
      ),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(row).toHaveTextContent(
        'Reaches: /srv/payments-api (write), api.openai.com',
      ),
    )
    expect(
      row.querySelector(
        '[title="Reaches: /srv/payments-api (write), api.openai.com"]',
      ),
    ).not.toBeNull()
    // A new network destination reaches the host it names; no rule matched it.
    const other = rowOf('Reach host 0')
    expect(other).toHaveTextContent('Reaches: host-0.example')
    expect(
      within(other).getByText('Matched: no rule, so the default applies'),
    ).toBeInTheDocument()
  })

  it('keeps dollar replacement characters literal in the full reach tooltip', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [
        {
          run_ref: 'run-1',
          name: 'Payments migration',
          workspace_ref: 'ws-1',
          state: 'running',
          pending_approval_ref: 'apr-migrate',
          reaches: {
            folders: [{ path: '/srv/a$$b$&c', access: 'write' }],
            hosts: ['api.openai.com'],
          },
        } as never,
      ],
      has_more: false,
    })
    api.listApprovals.mockResolvedValue({
      items: [registry, ...others, migration],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    const row = await waitFor(() => {
      const found = rowOf('pnpm db:migrate')
      expect(found).toBeDefined()
      return found
    })
    expect(
      await within(row).findByTitle(
        'Reaches: /srv/a$$b$&c (write), api.openai.com',
      ),
    ).toBeInTheDocument()
  })

  it('leads a request a person raised with their words, never with its kind name', async () => {
    api.listApprovals.mockResolvedValue({
      items: [registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    expect(screen.queryByText('Network connect')).toBeNull()
  })

  it('says nothing of whether the person who asked may decide, which only the engine knows', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    await user.click(rowOf('Terraform needs the provider registry'))
    const panel = screen.getByRole('complementary', { name: 'Request' })
    await within(panel).findByRole('button', { name: 'Approve once' })
    expect(
      within(panel).queryByText(/cannot approve their own request/),
    ).toBeNull()
  })
})

describe('Approvals: approving the flagged request is one action', () => {
  it('Approve once records one approval with one click, and no dialog opens', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    api.decide.mockResolvedValue({ ...migration, status: 'approved' })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')

    await user.click(await approveOnce())

    await waitFor(() => expect(api.decide).toHaveBeenCalledTimes(1))
    expect(api.decide).toHaveBeenCalledWith(
      'apr-migrate',
      {
        decision: 'approve',
      },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(screen.queryByRole('dialog')).toBeNull()
    await waitFor(() =>
      expect(toast.success.mock.calls[0]?.[0]).toBe(
        'Decision recorded — approved',
      ),
    )
    // Still one decision once it has been recorded.
    expect(api.decide).toHaveBeenCalledTimes(1)
  })

  it('A approves the open request once; D opens the denial', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    api.decide.mockResolvedValue({ ...migration, status: 'approved' })
    renderWithProviders(<GovernanceView />)
    await approveOnce()

    await user.keyboard('d')
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('button', { name: 'Deny' }),
    ).toBeInTheDocument()
    // A key pressed while the dialog is open belongs to the dialog, even with the focus
    // on a button and not in its note.
    within(dialog).getByRole('button', { name: 'Deny' }).focus()
    await user.keyboard('a')
    expect(api.decide).not.toHaveBeenCalled()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    await user.keyboard('a')
    await waitFor(() => expect(api.decide).toHaveBeenCalledTimes(1))
    expect(api.decide).toHaveBeenCalledWith(
      'apr-migrate',
      {
        decision: 'approve',
      },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('A does nothing while the person types in the search field', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    await user.type(screen.getByRole('searchbox'), 'a')
    expect(api.decide).not.toHaveBeenCalled()
  })
})

import { navLeader } from '@/lib/keybindings/model'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

describe('Approvals: a bare key never decides what the person is not reading', () => {
  it('D does nothing while the status filter has the focus (its own typeahead)', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    // `d` names no status, so the filter stays as it is and only the guard decides.
    screen.getByRole('combobox', { name: 'Status' }).focus()
    await user.keyboard('d')
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(api.decide).not.toHaveBeenCalled()
  })

  it('A does nothing as the second half of a g sequence, whichever listener runs first', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    navLeader.arm(Date.now() + 60_000)
    try {
      await user.keyboard('a')
    } finally {
      navLeader.disarm()
    }
    expect(api.decide).not.toHaveBeenCalled()
  })

  it('keeps the decided request on screen: the next one is not swapped in under the key', async () => {
    const user = userEvent.setup()
    const approved = {
      ...migration,
      status: 'approved' as const,
      approve_count: 1,
    }
    api.listApprovals
      .mockResolvedValueOnce({ items: [migration, registry], has_more: false })
      .mockResolvedValue({ items: [registry], has_more: false })
    api.decide.mockResolvedValue(approved)
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    api.getApproval.mockImplementation((id: string) =>
      Promise.resolve(id === migration.id ? approved : registry),
    )

    await user.keyboard('a')
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    // The queue moved on; the panel did not.
    await waitFor(() =>
      expect(
        screen.queryByText('pnpm db:migrate --env payments-staging', {
          selector: '[data-approval-row] *',
        }),
      ).toBeNull(),
    )
    await waitFor(() =>
      expect(rowOf('Terraform needs the provider registry')).toHaveAttribute(
        'data-flagged',
        'true',
      ),
    )
    const panel = screen.getByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByText('pnpm db:migrate --env payments-staging'),
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(
        within(panel).queryByRole('button', { name: 'Approve once' }),
      ).toBeNull(),
    )
    await user.keyboard('a')
    expect(api.decide).toHaveBeenCalledTimes(1)
  })

  it('opens the linked request even when the queue does not list it, never another one', async () => {
    fakeRouter.reset('/permissions?tab=approvals&approval=apr-gone')
    try {
      api.listApprovals.mockResolvedValue({
        items: [migration, registry],
        has_more: false,
      })
      api.getApproval.mockImplementation((id: string) =>
        Promise.resolve(
          id === 'apr-gone'
            ? {
                ...registry,
                id,
                status: 'expired',
                reason: 'Linked from the bell',
              }
            : migration,
        ),
      )
      renderWithProviders(<GovernanceView />)
      const panel = await screen.findByRole('complementary', {
        name: 'Request',
      })
      expect(
        (await within(panel).findAllByText('Linked from the bell')).length,
      ).toBeGreaterThan(0)
      expect(
        within(panel).queryByRole('button', { name: 'Approve once' }),
      ).toBeNull()
      // The flag still marks the request that waits for this person.
      expect(rowOf('pnpm db:migrate')).toHaveAttribute('data-flagged', 'true')
    } finally {
      fakeRouter.reset('/')
    }
  })

  it('does not offer a second decision on a request this person already approved', async () => {
    api.listApprovals.mockResolvedValue({
      items: [{ ...migration, required_approvals: 2, approve_count: 1 }],
      has_more: false,
    })
    api.listDecisions.mockResolvedValue({
      items: [{ decision: 'approve', decider: 'user:reviewer' }],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(panel).findByText(
        'You approved this request. It waits for another approver.',
      ),
    ).toBeInTheDocument()
    expect(
      within(panel).queryByRole('button', { name: 'Approve once' }),
    ).toBeNull()
  })
})

describe('Approvals: what cannot be read is said, never guessed', () => {
  it('says the rule could not be read when its read fails', async () => {
    api.getPolicy.mockRejectedValue(new Error('boom'))
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    renderWithProviders(<GovernanceView />)
    await waitFor(() => expect(rowOf('pnpm db:migrate')).toBeDefined())
    expect(
      await within(itemOf('pnpm db:migrate')).findByText(
        'A rule that could not be read',
      ),
    ).toBeInTheDocument()
  })

  it('says a reach the engine could not read in full is incomplete', async () => {
    vi.mocked(agentOpsApi.listRuns).mockResolvedValue({
      items: [
        {
          run_ref: 'run-1',
          name: 'Payments migration',
          state: 'running',
          pending_approval_ref: 'apr-migrate',
          reaches: {
            folders: [{ path: '/srv/payments-api', access: 'write' }],
            hosts: [],
            reason: 'the provider profile could not be read',
          },
        } as never,
      ],
      has_more: false,
    })
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    renderWithProviders(<GovernanceView />)
    await waitFor(() => expect(rowOf('pnpm db:migrate')).toBeDefined())
    await waitFor(() =>
      expect(itemOf('pnpm db:migrate')).toHaveTextContent(
        '/srv/payments-api (write), more that could not be read',
      ),
    )
  })
})

describe('Approvals: the queue around the decision', () => {
  it('filters the rows by the search and says when nothing matches', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    await user.type(screen.getByRole('searchbox'), 'terraform')
    expect(
      screen
        .getAllByRole('button')
        .filter((b) => b.hasAttribute('data-approval-row')),
    ).toEqual([rowOf('Terraform needs the provider registry')])
    await user.clear(screen.getByRole('searchbox'))
    await user.type(screen.getByRole('searchbox'), 'nothing like it')
    expect(
      screen.getByText('No request matches the search'),
    ).toBeInTheDocument()
  })

  it('cancels the open request from the panel through its confirmation', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    api.cancelApproval.mockResolvedValue({ ...migration, status: 'canceled' })
    renderWithProviders(<GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(
      within(dialog).getByRole('button', { name: 'Cancel request' }),
    )
    await waitFor(() =>
      expect(api.cancelApproval).toHaveBeenCalledWith(
        'apr-migrate',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })
})

describe('Approvals: the queue from the keyboard', () => {
  it('offers the open request to the palette by its words, never its id', async () => {
    api.listApprovals.mockResolvedValue({
      items: [registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await waitFor(() =>
      expect(useObjectActionsStore.getState().current?.label).toBe(
        'Terraform needs the provider registry',
      ),
    )
  })

  it('walks the rows on j and k and opens the focused one on Enter', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await screen.findAllByText('Terraform needs the provider registry')
    rowOf('pnpm db:migrate').focus()

    await user.keyboard('j')
    expect(rowOf('Terraform needs the provider registry')).toHaveFocus()
    // The last row holds: `j` past it moves nothing.
    await user.keyboard('j')
    expect(rowOf('Terraform needs the provider registry')).toHaveFocus()
    await user.keyboard('{Enter}')
    expect(rowOf('Terraform needs the provider registry')).toHaveAttribute(
      'aria-current',
      'true',
    )
    await user.keyboard('k')
    expect(rowOf('pnpm db:migrate')).toHaveFocus()
  })
})

// A cancel confirmed offline and resumed after a tenant switch cancels the
// request in the tenant that confirmed it.
describe('a request cancel paused across a tenant switch', () => {
  afterEach(() => {
    auth.activeTenant = 't1'
  })

  it('cancels the request in the tenant that confirmed it', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({ items: [migration], has_more: false })
    api.cancelApproval.mockResolvedValue({ ...migration, status: 'canceled' })
    const view = renderKept(() => <GovernanceView />)
    const panel = await screen.findByRole('complementary', { name: 'Request' })
    await user.click(within(panel).getByRole('button', { name: 'Cancel' }))
    const dialog = await screen.findByRole('dialog')
    await pauseAcrossSwitch(
      () =>
        user.click(
          within(dialog).getByRole('button', { name: 'Cancel request' }),
        ),
      () => {
        auth.activeTenant = 't2'
      },
      view.rerenderKept,
      api.cancelApproval,
    )
    await waitFor(() =>
      expect(api.cancelApproval).toHaveBeenCalledWith(
        'apr-migrate',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })
})

// Up to five waiting requests are read and answered whole; one of them leads, and it alone
// has the orange button and the keys.
describe('Approvals: every request is whole, and one leads', () => {
  const approvals = () =>
    screen.getAllByRole('button', { name: 'Approve once' })

  it('opens up to five requests, with one orange Approve among them', async () => {
    api.listApprovals.mockResolvedValue({
      items: [migration, registry, ...others.slice(0, 3)],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    expect(approvals()).toHaveLength(5)
    const orange = approvals().filter((b) => /bg-accent/.test(b.className))
    expect(orange).toEqual([await approveOnce()])
    expect(orange[0]).toHaveAttribute('aria-keyshortcuts', 'A')
    expect(
      approvals().filter((b) => b.hasAttribute('aria-keyshortcuts')),
    ).toHaveLength(1)
  })

  it('folds them to rows from the sixth, and opens the one picked in place', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry, ...others],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    expect(approvals()).toHaveLength(1)
    await user.click(rowOf('Reach host 1'))
    expect(approvals()).toHaveLength(1)
    expect(itemOf('Reach host 1')).toContainElement(await approveOnce())
  })

  it('moves the lead to the request the person moves into, so A decides that one', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    api.decide.mockResolvedValue({ ...registry, status: 'approved' })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    within(itemOf('Terraform needs the provider registry'))
      .getByRole('button', { name: 'Deny' })
      .focus()
    await waitFor(async () =>
      expect(itemOf('Terraform needs the provider registry')).toContainElement(
        await leading(),
      ),
    )
    await user.keyboard('a')
    await waitFor(() => expect(api.decide).toHaveBeenCalledTimes(1))
    expect(api.decide.mock.calls[0][0]).toBe('apr-registry')
  })

  it('A does nothing from the row of another request than the one that leads', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    rowOf('Terraform needs the provider registry').focus()
    await user.keyboard('a')
    expect(api.decide).not.toHaveBeenCalled()
  })
})

describe('Approvals: waiting and decided', () => {
  const decided: ApprovalDTO = {
    ...registry,
    id: 'apr-old',
    reason: 'Read the billing export',
    status: 'approved',
    approve_count: 1,
    decided_at: '2026-11-02T10:30:00Z',
    decided_by: [
      { user_id: 'u-ana', display_name: 'Ana Ruiz', decision: 'approve' },
    ],
  }

  it('says how many wait and how many were decided, and shows each list', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [migration, registry],
      has_more: false,
    })
    // Decided before today: the day's list is empty and the whole one is not.
    api.listDecidedApprovals.mockImplementation((since: string) =>
      Promise.resolve(
        since.startsWith('1970')
          ? { items: [decided], has_more: true }
          : { items: [], has_more: false },
      ),
    )
    api.getApproval.mockImplementation((id: string) =>
      Promise.resolve([migration, registry, decided].find((a) => a.id === id)),
    )
    renderWithProviders(<GovernanceView />)
    await approveOnce()
    expect(screen.getByRole('radio', { name: 'Waiting 2' })).toBeChecked()
    await user.click(await screen.findByRole('radio', { name: 'Decided 1+' }))

    const list = await screen.findByRole('list', { name: 'Decided' })
    expect(within(list).getByRole('complementary')).toHaveTextContent(
      'Ana Ruiz, 1 of 1',
    )
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
    expect(
      screen.getByText('Showing 1. More were decided.'),
    ).toBeInTheDocument()
  })
})

describe('Approvals: the rules that ask', () => {
  const rule = (over: object) => ({
    id: 'p-1',
    name: 'Database migrations need a second person',
    kind: 'approval',
    enabled: true,
    spec: { required_approvals: 2, match: { action: 'claude.tool.use' } },
    ...over,
  })

  it('names each approval rule in force with what it asks for', async () => {
    api.listApprovals.mockResolvedValue({ items: [], has_more: false })
    api.listPolicies.mockResolvedValue({
      items: [
        rule({}),
        rule({ id: 'p-2', name: 'Switched off', enabled: false }),
        rule({ id: 'p-3', name: 'A deny rule', kind: 'abac', spec: {} }),
      ],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    const list = await screen.findByRole('list', { name: 'Rules that ask' })
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent('Claude tool use')
    expect(rows[0]).toHaveTextContent('2 approvals')
    expect(
      screen.getByRole('link', { name: 'See and change the rules' }),
    ).toHaveAttribute('href', '/permissions?tab=policies')
  })

  it('draws nothing for a person who may not read the rules', async () => {
    auth.can = (p) => p !== 'governance:policy:read'
    api.listApprovals.mockResolvedValue({ items: [], has_more: false })
    renderWithProviders(<GovernanceView />)
    await screen.findByText('No pending approvals')
    expect(screen.queryByText('Rules that ask')).toBeNull()
    expect(api.listPolicies).not.toHaveBeenCalled()
  })
})
