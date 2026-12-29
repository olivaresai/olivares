// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { renderIntel, renderWithProviders } from '@/test/intel'
import { formatDateTime, formatShortDateTime } from '@/lib/format'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ApprovalDTO, BindingDTO, PolicyDTO } from './types'
import { ApiError } from '@/lib/api/errors'

import { fakeRouter } from '@/test/fake-router'
import { consoleApi } from '@/features/console/api'

vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: { ...actual.PANEL_EXTENSIONS, governanceTabs: [] },
  }
})

// --- mocks -------------------------------------------------------------------

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
  dismiss: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))

const authState = vi.hoisted(() => ({
  activeTenant: 't1' as string | null,
  can: (_p: string): boolean => true,
  principal: null as { actor: string; kind: string } | null,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
// The scoped administration of roles has its own tests (features/console); here it is the
// section Permissions mounts.
vi.mock('@/features/console/roles-tab', () => ({
  RolesTab: () => <p>Scoped grants and custom roles</p>,
}))
// The identity inventory has its own tests (features/identity): here it is the roster
// Identities mounts.
vi.mock('@/features/identity/inventory-roster', () => ({
  NhiRosterTab: () => (
    <p>The identity inventory, with its filters and detail</p>
  ),
}))
const build = vi.hoisted(() => ({
  community: false as boolean | undefined,
  roles: undefined as string[] | undefined,
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/lib/hooks/use-server-info')>()
  return {
    ...actual,
    useCommunityBuild: () => build.community,
    useServerInfo: () => {
      const info = actual.useServerInfo()
      return build.roles ? { ...info, data: { roles: build.roles } } : info
    },
  }
})
// Exercise the Community composition even when the tests are assembled into a paid tree.
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      capabilitiesTabs: [],
      complianceTabs: [],
      reportingCards: [],
      licenseCards: [],
      governanceTabs: [],
    },
  }
})

const api = vi.hoisted(() => ({
  listIdentities: vi.fn(),
  listGroups: vi.fn(),
  listGroupMembers: vi.fn(),
  listBindings: vi.fn(),
  bindAgentIdentity: vi.fn(),
  unbindAgentIdentity: vi.fn(),
  listPolicies: vi.fn(),
  getPolicy: vi.fn(),
  createPolicy: vi.fn(),
  updatePolicy: vi.fn(),
  deletePolicy: vi.fn(),
  listApprovals: vi.fn(),
  listDecidedApprovals: vi.fn(),
  listBreakGlass: vi.fn(),
  createApproval: vi.fn(),
  getApproval: vi.fn(),
  listDecisions: vi.fn(),
  decide: vi.fn(),
  cancelApproval: vi.fn(),
  sweepApprovals: vi.fn(),
  listVaults: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: api }
})

import GovernanceView from './governance-view'
import IdentitiesPage from './identities-page'
import AgentRiskPage from './agent-risk-page'
import { PolicyEditorDialog } from './policy-editor'
import { NewRequestDialog } from './new-request-dialog'
import { IdentitiesView } from './identities-view'
import { GroupMembersSheet } from './group-members'
import { PoliciesView } from './policies-view'
import { DenyDialog } from './decision-dialog'
import { pauseAcrossSwitch, renderKept } from '@/test/tenant-switch'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

/** The queue's rows (each one a button that opens the request under it). */
const queueRows = () =>
  screen
    .getAllByRole('button')
    .filter((b) => b.hasAttribute('data-approval-row'))
/** The item a row is in: the row and, while it is open, the request under it. */
const itemOf = (row: HTMLElement) =>
  row.closest('[role="listitem"]') as HTMLElement

const pendingApproval: ApprovalDTO = {
  id: 'a1',
  action: 'deploy.release',
  subject_kind: 'deployment',
  subject_ref: 'rel-42',
  requested_by: 'user:u-7',
  status: 'pending',
  required_approvals: 2,
  approve_count: 0,
  reject_count: 0,
  reason: 'Ship the hotfix',
  escalated: false,
}

// A request a person raised shows its own reason in the row and no "does not include what
// will run" note: the reason is the row's sentinel.
const ROW_REASON = 'Ship the hotfix'

const escalatedApproval: ApprovalDTO = {
  ...pendingApproval,
  id: 'a2',
  action: 'data.purge',
  subject_ref: 'tbl-9',
  requested_by: 'token:t-3',
  escalated: true,
  approve_count: 1,
}

beforeEach(() => {
  authState.can = () => true
  build.community = false
  build.roles = undefined
  authState.principal = null
  for (const fn of Object.values(api)) fn.mockReset()
  toast.success.mockReset()
  toast.error.mockReset()
  toast.warning.mockReset()
  // Default resolutions so background tab queries never reject.
  api.listApprovals.mockResolvedValue({ items: [], has_more: false })
  api.listDecidedApprovals.mockResolvedValue({ items: [], has_more: false })
  api.listBreakGlass.mockResolvedValue({ items: [], has_more: false })
  api.listPolicies.mockResolvedValue({ items: [], has_more: false })
  api.listIdentities.mockResolvedValue({ items: [], has_more: false })
  api.listGroups.mockResolvedValue({ items: [], has_more: false })
  api.listBindings.mockResolvedValue({ items: [], has_more: false })
  api.listVaults.mockResolvedValue({ vaults: [] })
  api.getApproval.mockResolvedValue(pendingApproval)
  api.listDecisions.mockResolvedValue({ items: [], has_more: false })
})
afterEach(() => {
  vi.clearAllMocks()
  fakeRouter.reset('/')
})

// The approval queue is the lead tab of Rules, a page of its own: it opens alone, and the
// sections of Permissions below it no longer list it.
const QUEUE_CAPTION =
  'Requests waiting for a decision. Every approve, reject and cancel is recorded.'

describe('GovernanceView — approval queue (HITL)', () => {
  // The pre-RC4 gallery: Approvals opened with two sentences saying nearly the same thing
  // (the page's own and the queue's). The queue's is the page's one sentence there.
  it('says what Approvals holds once', () => {
    fakeRouter.reset('/permissions')
    renderWithProviders(<GovernanceView />)
    expect(screen.getAllByText(QUEUE_CAPTION)).toHaveLength(1)
    expect(
      screen.queryByText(
        "Requests waiting for a person's decision, the rules that allow or deny actions, and who can act.",
      ),
    ).toBeNull()
  })
  it('Community omits the break-glass panel, including a stored deep link', () => {
    fakeRouter.reset('/permissions?tab=break-glass')
    renderWithProviders(<GovernanceView />)
    expect(
      screen.queryByRole('tab', { name: /emergency access/i }),
    ).not.toBeInTheDocument()
    expect(screen.getByText(QUEUE_CAPTION)).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
  })
  // Changed by the SC sweep on 09b (Root): the list leads with what will run; the action
  // and the references moved to the review's Details, so they are not in the row.
  it('lists pending approval requests with what will run, requester and escalation cue', async () => {
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval, escalatedApproval],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await waitFor(() => expect(queueRows()).toHaveLength(2))
    const [first, second] = queueRows()
    for (const row of [first, second]) {
      expect(within(itemOf(row)).getAllByText(ROW_REASON)[0]).toBeVisible()
      // The engine's action names stay behind Details, never in the row.
      expect(within(row).queryByText('deploy.release')).toBeNull()
      expect(within(row).queryByText('data.purge')).toBeNull()
    }
    // The row names who asks in words; the audit-actor handle (never an email) is in
    // the open request's Details.
    expect(within(first).getByText('A member')).toBeVisible()
    expect(within(second).getByText('An API token')).toBeVisible()
    const panel = screen.getByRole('complementary', { name: 'Request' })
    const details = within(panel).getByText('user:u-7').closest('details')!
    expect(details).not.toHaveAttribute('open')
    // escalated request carries the warning badge.
    expect(within(itemOf(second)).getByText('Escalated')).toBeInTheDocument()
  })

  it('an approval that expired says so with its stored time, never "—"', async () => {
    // A no-expiry policy: no expires_at; the engine stores expired + decided_at (PEP f0c79f29).
    const { expires_at: _, ...noExpiry } = pendingApproval
    api.listApprovals.mockResolvedValue({
      items: [
        {
          ...noExpiry,
          status: 'expired',
          decided_at: '2026-10-02T03:36:00Z',
        },
      ],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    // The short time fits the column; the whole date and time is its title.
    const cell = await screen.findByText(
      `Expired ${formatShortDateTime('2026-10-02T03:36:00Z')}`,
    )
    expect(cell).toHaveAttribute(
      'title',
      formatDateTime('2026-10-02T03:36:00Z'),
    )
  })

  it('hides Approve/Reject when the role lacks approval:admin', async () => {
    authState.can = (p) => p !== 'governance:approval:admin'
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await waitFor(() => expect(queueRows()).toHaveLength(1))
    expect(screen.queryByRole('button', { name: /^approve once$/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /^deny$/i })).toBeNull()
    // The sweep ("Handle overdue requests") is also admin-only.
    expect(
      screen.queryByRole('button', {
        name: /handle overdue requests/i,
      }),
    ).toBeNull()
  })

  it('hides Approve/Reject on a request the current operator opened (separation of duties)', async () => {
    // The admin is also the requester (user:u-7) — the engine would 403 a self-decision.
    authState.principal = { actor: 'user:u-7', kind: 'user' }
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    await waitFor(() => expect(queueRows()).toHaveLength(1))
    expect(screen.queryByRole('button', { name: /^approve once$/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /^deny$/i })).toBeNull()
    // Cancel (write tier) is still offered to the requester.
    expect(
      screen.getByRole('button', { name: /^cancel$/i }),
    ).toBeInTheDocument()
  })

  it('approve flow: Approve once → api.decide(approve) → success toast', async () => {
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    api.decide.mockResolvedValue({ ...pendingApproval, approve_count: 1 })
    renderWithProviders(<GovernanceView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /^approve once$/i }),
    )

    await waitFor(() => expect(api.decide).toHaveBeenCalledTimes(1))
    expect(api.decide).toHaveBeenCalledWith(
      'a1',
      { decision: 'approve' },
      expect.objectContaining({ tenant: 't1' }),
    )
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
  })

  it('deny flow: Deny → dialog with the note → api.decide(reject, note)', async () => {
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    api.decide.mockResolvedValue({ ...pendingApproval, status: 'rejected' })
    renderWithProviders(<GovernanceView />)

    await userEvent.click(
      await screen.findByRole('button', { name: /^deny$/i }),
    )
    // A denial is confirmed and can carry a note.
    const dialog = await screen.findByRole('dialog')
    await userEvent.type(within(dialog).getByLabelText(/^note$/i), 'not now')
    await userEvent.click(
      within(dialog).getByRole('button', { name: /^deny$/i }),
    )

    await waitFor(() => expect(api.decide).toHaveBeenCalledTimes(1))
    expect(api.decide).toHaveBeenCalledWith(
      'a1',
      {
        decision: 'reject',
        note: 'not now',
      },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('runs the admin sweep through a confirm dialog', async () => {
    api.listApprovals.mockResolvedValue({ items: [], has_more: false })
    api.sweepApprovals.mockResolvedValue({
      scanned: 3,
      escalated: 1,
      expired: 1,
      more: false,
    })
    renderWithProviders(<GovernanceView />)
    await userEvent.click(
      await screen.findByRole('button', {
        name: /handle overdue requests/i,
      }),
    )
    const dialog = await screen.findByRole('dialog')
    await userEvent.click(
      within(dialog).getByRole('button', {
        name: /expire and escalate overdue requests/i,
      }),
    )
    await waitFor(() => expect(api.sweepApprovals).toHaveBeenCalledTimes(1))
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
  })
})

// SC 59 item 1: an expired request answered 409 and the dialog stayed open with Approve.
describe('Approve after the request is no longer pending', () => {
  it('closes, says so in the engine words, and reads the queue again', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    api.decide.mockRejectedValue(
      new ApiError(409, 'conflict', 'approval is not pending (expired)'),
    )
    renderWithProviders(<GovernanceView />)
    const approve = await screen.findByRole('button', {
      name: /^approve once$/i,
    })
    const reads = api.listApprovals.mock.calls.length
    await user.click(approve)
    await waitFor(() => expect(toast.warning).toHaveBeenCalled())
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(toast.warning).toHaveBeenCalledWith(
      'This request is no longer waiting for a decision.',
      { description: 'approval is not pending (expired)' },
    )
    await waitFor(() =>
      expect(api.listApprovals.mock.calls.length).toBeGreaterThan(reads),
    )
  })
})

describe('NewRequestDialog — durations in human units', () => {
  it('sends the 4-hour expiry chosen from the menu, in seconds', async () => {
    api.createApproval.mockResolvedValue({ id: 'a1' })
    renderWithProviders(<NewRequestDialog open onOpenChange={() => {}} />)
    await userEvent.type(screen.getByLabelText(/^action/i), 'deploy.prod')
    await userEvent.click(screen.getByRole('combobox', { name: 'Expires in' }))
    await userEvent.click(screen.getByRole('option', { name: '4 hours' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'Submit request' }),
    )
    await waitFor(() =>
      expect(api.createApproval).toHaveBeenCalledWith(
        expect.objectContaining({
          action: 'deploy.prod',
          expires_in_seconds: 14400,
        }),
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })
})

describe('PolicyEditorDialog — typed spec, no secret value, audited', () => {
  it('shows the audit notice and offers NO secret-value input; gates on a name', async () => {
    renderWithProviders(<PolicyEditorDialog open onOpenChange={() => {}} />)
    expect(screen.getByText(/tamper-evident audit ledger/i)).toBeInTheDocument()
    // No secret-value field exists anywhere in the governance editor.
    expect(screen.queryByLabelText(/secret value/i)).toBeNull()

    const create = screen.getByRole('button', { name: /create policy/i })
    expect(create).toBeDisabled()
    await userEvent.type(screen.getByLabelText(/^name/i), 'no-prod-delete')
    // ABAC (default) additionally requires at least one deny rule, so a name alone
    // is not enough — adding a rule (deny is implicit, never a user input) enables it.
    expect(create).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: /add rule/i }))
    await userEvent.type(
      screen.getByLabelText(/^permission$/i),
      'governance:policy:admin',
    )
    expect(create).toBeEnabled()
    // "Deny" is shown as implicit and there is no editable deny control.
    expect(screen.getByText(/deny \(implicit\)/i)).toBeInTheDocument()
  })

  it('creates an approval policy (submit → api.createPolicy → success toast → close)', async () => {
    api.createPolicy.mockResolvedValue({
      id: 'p1',
      name: 'two-eyes',
      kind: 'approval',
      enabled: true,
      spec: { required_approvals: 2 },
    } satisfies PolicyDTO)
    const onOpenChange = vi.fn()
    renderWithProviders(<PolicyEditorDialog open onOpenChange={onOpenChange} />)

    await userEvent.type(screen.getByLabelText(/^name/i), 'two-eyes')
    // Switch the kind to approval so the threshold form renders (default is abac,
    // which would need at least one deny rule).
    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(
      await screen.findByRole('option', { name: /approval/i }),
    )

    await userEvent.click(
      screen.getByRole('button', { name: /create policy/i }),
    )
    await waitFor(() => expect(api.createPolicy).toHaveBeenCalledTimes(1))
    expect(api.createPolicy.mock.calls[0][0]).toMatchObject({
      name: 'two-eyes',
      kind: 'approval',
    })
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(onOpenChange).toHaveBeenCalledWith(false)
  })

  // An enabled rule applies from its save: the form first says what it would match.
  it('tests a deny rule before it is saved, and saves nothing', async () => {
    const catalog = vi.spyOn(consoleApi, 'rbacCatalog').mockResolvedValue({
      permissions: ['governance:policy:admin', 'governance:policy:read'],
    } as never)
    renderWithProviders(<PolicyEditorDialog open onOpenChange={() => {}} />)
    await userEvent.type(screen.getByLabelText(/^name/i), 'no-rule-changes')
    await userEvent.click(screen.getByRole('button', { name: /add rule/i }))
    await userEvent.type(
      screen.getByLabelText(/^permission$/i),
      'governance:policy:admin',
    )
    expect(catalog).not.toHaveBeenCalled()
    await userEvent.click(
      screen.getByRole('button', { name: 'Test this rule' }),
    )
    const result = await screen.findByRole('region', {
      name: 'What this rule would do',
    })
    expect(
      await within(result).findByText(/takes 1 permission from everyone/),
    ).toBeInTheDocument()
    expect(
      within(result).getByText(/takes away the permission to change rules/),
    ).toBeInTheDocument()
    expect(api.createPolicy).not.toHaveBeenCalled()
    catalog.mockRestore()
  })

  it('tests an approval rule on the requests this server already has', async () => {
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval, { ...escalatedApproval }],
      has_more: false,
    })
    renderWithProviders(<PolicyEditorDialog open onOpenChange={() => {}} />)
    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(
      await screen.findByRole('option', { name: /approval/i }),
    )
    await userEvent.type(screen.getByLabelText(/^name/i), 'releases')
    await userEvent.type(
      screen.getByLabelText(/^match action/i),
      'deploy.release',
    )
    await userEvent.click(
      screen.getByRole('button', { name: 'Test this rule' }),
    )
    expect(
      await screen.findByText(/It matches 1 of the 2 requests read/),
    ).toBeInTheDocument()
    expect(api.createPolicy).not.toHaveBeenCalled()
  })

  // AR on 09b: a name-only save dropped min_aal, so a conditional deny became
  // unconditional. The body on the wire must be the stored policy with the new name.
  async function renameAndSave(policy: PolicyDTO) {
    api.updatePolicy.mockResolvedValue({ ...policy, name: 'renamed' })
    renderWithProviders(
      <PolicyEditorDialog open onOpenChange={() => {}} policy={policy} />,
    )
    const name = screen.getByLabelText(/^name/i)
    await userEvent.clear(name)
    await userEvent.type(name, 'renamed')
    await userEvent.click(screen.getByRole('button', { name: /save changes/i }))
    await waitFor(() => expect(api.updatePolicy).toHaveBeenCalledTimes(1))
    const [id, body] = api.updatePolicy.mock.calls[0]
    expect(id).toBe(policy.id)
    return JSON.parse(JSON.stringify(body))
  }

  it('a rename sends the stored abac rule unchanged, min_aal included', async () => {
    const policy: PolicyDTO = {
      id: 'p1',
      name: 'sign-in guard',
      kind: 'abac',
      enabled: true,
      spec: {
        rules: [
          { deny: true, min_aal: 1, permission: 'governance:identity:read' },
          { deny: true, min_aal: 3, principal_kind: 'user', verb: 'admin' },
        ],
      },
    }
    expect(await renameAndSave(policy)).toStrictEqual({
      name: 'renamed',
      kind: 'abac',
      enabled: true,
      spec: policy.spec,
    })
  })

  it('shows the stored minimum sign-in of each rule', () => {
    renderWithProviders(
      <PolicyEditorDialog
        open
        onOpenChange={() => {}}
        policy={{
          id: 'p1',
          name: 'sign-in guard',
          kind: 'abac',
          enabled: true,
          spec: { rules: [{ deny: true, min_aal: 2, verb: 'write' }] },
        }}
      />,
    )
    expect(
      screen.getByRole('combobox', { name: /minimum sign-in/i }),
    ).toHaveTextContent('AAL2 (multi-factor)')
  })

  it('a rename sends the stored approval spec unchanged, risk_tier included', async () => {
    const policy: PolicyDTO = {
      id: 'p2',
      name: 'two-eyes',
      kind: 'approval',
      enabled: false,
      spec: {
        match: { action: 'deploy.release', subject_kind: 'deployment' },
        required_approvals: 3,
        expires_in_seconds: 3600,
        escalate_in_seconds: 600,
        risk_tier: 'critical',
      },
    }
    expect(await renameAndSave(policy)).toStrictEqual({
      name: 'renamed',
      kind: 'approval',
      enabled: false,
      spec: policy.spec,
    })
  })

  it('a rename does not invent an approval count the engine left out', async () => {
    // A critical tier with no count: sending 1 would be refused (critical needs 2).
    const policy: PolicyDTO = {
      id: 'p3',
      name: 'critical default',
      kind: 'approval',
      enabled: true,
      spec: { match: {}, risk_tier: 'critical' },
    }
    expect(await renameAndSave(policy)).toStrictEqual({
      name: 'renamed',
      kind: 'approval',
      enabled: true,
      spec: policy.spec,
    })
  })

  it('a rule can require a minimum sign-in, alone or with other conditions', async () => {
    api.createPolicy.mockResolvedValue({
      id: 'p4',
      name: 'step-up',
      kind: 'abac',
      enabled: true,
      spec: { rules: [{ deny: true, min_aal: 3 }] },
    } satisfies PolicyDTO)
    renderWithProviders(<PolicyEditorDialog open onOpenChange={() => {}} />)
    await userEvent.type(screen.getByLabelText(/^name/i), 'step-up')
    await userEvent.click(screen.getByRole('button', { name: /add rule/i }))
    const create = screen.getByRole('button', { name: /create policy/i })
    expect(create).toBeDisabled()
    await userEvent.click(
      screen.getByRole('combobox', { name: /minimum sign-in/i }),
    )
    await userEvent.click(
      await screen.findByRole('option', { name: 'AAL3 (phishing-resistant)' }),
    )
    expect(create).toBeEnabled()
    await userEvent.click(create)
    await waitFor(() => expect(api.createPolicy).toHaveBeenCalledTimes(1))
    expect(
      JSON.parse(JSON.stringify(api.createPolicy.mock.calls[0][0])).spec,
    ).toStrictEqual({ rules: [{ deny: true, min_aal: 3 }] })
  })

  // The form has no risk-tier field, but it keeps the tier of a stored policy and asks
  // for an approval count. Saving a tier or a count other than the action's default is
  // how Community refuses from this form (501 business_required). The dialog says why,
  // in the one edition line, calm, naming the edition whole; the line stays.
  it('names the edition in the dialog when the server refuses a tier or an approval count', async () => {
    const limit =
      "Changing an action's risk tier or approval count is part of Olivares AI Business."
    api.updatePolicy.mockRejectedValue(
      new ApiError(
        501,
        'business_required',
        'Approval policies that change the risk tier or the approval count require Olivares AI Business.',
      ),
    )
    const policy: PolicyDTO = {
      id: 'p9',
      name: 'legacy downgrade',
      kind: 'approval',
      enabled: true,
      spec: { risk_tier: 'high', match: { action: 'deploy.apply' } },
    }
    renderWithProviders(
      <PolicyEditorDialog open onOpenChange={() => {}} policy={policy} />,
    )
    expect(screen.queryByText(limit, { exact: false })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: /save changes/i }))
    const line = await screen.findByText(limit, { exact: false })
    expect(line.closest('[role="status"]')).toHaveTextContent(
      'What is already stored stays readable and exportable.',
    )
    expect(screen.queryByRole('alert')).toBeNull()
    expect(document.body).not.toHaveTextContent(/business_required|\b501\b/)
    expect(toast.error).not.toHaveBeenCalled()
    // A later save that works clears the line.
    api.updatePolicy.mockResolvedValue(policy)
    await userEvent.click(screen.getByRole('button', { name: /save changes/i }))
    await waitFor(() => expect(toast.success).toHaveBeenCalled())
    expect(screen.queryByText(limit, { exact: false })).toBeNull()
  })

  it('keeps the generic error toast for any other refusal', async () => {
    api.updatePolicy.mockRejectedValue(
      new ApiError(500, 'internal', 'store unavailable'),
    )
    renderWithProviders(
      <PolicyEditorDialog
        open
        onOpenChange={() => {}}
        policy={{
          id: 'p10',
          name: 'two-eyes',
          kind: 'approval',
          enabled: true,
          spec: { required_approvals: 2 },
        }}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: /save changes/i }))
    await waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('approval counts must be whole numbers in range, or nothing is sent', async () => {
    api.createPolicy.mockResolvedValue({
      id: 'p5',
      name: 'two-eyes',
      kind: 'approval',
      enabled: true,
      spec: { match: {}, required_approvals: 2 },
    } satisfies PolicyDTO)
    renderWithProviders(<PolicyEditorDialog open onOpenChange={() => {}} />)
    await userEvent.type(screen.getByLabelText(/^name/i), 'two-eyes')
    await userEvent.click(screen.getByRole('combobox'))
    await userEvent.click(
      await screen.findByRole('option', { name: /approval/i }),
    )
    const create = screen.getByRole('button', { name: /create policy/i })
    const required = screen.getByLabelText(/^required approvals/i)
    // The three values AR saw sent on 09b.
    for (const bad of ['-1', '65', '1.5']) {
      await userEvent.clear(required)
      await userEvent.type(required, bad)
      expect(required).toHaveAccessibleDescription(
        /enter a whole number from 0 to 64/i,
      )
      expect(create).toBeDisabled()
    }
    await userEvent.clear(required)
    await userEvent.type(required, '2')
    expect(screen.queryByRole('alert')).toBeNull()
    await userEvent.click(create)
    await waitFor(() => expect(api.createPolicy).toHaveBeenCalledTimes(1))
    expect(
      JSON.parse(JSON.stringify(api.createPolicy.mock.calls[0][0])).spec,
    ).toStrictEqual({ match: {}, required_approvals: 2 })
  })
})

describe('IdentitiesView — roster, bindings RBAC + shared cue', () => {
  it('flags an identity shared across multiple agents and gates unbind on identity:admin', async () => {
    const shared: BindingDTO = {
      agent_id: 'ag-1',
      agent_name: 'planner',
      identity_id: 'id-1',
      identity_ref: 'entity:svc',
      shared: true,
      agent_count: 3,
    }
    authState.can = (p) => p !== 'governance:identity:admin'
    api.listBindings.mockResolvedValue({ items: [shared], has_more: false })
    renderWithProviders(<IdentitiesView />)

    // Move to the bindings sub-tab.
    await userEvent.click(screen.getByRole('tab', { name: /agent bindings/i }))
    expect(await screen.findByText('entity:svc')).toBeInTheDocument()
    // The shared-attribution warning is present.
    expect(screen.getByText(/shared/i)).toBeInTheDocument()
    // Unbind is hidden without identity:admin.
    expect(screen.queryByRole('button', { name: /unbind/i })).toBeNull()
  })
})

// One roster of identities (CONCEPT §1.3: the identity inventory is Security's): the
// Identities tab lists them through the identity inventory, with its principal and kind
// filters and each identity's detail, which reads the roster once. Its cursor pages and the
// account state nobody reported are that roster's own tests (features/identity).
describe('IdentitiesView — the identity inventory and the cursor pages of groups', () => {
  it('lists the identities through the identity inventory, the one roster', async () => {
    renderWithProviders(<IdentitiesView />)
    expect(
      await screen.findByText(
        'The identity inventory, with its filters and detail',
      ),
    ).toBeInTheDocument()
    expect(api.listIdentities).not.toHaveBeenCalled()
  })

  it('walks the groups cursor instead of presenting the first page as every group', async () => {
    api.listGroups.mockImplementation(async (params?: { cursor?: string }) =>
      params?.cursor === 'group-page-2'
        ? {
            items: [{ ref: 'grp_second', kind: 'group', source: 'dir' }],
            has_more: false,
          }
        : {
            items: [{ ref: 'grp_first', kind: 'group', source: 'dir' }],
            cursor: 'group-page-2',
            has_more: true,
          },
    )
    renderWithProviders(<IdentitiesView />)
    await userEvent.click(screen.getByRole('tab', { name: 'Groups' }))

    expect((await screen.findAllByText('grp_first')).length).toBeGreaterThan(0)
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }))
    expect((await screen.findAllByText('grp_second')).length).toBeGreaterThan(0)
    expect(api.listGroups).toHaveBeenLastCalledWith(
      expect.objectContaining({ cursor: 'group-page-2' }),
    )
  })
})

describe('GroupMembersSheet — bounded transitive walk', () => {
  it('distinguishes an unknown group from an existing empty group', async () => {
    api.listGroupMembers.mockResolvedValue({
      items: [],
      has_more: false,
      not_found: true,
    })
    renderWithProviders(
      <GroupMembersSheet open onOpenChange={() => {}} groupRef="grp:typo" />,
    )
    expect(
      await screen.findByText('This group does not exist.'),
    ).toBeInTheDocument()
    expect(screen.queryByText('No members')).toBeNull()
  })

  it('says so when the walk was cut at the depth bound', async () => {
    api.listGroupMembers.mockResolvedValue({
      items: [{ member_ref: 'user:near', member_kind: 'identity' }],
      has_more: false,
      truncated: true,
    })
    renderWithProviders(
      <GroupMembersSheet open onOpenChange={() => {}} groupRef="grp:0" />,
    )

    expect(await screen.findByText('user:near')).toBeInTheDocument()
    expect(screen.getByText(/deeper than the walk limit/i)).toBeInTheDocument()
  })

  it('shows no cut note for a complete walk', async () => {
    api.listGroupMembers.mockResolvedValue({
      items: [{ member_ref: 'user:near', member_kind: 'identity' }],
      has_more: false,
    })
    renderWithProviders(
      <GroupMembersSheet open onOpenChange={() => {}} groupRef="grp:0" />,
    )

    expect(await screen.findByText('user:near')).toBeInTheDocument()
    expect(screen.queryByText(/deeper than the walk limit/i)).toBeNull()
  })
})

describe('GovernanceView — one job per page (row 2)', () => {
  afterEach(() => {
    fakeRouter.reset('/')
    authState.can = () => true
  })

  it('sends an old section link to the page that holds it now', async () => {
    for (const [tab, to] of [
      ['identities', '/identities'],
      ['agent-risk', '/agent-risk'],
      ['vaults', '/vault'],
    ] as const) {
      fakeRouter.reset(`/permissions?tab=${tab}`)
      const view = renderWithProviders(<GovernanceView />)
      await waitFor(() => expect(fakeRouter.url()).toBe(to))
      view.unmount()
    }
  })

  it('the Permissions page holds its policies and no other section', () => {
    fakeRouter.reset('/permissions?tab=policies')
    renderWithProviders(<GovernanceView />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Permissions' }),
    ).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
    for (const name of ['Identities', 'Agent risk', 'Shared vaults'])
      expect(screen.queryByRole('tab', { name })).toBeNull()
    expect(
      screen.getByText(
        'An enabled policy applies as soon as it is saved. Deny rules only take access away; approval thresholds apply to new matching requests.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByText(/inert|not proof of runtime/i)).toBeNull()
  })

  it('names the page it is on, and the queue is the page when the link names nothing', () => {
    fakeRouter.reset('/permissions')
    renderWithProviders(<GovernanceView />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Approvals' }),
    ).toBeInTheDocument()
    expect(screen.getByText(QUEUE_CAPTION)).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
  })

  it('never opens the queue by link for a principal who may not read it', () => {
    authState.can = (p: string) => p !== 'governance:approval:read'
    fakeRouter.reset('/permissions?tab=approvals')
    renderWithProviders(<GovernanceView />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Permissions' }),
    ).toBeInTheDocument()
    expect(screen.queryByText(QUEUE_CAPTION)).toBeNull()
  })

  it('gives Identities and Agent risk pages of their own', async () => {
    const first = renderWithProviders(<IdentitiesPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Identities' }),
    ).toBeInTheDocument()
    expect(
      await screen.findByRole('tab', { name: /agent bindings/i }),
    ).toBeInTheDocument()
    first.unmount()
    renderWithProviders(<AgentRiskPage />)
    expect(
      screen.getByRole('heading', { level: 1, name: 'Agent risk' }),
    ).toBeInTheDocument()
  })
})

// Root, 09b capture review: Approve used the destructive red. Red is for Deny.
describe('the decision styles', () => {
  it('Approve once is the one orange action; Deny stays red', async () => {
    const user = userEvent.setup()
    api.listApprovals.mockResolvedValue({
      items: [pendingApproval],
      has_more: false,
    })
    renderWithProviders(<GovernanceView />)
    const approve = await screen.findByRole('button', {
      name: /^approve once$/i,
    })
    expect(approve.className).toMatch(/bg-accent/)
    expect(approve.className).not.toMatch(/danger/)
    // While a request waits for this person, New request is not a second orange.
    expect(
      screen.getByRole('button', { name: /^new request$/i }).className,
    ).not.toMatch(/bg-accent/)
    await user.click(screen.getByRole('button', { name: /^deny$/i }))
    const dialog = await screen.findByRole('dialog')
    expect(
      within(dialog).getByRole('button', { name: /^deny$/i }).className,
    ).toMatch(/danger/)
  })
})

// V3: no header primary. With no request waiting for this person, New request is
// still a secondary control, not the page's orange.
describe('the Approvals header', () => {
  it('has no primary: New request is secondary when nothing waits for this person', async () => {
    api.listApprovals.mockResolvedValue({ items: [], has_more: false })
    // The console's page-action hosts, so the header is the one the shell draws.
    renderIntel(<GovernanceView />)
    const add = await screen.findByRole('button', { name: /^new request$/i })
    expect(add.className).not.toMatch(/bg-accent/)
    // Nothing is the page's primary: its slot in the header is empty, and New request is
    // among the secondary actions ('s review follow-up).
    const primary = document.querySelector<HTMLElement>(
      '[data-slot="page-primary-slot"]',
    )
    expect(primary).not.toBeNull()
    expect(within(primary!).queryAllByRole('button')).toHaveLength(0)
    expect(within(primary!).queryAllByRole('link')).toHaveLength(0)
    expect(primary!.textContent).toBe('')
    expect(add.closest('[data-slot="page-secondary-slot"]')).not.toBeNull()
  })
})

// CONCEPT §4.16: Permissions lists the engine's roles, each with the line the
// product's documentation gives it, how many people hold it and whether it is
// built in or the organization's own.
describe('Permissions: the roles table', () => {
  const member = (user_id: string, role: string) =>
    ({ user_id, email: `${user_id}@example.test`, role }) as never
  const spies: { mockRestore: () => void }[] = []
  /** The text of each cell of a row. */
  const cellsOf = (row: HTMLElement) =>
    within(row)
      .queryAllByRole('gridcell')
      .map((cell) => cell.textContent)
  /** Each data row of the Roles table (after its header row), as its cells. */
  const roleRows = (grid: HTMLElement) =>
    within(grid).getAllByRole('row').slice(1).map(cellsOf)
  const BUILT_IN = [
    ['Viewer', 'Read operational data', '1', 'Built-in'],
    [
      expect.stringMatching(/^Member.*Olivares AI Business/),
      'Start sessions and work with the files of the folders given to them',
      '0',
      'Built-in',
    ],
    ['Developer', 'The above, plus write operational data', '0', 'Built-in'],
    [
      'Admin',
      'The above, plus tenant IAM (users, memberships, tokens, settings), the audit trail, rules, security findings and spend',
      '2',
      'Built-in',
    ],
    ['Owner', 'All permissions within the tenant', '1', 'Built-in'],
  ]

  beforeEach(() => {
    fakeRouter.reset('/permissions?tab=policies')
    spies.push(
      vi.spyOn(consoleApi, 'rbacCatalog').mockResolvedValue({
        builtin_roles: ['viewer', 'member', 'editor', 'admin', 'owner'],
      } as never),
      vi.spyOn(consoleApi, 'listMembers').mockResolvedValue({
        items: [
          member('u1', 'owner'),
          member('u2', 'admin'),
          member('u3', 'admin'),
          member('u4', 'viewer'),
        ],
        has_more: false,
      }),
      vi.spyOn(consoleApi, 'listRoles').mockResolvedValue({
        items: [
          {
            name: 'billing-reviewer',
            display_name: 'Billing reviewer',
            base_role: 'viewer',
            permissions: [],
          },
        ],
        has_more: false,
      }),
    )
  })
  afterEach(() => {
    for (const spy of spies.splice(0)) spy.mockRestore()
  })

  it('lists the engine roles with their documented line, how many hold each, and the type', async () => {
    renderWithProviders(<GovernanceView />)
    const grid = await screen.findByRole('grid', { name: 'Roles' })
    await within(grid).findByText('Billing reviewer')
    expect(roleRows(grid)).toEqual([
      ...BUILT_IN,
      ['Billing reviewer', 'Starts from Viewer', '—', 'Custom'],
    ])
  })

  it('names no edition beside Member on a server that gives the role', async () => {
    build.roles = ['viewer', 'member', 'editor', 'admin', 'owner']
    renderWithProviders(<GovernanceView />)
    const grid = await screen.findByRole('grid', { name: 'Roles' })
    await within(grid).findByText('Billing reviewer')
    expect(within(grid).getByText('Member')).toBeVisible()
    expect(within(grid).queryByText('Olivares AI Business')).toBeNull()
  })

  it('counts people only for a person who may read them', async () => {
    authState.can = (p: string) => p !== 'user:read'
    renderWithProviders(<GovernanceView />)
    const grid = await screen.findByRole('grid', { name: 'Roles' })
    await within(grid).findByText('Billing reviewer')
    expect(
      within(grid).queryByRole('columnheader', { name: 'People' }),
    ).toBeNull()
    expect(consoleApi.listMembers).not.toHaveBeenCalled()
  })

  it('shows no roles to a person who may not read them', () => {
    authState.can = (p: string) => p !== 'governance:rbac:read'
    renderWithProviders(<GovernanceView />)
    expect(screen.queryByRole('region', { name: 'Roles' })).toBeNull()
    expect(consoleApi.rbacCatalog).not.toHaveBeenCalled()
    expect(consoleApi.listRoles).not.toHaveBeenCalled()
  })

  it('lists the built-in roles where the edition has no custom roles, without an error', async () => {
    vi.mocked(consoleApi.listRoles).mockRejectedValue(
      new ApiError(501, 'business_required', 'Custom roles are Business.'),
    )
    renderWithProviders(<GovernanceView />)
    const roles = screen.getByRole('region', { name: 'Roles' })
    const grid = await within(roles).findByRole('grid', { name: 'Roles' })
    await within(grid).findByText('Owner')
    expect(roleRows(grid)).toEqual(BUILT_IN)
    expect(within(roles).queryByRole('button', { name: /retry/i })).toBeNull()
  })

  it('keeps the roles when the people read fails, and says so with Retry', async () => {
    vi.mocked(consoleApi.listMembers).mockRejectedValue(
      new ApiError(500, 'internal', 'members unavailable'),
    )
    renderWithProviders(<GovernanceView />)
    const roles = screen.getByRole('region', { name: 'Roles' })
    expect(
      await within(roles).findByRole('button', { name: /retry/i }),
    ).toBeInTheDocument()
    const grid = within(roles).getByRole('grid', { name: 'Roles' })
    expect(roleRows(grid).map((cells) => cells.slice(0, 3))).toEqual([
      ['Viewer', 'Read operational data', '—'],
      [
        expect.stringMatching(/^Member.*Olivares AI Business/),
        'Start sessions and work with the files of the folders given to them',
        '—',
      ],
      ['Developer', 'The above, plus write operational data', '—'],
      [
        'Admin',
        'The above, plus tenant IAM (users, memberships, tokens, settings), the audit trail, rules, security findings and spend',
        '—',
      ],
      ['Owner', 'All permissions within the tenant', '—'],
      ['Billing reviewer', 'Starts from Viewer', '—'],
    ])
  })

  it('keeps the built-in roles when the custom roles read fails, and says so with Retry', async () => {
    vi.mocked(consoleApi.listRoles).mockRejectedValue(
      new ApiError(500, 'internal', 'roles unavailable'),
    )
    renderWithProviders(<GovernanceView />)
    const roles = screen.getByRole('region', { name: 'Roles' })
    expect(
      await within(roles).findByRole('button', { name: /retry/i }),
    ).toBeInTheDocument()
    expect(
      roleRows(within(roles).getByRole('grid', { name: 'Roles' })),
    ).toEqual(BUILT_IN)
  })

  it('says the roles read failed, with Retry, and lists no role it did not read', async () => {
    vi.mocked(consoleApi.rbacCatalog).mockRejectedValue(
      new ApiError(500, 'internal', 'catalog unavailable'),
    )
    renderWithProviders(<GovernanceView />)
    const roles = screen.getByRole('region', { name: 'Roles' })
    expect(
      await within(roles).findByRole('button', { name: /retry/i }),
    ).toBeInTheDocument()
    // The table keeps only its header row while it shows the error.
    expect(roleRows(within(roles).getByRole('grid'))).toEqual([])
  })
})

// Roles are written with scoped grants, custom roles and permission sets, beside model
// governance and access review: People's Roles section. A place is one page (CONCEPT §1.1,
// §4.16), so an organization admin finds it on Permissions, after the rules, at the anchor
// its old link (`/identity?tab=roles`) lands on; a delegated administrator keeps it under
// Administration.
describe('Permissions: roles and delegation', () => {
  beforeEach(() => fakeRouter.reset('/permissions?tab=policies'))

  it('holds them for an organization admin, after the rules', () => {
    renderWithProviders(<GovernanceView />)
    const delegation = document.getElementById('delegation')
    expect(delegation).toHaveTextContent('Scoped grants and custom roles')
    const rules = screen.getByRole('heading', { name: 'Rules' })
    expect(
      rules.compareDocumentPosition(delegation!) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('holds nothing of the kind for anyone else', () => {
    authState.can = (p: string) => p !== 'tenant:admin'
    renderWithProviders(<GovernanceView />)
    expect(screen.queryByText('Scoped grants and custom roles')).toBeNull()
    expect(document.getElementById('delegation')).toBeNull()
  })
})

// The organization's rules are a boxed list: each row names the rule, its kind,
// whether it applies and how many conditions it holds. New rule is the page's
// one primary action.
describe('Permissions: the rules list', () => {
  const deny: PolicyDTO = {
    id: 'p-deny',
    name: 'No secrets outside work hours',
    kind: 'abac',
    enabled: true,
    spec: { rules: [{}, {}] } as never,
  }
  const threshold: PolicyDTO = {
    id: 'p-two',
    name: 'Two people for deploys',
    kind: 'approval',
    enabled: false,
    spec: {} as never,
  }

  beforeEach(() => {
    fakeRouter.reset('/permissions?tab=policies')
    api.listPolicies.mockResolvedValue({
      items: [deny, threshold],
      has_more: false,
    })
  })

  it('lists each rule with its kind, state and size; New rule is the primary', async () => {
    renderWithProviders(<GovernanceView />)
    const list = await screen.findByRole('list', { name: 'Rules' })
    const rows = within(list).getAllByRole('listitem')
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent('No secrets outside work hours')
    expect(rows[0]).toHaveTextContent('ABAC')
    expect(rows[0]).toHaveTextContent('Enabled')
    expect(rows[0]).toHaveTextContent('2 rules')
    expect(rows[1]).toHaveTextContent('Two people for deploys')
    expect(rows[1]).toHaveTextContent('Approval')
    expect(rows[1]).toHaveTextContent('Disabled')
    const primary = screen.getByRole('button', { name: 'New rule' })
    expect(primary.className).toMatch(/bg-accent/)
    expect(screen.queryByRole('button', { name: 'New policy' })).toBeNull()
  })

  it('draws the rules with the shared boxed list and its rows', async () => {
    renderWithProviders(<GovernanceView />)
    const list = await screen.findByRole('list', { name: 'Rules' })
    expect(list).toHaveAttribute('data-slot', 'boxed-list')
    for (const row of within(list).getAllByRole('listitem')) {
      expect(row).toHaveAttribute('data-slot', 'boxed-list-row')
    }
  })

  it('opens a rule in the editor from its row', async () => {
    const user = userEvent.setup()
    renderWithProviders(<GovernanceView />)
    const list = await screen.findByRole('list', { name: 'Rules' })
    await user.click(
      within(list).getByRole('button', {
        name: /No secrets outside work hours/,
      }),
    )
    expect(await screen.findByRole('dialog')).toBeInTheDocument()
  })

  it('a person who may not change rules reads them without New rule', async () => {
    authState.can = (p: string) => p !== 'governance:policy:admin'
    renderWithProviders(<GovernanceView />)
    const list = await screen.findByRole('list', { name: 'Rules' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(2)
    expect(within(list).queryAllByRole('button')).toHaveLength(0)
    expect(screen.queryByRole('button', { name: 'New rule' })).toBeNull()
  })
})

// A destructive governance write confirmed offline and resumed after a
// tenant switch acts in the tenant that confirmed it. In TanStack Query v5 the re-render hands
// the waiting mutation the newest options, so a tenant read from the render would be the new
// one; each write carries the tenant of the click in its variables.
describe('a governance write paused across a tenant switch', () => {
  const switchTenant = () => {
    authState.activeTenant = 't2'
  }
  afterEach(() => {
    authState.activeTenant = 't1'
  })

  it('unbinds the agent in the tenant that confirmed it', async () => {
    api.listBindings.mockResolvedValue({
      items: [
        {
          agent_id: 'ag-1',
          agent_name: 'planner',
          identity_id: 'id-1',
          identity_ref: 'entity:svc',
          shared: false,
          agent_count: 1,
        },
      ],
      has_more: false,
    })
    api.unbindAgentIdentity.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const view = renderKept(() => <IdentitiesView />)
    await user.click(screen.getByRole('tab', { name: /agent bindings/i }))
    await user.click(await screen.findByRole('button', { name: /^unbind$/i }))
    const dialog = await screen.findByRole('dialog')
    await pauseAcrossSwitch(
      () =>
        user.click(within(dialog).getByRole('button', { name: /^unbind$/i })),
      switchTenant,
      view.rerenderKept,
      api.unbindAgentIdentity,
    )
    await waitFor(() =>
      expect(api.unbindAgentIdentity).toHaveBeenCalledWith(
        'ag-1',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('deletes the policy in the tenant that confirmed it', async () => {
    api.listPolicies.mockResolvedValue({
      items: [{ id: 'p1', name: 'two-eyes', kind: 'approval', enabled: true }],
      has_more: false,
    })
    api.deletePolicy.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const view = renderKept(() => <PoliciesView />)
    await user.click(
      await screen.findByRole('button', { name: 'Delete permanently' }),
    )
    const dialog = await screen.findByRole('dialog')
    await pauseAcrossSwitch(
      () =>
        user.click(
          within(dialog).getByRole('button', { name: 'Delete permanently' }),
        ),
      switchTenant,
      view.rerenderKept,
      api.deletePolicy,
    )
    await waitFor(() =>
      expect(api.deletePolicy).toHaveBeenCalledWith(
        'p1',
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  // The dialog on its own: in the view it is drawn only while the request's detail is on
  // screen, and the switch re-reads that detail under the new tenant, so the dialog (and the
  // owner of its paused denial) is replaced and the denial is dropped, never sent. What the
  // dialog itself must do, while it stays, is send the tenant of the click.
  it('records the denial in the tenant that confirmed it', async () => {
    api.decide.mockResolvedValue({ ...pendingApproval, status: 'rejected' })
    const user = userEvent.setup()
    const view = renderKept(() => (
      <DenyDialog open onOpenChange={() => {}} approval={pendingApproval} />
    ))
    const dialog = await screen.findByRole('dialog')
    await pauseAcrossSwitch(
      () => user.click(within(dialog).getByRole('button', { name: /^deny$/i })),
      switchTenant,
      view.rerenderKept,
      api.decide,
    )
    await waitFor(() =>
      expect(api.decide).toHaveBeenCalledWith(
        'a1',
        { decision: 'reject' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })
})
