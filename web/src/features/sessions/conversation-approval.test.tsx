// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import {
  QueryClient,
  QueryClientProvider,
  useQuery,
} from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { ApprovalDTO } from '@/features/governance/types'
import { useClientSettings } from '@/features/settings/preferences'
import { setKeyOverride } from '@/lib/keybindings/effective'
import {
  ConversationApproval,
  SessionAllowances,
} from './conversation-approval'
import './i18n'
import '@/features/governance/i18n'

const auth = vi.hoisted(() => ({
  activeTenant: 't1',
  principal: { actor: 'user:reviewer', kind: 'user', user_id: 'reviewer' },
  can: (_: string): boolean => true,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => auth }))

const api = vi.hoisted(() => ({
  getApproval: vi.fn(),
  listApprovals: vi.fn(),
  listDecisions: vi.fn(),
  getPolicy: vi.fn(),
  decide: vi.fn(),
}))
vi.mock('@/features/governance/api', async (importOriginal) => {
  const actual =
    await importOriginal<typeof import('@/features/governance/api')>()
  return { ...actual, governanceApi: api }
})

const agent = vi.hoisted(() => ({ getRun: vi.fn(), listRuns: vi.fn() }))
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return {
    ...actual,
    agentOpsApi: {
      ...actual.agentOpsApi,
      getRun: agent.getRun,
      listRuns: agent.listRuns,
    },
  }
})

// What the transcripts' viewports show of every card: the observers' last report.
const reports: ((ratio: number) => void)[] = []
const observed = (ratio: number) => reports.forEach((report) => report(ratio))
class FakeObserver {
  constructor(cb: IntersectionObserverCallback) {
    reports.push((ratio) =>
      cb(
        [{ intersectionRatio: ratio } as IntersectionObserverEntry],
        this as unknown as IntersectionObserver,
      ),
    )
  }
  observe() {}
  unobserve() {}
  disconnect() {}
}

const RUN: RunDTO = {
  process_state: 'running',
  peers: [],
  reads_conversation: true,
  reads_agent_transcripts: false,
  run_ref: 'run-a',
  name: 'Reconcile invoice export',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: true,
  critical: false,
  provider_driver: 'codex',
  pending_approval_ref: 'apr-1',
  reaches: {
    folders: [{ path: '/srv/payments-api', access: 'write' }],
    hosts: [],
  },
}

const APPROVAL: ApprovalDTO = {
  id: 'apr-1',
  action: 'codex.tool',
  subject_kind: 'codex.tool',
  requested_by: 'session:osn_a',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  review: { tool: 'Command', text: 'make migrate' },
  reason: 'The staging schema needs the reference column first.',
  policy_ref: 'pol-1',
  escalated: false,
}

function wrap(ui: ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  for (const fn of Object.values(api)) fn.mockReset()
  api.getApproval.mockResolvedValue(APPROVAL)
  api.listApprovals.mockResolvedValue({ items: [], has_more: false })
  api.listDecisions.mockResolvedValue({ items: [], has_more: false })
  api.getPolicy.mockResolvedValue({ id: 'pol-1', name: 'Migrations need two' })
  agent.getRun.mockResolvedValue(RUN)
  agent.listRuns.mockResolvedValue({ items: [], has_more: false })
  auth.principal = {
    actor: 'user:reviewer',
    kind: 'user',
    user_id: 'reviewer',
  }
  auth.can = () => true
  reports.length = 0
  vi.stubGlobal('IntersectionObserver', FakeObserver)
})
afterEach(() => vi.unstubAllGlobals())

describe('ConversationApproval — the request, answered where it is read', () => {
  it('sends session scope only after that button is chosen on a supported request', async () => {
    api.getApproval.mockResolvedValue({
      ...APPROVAL,
      session_scope_allowed: true,
    })
    api.decide.mockReturnValue(new Promise(() => {}))
    const user = userEvent.setup()
    wrap(<ConversationApproval run={RUN} />)
    await user.click(
      await screen.findByRole('button', { name: 'Allow for this session' }),
    )
    expect(api.decide).toHaveBeenCalledWith(
      APPROVAL.id,
      {
        decision: 'approve',
        scope: 'session',
      },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(screen.getByRole('button', { name: 'Approving…' })).toBeDisabled()
  })

  it('says what runs, why, the rule, the reach and who asks, with Approve once and Deny', async () => {
    wrap(<ConversationApproval run={RUN} />)
    const card = await screen.findByRole('region', { name: 'Approval needed' })
    // The card paints the accent, so the marker sits on the card itself, not on a child.
    expect(card).toHaveAttribute('data-trust-chrome')
    expect(await within(card).findByText('make migrate')).toBeInTheDocument()
    expect(
      within(card).getByText(
        'The staging schema needs the reference column first.',
      ),
    ).toBeInTheDocument()
    expect(
      await within(card).findByText('Migrations need two'),
    ).toBeInTheDocument()
    expect(
      within(card).getByText('(write)', { exact: false }),
    ).toBeInTheDocument()
    expect(
      within(card).getByText('Codex · The session itself'),
    ).toBeInTheDocument()
    for (const label of ['Why', 'Rule', 'Reach', 'Requested by'])
      expect(within(card).getByText(label)).toBeInTheDocument()
    expect(
      within(card).getByRole('button', { name: 'Approve once' }),
    ).toHaveAttribute('aria-keyshortcuts', 'Alt+A')
    expect(within(card).getByRole('button', { name: 'Deny' })).toBeEnabled()
  })

  it.each(['read', 'write', 'unknown'] as const)(
    'renders a folder with %s rights alongside hosts and incomplete reach',
    async (access) => {
      wrap(
        <ConversationApproval
          run={{
            ...RUN,
            reaches: {
              folders: [{ path: '/srv/payments-api', access }],
              hosts: ['api.example.test'],
              reason: 'unavailable',
            },
          }}
        />,
      )
      const card = await screen.findByRole('region', {
        name: 'Approval needed',
      })
      await within(card).findByText('make migrate')
      const list = within(card).getByRole('list')
      expect(within(list).getAllByRole('listitem')).toHaveLength(3)
      expect(list).toHaveTextContent('/srv/payments-api')
      expect(list).toHaveTextContent('api.example.test')
      expect(list).toHaveTextContent('more that could not be read')
      expect(list).toHaveTextContent(
        access === 'read'
          ? '(read only)'
          : access === 'write'
            ? '(write)'
            : '(access unknown)',
      )
    },
  )

  it('offers one filled accent action while it waits: Approve once', async () => {
    wrap(<ConversationApproval run={RUN} />)
    const card = await screen.findByRole('region', { name: 'Approval needed' })
    await within(card).findByRole('button', { name: 'Approve once' })
    const filled = within(card)
      .getAllByRole('button')
      .filter((b) => b.className.split(/\s+/).includes('bg-accent'))
    expect(filled).toEqual([
      within(card).getByRole('button', { name: 'Approve once' }),
    ])
  })

  // The key is the person's own and it is said where it acts: announced on the button,
  // drawn on it while the card has focus (a fine pointer only), never as a legend. Deny
  // has no key in a conversation, so it announces none.
  it('announces and shows the key that approves on the focused request', async () => {
    useClientSettings.setState({ keyOverrides: {} })
    wrap(<ConversationApproval run={RUN} />)
    const approve = await screen.findByRole('button', { name: 'Approve once' })
    const keys = approve.querySelector('[data-slot="command-keys"]')!
    const caps = () =>
      Array.from(keys.querySelectorAll('kbd'), (kbd) => kbd.textContent)
    expect(approve).toHaveAttribute('aria-keyshortcuts', 'Alt+A')
    expect(caps()).toEqual(['Alt', 'A'])
    expect(keys).toHaveAttribute('aria-hidden', 'true')
    expect(keys).toHaveClass(
      'invisible',
      'pointer-fine:group-focus-within/approval:visible',
    )
    expect(approve.closest('.group\\/approval')).toContainElement(
      screen.getByRole('button', { name: 'Deny' }),
    )
    expect(screen.getByRole('button', { name: 'Deny' })).not.toHaveAttribute(
      'aria-keyshortcuts',
    )
    act(() => void setKeyOverride('surface.approve|workSurface', 'Alt+y'))
    expect(approve).toHaveAttribute('aria-keyshortcuts', 'Alt+Y')
    expect(caps()).toEqual(['Alt', 'Y'])
    useClientSettings.setState({ keyOverrides: {} })
  })

  it('says when the reach is unknown', async () => {
    wrap(<ConversationApproval run={{ ...RUN, reaches: undefined }} />)
    expect(await screen.findByText('Not reported')).toBeInTheDocument()
  })

  it('approves once in place', async () => {
    const user = userEvent.setup()
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })
    wrap(<ConversationApproval run={RUN} />)
    await user.click(
      await screen.findByRole('button', { name: 'Approve once' }),
    )
    expect(api.decide).toHaveBeenCalledWith(
      'apr-1',
      { decision: 'approve' },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('says a denied request was denied, never that it was approved', async () => {
    const user = userEvent.setup()
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'rejected' })
    wrap(<ConversationApproval run={RUN} />)
    await user.click(await screen.findByRole('button', { name: 'Deny' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'Deny this request?',
    })
    api.getApproval.mockResolvedValue({ ...APPROVAL, status: 'rejected' })
    await user.click(within(dialog).getByRole('button', { name: 'Deny' }))
    expect(api.decide).toHaveBeenCalledWith(
      'apr-1',
      { decision: 'reject' },
      expect.objectContaining({ tenant: 't1' }),
    )
    const card = screen.getByRole('region', { name: 'Approval needed' })
    expect(await within(card).findByText('Denied')).toBeInTheDocument()
    expect(within(card).queryByText('Approved')).toBeNull()
    expect(
      within(card).queryByRole('button', { name: 'Approve once' }),
    ).toBeNull()
  })

  it('takes Alt+A only while the whole request is in view and no dialog is open', async () => {
    const user = userEvent.setup()
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })
    wrap(<ConversationApproval run={RUN} />)
    await screen.findByRole('button', { name: 'Approve once' })
    act(() => observed(0.6))
    await user.keyboard('{Alt>}a{/Alt}')
    expect(api.decide).not.toHaveBeenCalled()
    act(() => observed(1))
    const layer = document.createElement('div')
    layer.setAttribute('role', 'dialog')
    layer.setAttribute('data-state', 'open')
    document.body.append(layer)
    await user.keyboard('{Alt>}a{/Alt}')
    expect(api.decide).not.toHaveBeenCalled()
    layer.remove()
    await user.keyboard('{Alt>}a{/Alt}')
    await waitFor(() =>
      expect(api.decide).toHaveBeenCalledWith(
        'apr-1',
        {
          decision: 'approve',
        },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
  })

  it('takes Alt+A in the column that has the keys, never in the other one', async () => {
    // Two conversations side by side, both requests fully in view; the person works in
    // the beside column.
    const user = userEvent.setup()
    const beside = { ...RUN, run_ref: 'run-b', pending_approval_ref: 'apr-2' }
    api.getApproval.mockImplementation(async (id: string) => ({
      ...APPROVAL,
      id,
    }))
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })
    wrap(
      <>
        <section data-focused="false">
          <ConversationApproval run={RUN} />
        </section>
        <section data-focused="true">
          <ConversationApproval run={beside} />
          <textarea aria-label="beside composer" />
        </section>
      </>,
    )
    await waitFor(() =>
      expect(
        screen.getAllByRole('button', { name: 'Approve once' }),
      ).toHaveLength(2),
    )
    act(() => observed(1))
    await user.click(screen.getByRole('textbox', { name: 'beside composer' }))
    await user.keyboard('{Alt>}a{/Alt}')
    await waitFor(() =>
      expect(api.decide).toHaveBeenCalledWith(
        'apr-2',
        {
          decision: 'approve',
        },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    expect(api.decide).toHaveBeenCalledTimes(1)
  })

  // Ctrl+A in a field selects its words: whatever keys a person tries to give the
  // request's approval in Settings › Keyboard, that one never approves.
  it('never approves on Ctrl+A in a field, even after a person tried to give it those keys', async () => {
    const user = userEvent.setup()
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })
    setKeyOverride('surface.approve|workSurface', 'Mod+a')
    wrap(
      <>
        <textarea aria-label="composer" />
        <ConversationApproval run={RUN} />
      </>,
    )
    await screen.findByRole('button', { name: 'Approve once' })
    act(() => observed(1))
    await user.click(screen.getByRole('textbox', { name: 'composer' }))
    await user.keyboard('{Control>}a{/Control}')
    expect(api.decide).not.toHaveBeenCalled()
    useClientSettings.setState({ keyOverrides: {} })
  })

  it('says a person who already approved that it waits for another approver', async () => {
    api.getApproval.mockResolvedValue({ ...APPROVAL, required_approvals: 2 })
    api.listDecisions.mockResolvedValue({
      items: [{ decision: 'approve', decider: 'user:reviewer' }],
      has_more: false,
    })
    wrap(<ConversationApproval run={RUN} />)
    expect(
      await screen.findByText(
        'You approved this request. It waits for another approver.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
  })

  it('offers no decision to a person the engine would refuse', async () => {
    auth.can = (p: string) => p !== 'governance:approval:admin'
    wrap(<ConversationApproval run={RUN} />)
    await screen.findByRole('region', { name: 'Approval needed' })
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull()
  })

  it('offers the decision to the person whose own session asks, as the engine says', async () => {
    auth.can = (p: string) => p !== 'governance:approval:admin'
    api.getApproval.mockResolvedValue({ ...APPROVAL, may_decide: true })
    wrap(<ConversationApproval run={RUN} />)
    expect(
      await screen.findByRole('button', { name: 'Approve once' }),
    ).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeInTheDocument()
  })

  it('shows nothing for a run that waits on no request, or to a person who may not read it', () => {
    const { unmount } = wrap(
      <ConversationApproval
        run={{ ...RUN, pending_approval_ref: undefined }}
      />,
    )
    expect(screen.queryByRole('region', { name: 'Approval needed' })).toBeNull()
    unmount()
    auth.can = (p: string) => p !== 'governance:approval:read'
    wrap(<ConversationApproval run={RUN} />)
    expect(screen.queryByRole('region', { name: 'Approval needed' })).toBeNull()
    expect(api.getApproval).not.toHaveBeenCalled()
  })

  it('lets a member without governance:approval:read approve or deny their own supervised session without polling decisions', async () => {
    const user = userEvent.setup()
    auth.principal = { actor: 'user:sam', kind: 'user', user_id: 'sam' }
    auth.can = (p: string) =>
      p === 'sessions:run:read' || p === 'sessions:run:write'
    api.getApproval.mockResolvedValue({
      ...APPROVAL,
      may_decide: true,
      session_scope_allowed: true,
    })
    api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })

    const ownRun: RunDTO = {
      ...RUN,
      acts_for: { kind: 'user', user_id: 'sam', name: 'Sam' },
    }
    wrap(<ConversationApproval run={ownRun} />)

    const approve = await screen.findByRole('button', { name: 'Approve once' })
    expect(
      screen.getByRole('button', { name: 'Allow for this session' }),
    ).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    expect(api.getApproval).toHaveBeenCalledWith('apr-1')
    expect(api.listDecisions).not.toHaveBeenCalled()

    await user.click(approve)
    expect(api.decide).toHaveBeenCalledWith(
      'apr-1',
      { decision: 'approve' },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(api.listDecisions).not.toHaveBeenCalled()
  })

  it('hides Approve and Deny when the engine reports may_decide false for a member’s own session', async () => {
    auth.principal = { actor: 'user:sam', kind: 'user', user_id: 'sam' }
    auth.can = (p: string) =>
      p === 'sessions:run:read' || p === 'sessions:run:write'
    api.getApproval.mockResolvedValue({ ...APPROVAL, may_decide: false })

    wrap(
      <ConversationApproval
        run={{ ...RUN, acts_for: { kind: 'user', user_id: 'sam' } }}
      />,
    )
    await screen.findByText('make migrate')
    expect(
      screen.getByText(
        'Someone else with approval rights decides this request.',
      ),
    ).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Deny' })).toBeNull()
    expect(api.listDecisions).not.toHaveBeenCalled()
  })

  it('lets a member without governance:approval:read answer the start of their own session in another folder', async () => {
    const user = userEvent.setup()
    auth.principal = { actor: 'user:sam', kind: 'user', user_id: 'sam' }
    auth.can = (p: string) =>
      p === 'sessions:run:read' || p === 'sessions:run:write'
    const start: ApprovalDTO = {
      ...APPROVAL,
      id: 'apr-start',
      action: 'session.start_elsewhere',
      subject_kind: 'session.start',
      may_decide: true,
    }
    api.getApproval.mockResolvedValue(start)
    api.decide.mockResolvedValue({ ...start, status: 'approved' })

    wrap(
      <ConversationApproval
        run={{
          ...RUN,
          state: 'waiting_approval',
          approval_ref: 'apr-start',
          critical: false,
          pending_approval_ref: undefined,
          acts_for: { kind: 'user', user_id: 'sam' },
        }}
      />,
    )

    const approve = await screen.findByRole('button', { name: 'Approve once' })
    expect(screen.getByRole('button', { name: 'Deny' })).toBeEnabled()
    expect(api.getApproval).toHaveBeenCalledWith('apr-start')
    await user.click(approve)
    expect(api.decide).toHaveBeenCalledWith(
      'apr-start',
      { decision: 'approve' },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(api.listDecisions).not.toHaveBeenCalled()
  })

  it('stays hidden for a member without governance:approval:read on another person’s session, a held privileged launch, or without sessions:run:read', () => {
    auth.principal = { actor: 'user:sam', kind: 'user', user_id: 'sam' }
    auth.can = (p: string) =>
      p === 'sessions:run:read' || p === 'sessions:run:write'

    const other = wrap(
      <ConversationApproval
        run={{ ...RUN, acts_for: { kind: 'user', user_id: 'noah' } }}
      />,
    )
    expect(screen.queryByRole('region', { name: 'Approval needed' })).toBeNull()
    other.unmount()

    const heldLaunch = wrap(
      <ConversationApproval
        run={{
          ...RUN,
          state: 'waiting_approval',
          approval_ref: 'apr-launch',
          critical: true,
          pending_approval_ref: undefined,
          acts_for: { kind: 'user', user_id: 'sam' },
        }}
      />,
    )
    expect(screen.queryByRole('region', { name: 'Approval needed' })).toBeNull()
    heldLaunch.unmount()

    auth.can = () => false
    const unauthorized = wrap(
      <ConversationApproval
        run={{ ...RUN, acts_for: { kind: 'user', user_id: 'sam' } }}
      />,
    )
    expect(screen.queryByRole('region', { name: 'Approval needed' })).toBeNull()
    unauthorized.unmount()

    expect(api.getApproval).not.toHaveBeenCalled()
    expect(api.listDecisions).not.toHaveBeenCalled()
  })

  it('keeps SessionAllowances hidden without governance:approval:read so it never polls decisions', () => {
    auth.principal = { actor: 'user:sam', kind: 'user', user_id: 'sam' }
    auth.can = (p: string) =>
      p === 'sessions:run:read' || p === 'sessions:run:write'
    const { container } = wrap(
      <SessionAllowances sessionRef="osn_sam" active />,
    )
    expect(container).toBeEmptyDOMElement()
    expect(api.listApprovals).not.toHaveBeenCalled()
    expect(api.listDecisions).not.toHaveBeenCalled()
  })

  // A request is a quiet hairline card on the card radius, not a filled amber block: the
  // warning tone is the shield's alone, so a permission does not dominate the conversation.
  it('stands in the flow as a hairline card on the card radius, its shield in the warning tone', async () => {
    wrap(<ConversationApproval run={RUN} />)
    const card = await screen.findByRole('region', { name: 'Approval needed' })
    const classes = card.className.split(/\s+/)
    expect(classes).toEqual(
      expect.arrayContaining([
        'rounded-card',
        'border',
        'border-line-strong',
        'bg-surface',
      ]),
    )
    expect(classes).not.toContain('bg-warn-soft')
    expect(card.querySelector('svg.text-warning')).not.toBeNull()
  })
})

it('does not invent Why from the Claude hook scope when the tool gave no purpose', async () => {
  api.getApproval.mockResolvedValue({
    ...APPROVAL,
    subject_kind: 'claude.tool',
    reason: 'Claude Code requests Bash\ncommand: make migrate',
  })
  wrap(<ConversationApproval run={RUN} />)
  await screen.findByText('make migrate')
  expect(screen.queryByText('Why')).not.toBeInTheDocument()
})

// The composer's waiting text and the session list read the run record and the runs
// list, and neither polls here: they change only when something invalidates them.
function RunStateProbe() {
  const run = useQuery({
    queryKey: agentOpsKeys.run('t1', RUN.run_ref),
    queryFn: () => agent.getRun(RUN.run_ref),
  })
  const list = useQuery({
    queryKey: agentOpsKeys.runs('t1'),
    queryFn: () => agent.listRuns(),
  })
  return (
    <>
      <p data-testid="run-state">{run.data?.state}</p>
      <p data-testid="list-state">{list.data?.items[0]?.state}</p>
    </>
  )
}

it('a decided approval reads the run and the runs list again, so the waiting state clears without a reload', async () => {
  const user = userEvent.setup()
  let state: RunDTO['state'] = 'waiting_approval'
  agent.getRun.mockImplementation(async () => ({ ...RUN, state }))
  agent.listRuns.mockImplementation(async () => ({
    items: [{ ...RUN, state }],
    has_more: false,
  }))
  api.decide.mockImplementation(async () => {
    state = 'running'
    return { ...APPROVAL, status: 'approved' }
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}>
      <ConversationApproval run={RUN} />
      <RunStateProbe />
    </QueryClientProvider>,
  )
  await waitFor(() =>
    expect(screen.getByTestId('run-state')).toHaveTextContent(
      'waiting_approval',
    ),
  )
  await user.click(await screen.findByRole('button', { name: 'Approve once' }))
  await waitFor(() =>
    expect(screen.getByTestId('run-state')).toHaveTextContent('running'),
  )
  expect(screen.getByTestId('list-state')).toHaveTextContent('running')
})

it('renders an inline masked secret request card, seals secret_value on submit, and clears the input', async () => {
  const user = userEvent.setup()
  api.getApproval.mockResolvedValue({
    ...APPROVAL,
    action: 'session.request_secret',
    subject_kind: 'session.secret_request',
    reason: 'Needed to read private staging logs.',
    review: {
      tool: 'Request secret',
      text: 'label: Staging API token',
      secret_prompt: {
        label: 'Staging API token',
        placeholder: 'sk_live_...',
        url: 'https://example.com/tokens',
        delivery: 'secret_ref',
      },
    },
  })
  api.decide.mockResolvedValue({ ...APPROVAL, status: 'approved' })
  wrap(<ConversationApproval run={RUN} />)

  const input = (await screen.findByTestId(
    'secret-request-input',
  )) as HTMLInputElement
  expect(input).toHaveAttribute('type', 'password')
  expect(input).toHaveAttribute('placeholder', 'sk_live_...')
  const link = screen.getByTestId('secret-request-url')
  expect(link).toHaveAttribute('href', 'https://example.com/tokens')

  // Toggle visibility on and back off.
  await user.click(screen.getByRole('button', { name: 'Show value' }))
  expect(input).toHaveAttribute('type', 'text')
  await user.click(screen.getByRole('button', { name: 'Hide value' }))
  expect(input).toHaveAttribute('type', 'password')

  const submit = screen.getByTestId('secret-request-submit')
  expect(submit).toBeDisabled()
  await user.type(input, 'tok_SyntheticSecretValue_999')
  expect(submit).toBeEnabled()
  await user.click(submit)

  await waitFor(() =>
    expect(api.decide).toHaveBeenCalledWith(
      'apr-1',
      { decision: 'approve', secret_value: 'tok_SyntheticSecretValue_999' },
      { tenant: 't1' },
    ),
  )
  expect(input).toHaveValue('')
})
