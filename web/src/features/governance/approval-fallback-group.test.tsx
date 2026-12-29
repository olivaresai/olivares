// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// An approval nobody decides in time is sent to a directory group: the policy names it, the
// request says which group was asked, and a person of the group whose role is `member`, who
// holds no approval permission, opens the page the notification links and decides there.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import userEvent from '@testing-library/user-event'
import { renderHook, waitFor, within } from '@testing-library/react'
import type { ReactNode } from 'react'
import { QueryClientProvider } from '@tanstack/react-query'
import { AuthContext } from '@/lib/auth/context'
import {
  createTestQueryClient,
  mockAuth,
  renderWithProviders,
  screen,
  testUserPrincipal,
  withTestLicense,
} from '@/test/intel'
import type { ApprovalDTO, PolicyDTO } from './types'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  PANEL_EXTENSIONS: {},
}))

const directory = vi.hoisted(() => ({ canChoose: true }))
vi.mock('@/features/shared/use-stored-agent-groups', () => ({
  useStoredAgentGroups: () => undefined,
  useProvisionedGroups: () => ({
    rows: directory.canChoose
      ? [
          { id: 'g-fin', display_name: 'Finance', mapped_role: '' },
          { id: 'g-sec', display_name: 'Security', mapped_role: '' },
        ]
      : [],
    canRead: directory.canChoose,
    canChoose: directory.canChoose,
    isSuccess: true,
    isLoading: false,
    isError: false,
    error: null,
    refetch: () => {},
  }),
}))

const api = vi.hoisted(() => ({
  createPolicy: vi.fn(),
  updatePolicy: vi.fn(),
  listPolicies: vi.fn(),
  listApprovals: vi.fn(),
  listDecidedApprovals: vi.fn(),
  getApproval: vi.fn(),
  listDecisions: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: { ...actual.governanceApi, ...api } }
})

import { RequirePermission } from '@/components/layout/require-permission'
import { FEATURE_VIEWS } from '@/features/registry'
import { EscalatedBadge } from './approval-queue'
import GovernanceView from './governance-view'
import { PolicyEditorDialog } from './policy-editor'
import { usePendingApprovals } from './use-pending-approvals'

const ada = { ...testUserPrincipal('ada', 2), actor: 'user:ada' }
const member = {
  activeTenant: 't1',
  activeRole: 'member' as const,
  principal: ada,
  can: (p: string) => p === 'sessions:run:read',
}

const asked: ApprovalDTO = {
  id: 'a-asked',
  action: 'deploy.release',
  subject_kind: 'deployment',
  requested_by: 'user:bo',
  launched_by: 'user:bo',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  reason: 'Ship the hotfix',
  escalated: true,
  escalated_to: 'Security',
  may_decide: true,
}
const own: ApprovalDTO = {
  ...asked,
  id: 'a-own',
  requested_by: 'session:run:1',
  launched_by: 'user:ada',
  escalated: false,
  escalated_to: undefined,
}

beforeEach(() => {
  directory.canChoose = true
  for (const f of Object.values(api)) f.mockReset()
  api.createPolicy.mockResolvedValue({ id: 'p1' })
  api.updatePolicy.mockResolvedValue({ id: 'p1' })
  api.listPolicies.mockResolvedValue({ items: [] })
  api.listApprovals.mockResolvedValue({ items: [asked, own], has_more: false })
  api.listDecidedApprovals.mockResolvedValue({ items: [] })
  api.getApproval.mockResolvedValue(asked)
  api.listDecisions.mockResolvedValue({ items: [] })
})

const stored: PolicyDTO = {
  id: 'p1',
  name: 'deploys',
  kind: 'approval',
  enabled: true,
  spec: {
    match: { action: 'deploy.release' },
    escalate_in_seconds: 3600,
    fallback_group: 'security',
  },
}

function edit(policy: PolicyDTO) {
  renderWithProviders(
    <PolicyEditorDialog open onOpenChange={() => {}} policy={policy} />,
    { auth: { activeTenant: 't1', principal: ada } },
  )
}

/** The spec as it goes out: JSON leaves an undefined field out. */
const sent = () =>
  JSON.parse(JSON.stringify(api.updatePolicy.mock.calls[0]![1].spec))

describe('the group an approval policy asks', () => {
  it('is offered once the policy escalates, and is sent by its id', async () => {
    const user = userEvent.setup()
    edit({ ...stored, spec: { match: {} } })
    expect(screen.queryByLabelText('Then ask this group')).toBeNull()
    await user.click(screen.getByLabelText('Escalates in'))
    await user.click(await screen.findByRole('option', { name: '1 hour' }))
    await user.click(screen.getByLabelText('Then ask this group'))
    await user.click(await screen.findByRole('option', { name: 'Finance' }))
    await user.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => expect(api.updatePolicy).toHaveBeenCalledTimes(1))
    expect(sent()).toMatchObject({
      escalate_in_seconds: 3600,
      fallback_group: 'g-fin',
    })
  })

  it('shows a group stored by its name, and a save that does not touch it sends it as stored', async () => {
    const user = userEvent.setup()
    edit(stored)
    expect(screen.getByLabelText('Then ask this group')).toHaveTextContent(
      'Security',
    )
    await user.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => expect(api.updatePolicy).toHaveBeenCalledTimes(1))
    expect(sent()).toStrictEqual(stored.spec)
  })

  it('leaves the policy with the time it was asked after', async () => {
    const user = userEvent.setup()
    edit(stored)
    await user.click(screen.getByLabelText('Escalates in'))
    await user.click(await screen.findByRole('option', { name: 'No limit' }))
    expect(screen.queryByLabelText('Then ask this group')).toBeNull()
    await user.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => expect(api.updatePolicy).toHaveBeenCalledTimes(1))
    expect(sent()).not.toHaveProperty('escalate_in_seconds', 3600)
    expect(sent().fallback_group).toBeUndefined()
  })

  it('is not drawn where groups cannot be chosen, and a stored one is kept', async () => {
    directory.canChoose = false
    const user = userEvent.setup()
    edit(stored)
    expect(screen.queryByLabelText('Then ask this group')).toBeNull()
    await user.click(screen.getByRole('button', { name: /save/i }))
    await waitFor(() => expect(api.updatePolicy).toHaveBeenCalledTimes(1))
    expect(sent()).toStrictEqual(stored.spec)
  })
})

describe('the group a request was escalated to', () => {
  it('is named on the request; an ordinary escalation names none', () => {
    renderWithProviders(
      <>
        <EscalatedBadge approval={asked} />
        <EscalatedBadge approval={{ ...asked, escalated_to: undefined }} />
      </>,
    )
    expect(screen.getByText('Escalated to Security')).toBeInTheDocument()
    expect(screen.getByText('Escalated')).toBeInTheDocument()
  })
})

describe('a person of role member whose group is asked', () => {
  const permissions = FEATURE_VIEWS.find((v) => v.id === 'permissions')!
  const page = (
    <RequirePermission view={permissions}>
      <GovernanceView />
    </RequirePermission>
  )
  const route = '/permissions?tab=approvals&approval=a-asked'

  it('opens the request the notification links, and nothing else of the page', async () => {
    renderWithProviders(page, {
      auth: member,
      route,
      queryClient: withTestLicense(createTestQueryClient(), 'business'),
    })
    // Every waiting request is open in the queue; the linked one leads.
    const lead = await screen.findByRole('complementary', { name: 'Request' })
    expect(
      await within(lead).findByRole('button', { name: /approve once/i }),
    ).toBeInTheDocument()
    expect(within(lead).getByText('Escalated to Security')).toBeInTheDocument()
    expect(
      screen.getByRole('heading', { level: 1, name: 'Approvals' }),
    ).toBeInTheDocument()
    // Neither is on the member door: asking would answer 403 on every poll.
    expect(api.listDecisions).not.toHaveBeenCalled()
    expect(api.listPolicies).not.toHaveBeenCalled()
  })

  it.each(['community', 'engineer'] as const)(
    'is refused the page with a %s license',
    async (edition) => {
      renderWithProviders(page, {
        auth: member,
        route,
        queryClient: withTestLicense(createTestQueryClient(), edition),
      })
      expect(await screen.findByText(/is not in your role/)).toBeInTheDocument()
      expect(api.listApprovals).not.toHaveBeenCalled()
    },
  )

  it('has it in Needs you, without what their own sessions ask', async () => {
    const client = withTestLicense(createTestQueryClient(), 'business')
    const { result } = renderHook(() => usePendingApprovals(), {
      wrapper: ({ children }: { children: ReactNode }) => (
        <QueryClientProvider client={client}>
          <AuthContext.Provider value={mockAuth(member)}>
            {children}
          </AuthContext.Provider>
        </QueryClientProvider>
      ),
    })
    expect(result.current.permitted).toBe(true)
    await waitFor(() =>
      expect(result.current.query.data?.items.map((a) => a.id)).toEqual([
        'a-asked',
      ]),
    )
  })
})
