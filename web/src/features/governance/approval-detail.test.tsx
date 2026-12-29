// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { renderWithProviders } from '@/test/intel'
import type { Whoami } from '@/lib/api/types'
import { act, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ApprovalDTO } from './types'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

/** What server-info says of the edition; undefined until a test sets it. */
const serverInfo = vi.hoisted(() => ({
  data: undefined as
    | undefined
    | {
        edition: string
        licensed_edition: string
        license: { status: string }
        version: string
      },
}))
vi.mock('@/lib/hooks/use-server-info', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/hooks/use-server-info')>()),
  useServerInfo: () => ({
    isSuccess: serverInfo.data !== undefined,
    data: serverInfo.data,
  }),
}))

const api = vi.hoisted(() => ({
  getApproval: vi.fn(),
  listDecisions: vi.fn(),
  cancelApproval: vi.fn(),
  decide: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, governanceApi: api }
})

import { ApprovalDetailPanel } from './approval-detail'
import { OfflineActionsContext } from '@/components/ui/offline-actions'
import { useObjectActionsStore } from '@/stores/object-actions'
import { useClientSettings } from '@/features/settings/preferences'
import { setKeyOverride } from '@/lib/keybindings/effective'

const AUTH = {
  activeTenant: 't1',
  can: () => true,
  principal: { actor: 'user:reviewer', kind: 'user' } as Whoami,
}

/** The queue's row opens the panel; the engine's read of the same request follows. */
function openPanel(
  approval: ApprovalDTO,
  can: (permission: string) => boolean = AUTH.can,
) {
  api.getApproval.mockResolvedValue(approval)
  return renderWithProviders(
    <ApprovalDetailPanel approvalId={approval.id} approval={approval} />,
    { auth: { ...AUTH, can } },
  )
}

const NOTE = 'This request does not include what will run.'

// 16 KiB with no space in it: the shape that pushed the old sheet past the viewport.
const COMMAND = `curl -fsS https://example.test/${'a'.repeat(16 * 1024)}`

const toolApproval: ApprovalDTO = {
  id: 'a-cmd',
  action: 'claude.hook.tool',
  subject_kind: 'claude.tool',
  subject_ref: 'Bash',
  requested_by: 'user:operator',
  status: 'pending',
  required_approvals: 1,
  approve_count: 0,
  reject_count: 0,
  reason: COMMAND,
  escalated: false,
}

beforeEach(() => {
  serverInfo.data = undefined
  for (const fn of Object.values(api)) fn.mockReset()
  api.listDecisions.mockResolvedValue({ items: [], has_more: false })
})

describe('ApprovalDetailPanel — the reason a reviewer approves', () => {
  it('offers session approval only when the server permits it, through the existing decision', async () => {
    const user = userEvent.setup()
    api.decide.mockReturnValue(new Promise(() => {}))
    openPanel({ ...toolApproval, session_scope_allowed: true })
    await user.click(
      await screen.findByRole('button', { name: 'Allow for this session' }),
    )
    expect(api.decide).toHaveBeenCalledWith(
      toolApproval.id,
      {
        decision: 'approve',
        scope: 'session',
      },
      expect.objectContaining({ tenant: 't1' }),
    )
    expect(screen.getByRole('button', { name: 'Approving…' })).toBeDisabled()
  })

  // A key hint sits where the key acts: A and D decide the open request, so the two
  // buttons they press draw them. The names stay the buttons' words.
  it('draws A on Approve once and D on Deny, the keys that press them', async () => {
    openPanel(toolApproval)
    const approve = await screen.findByRole('button', { name: 'Approve once' })
    const deny = screen.getByRole('button', { name: 'Deny' })
    expect(
      within(approve).getByText('A', { selector: 'kbd' }),
    ).toBeInTheDocument()
    expect(within(deny).getByText('D', { selector: 'kbd' })).toBeInTheDocument()
  })

  // The buttons announce the keys that press them: a person's own, once edited.
  it("announces the keys that press Approve once and Deny, a person's own after an edit", async () => {
    openPanel(toolApproval)
    const approve = await screen.findByRole('button', { name: 'Approve once' })
    const deny = screen.getByRole('button', { name: 'Deny' })
    expect(approve).toHaveAttribute('aria-keyshortcuts', 'A')
    expect(deny).toHaveAttribute('aria-keyshortcuts', 'D')
    act(() => {
      setKeyOverride('approvals.approve|approvalQueue', 'Alt+y')
      setKeyOverride('approvals.deny|approvalQueue', 'Mod+Shift+x')
    })
    expect(approve).toHaveAttribute('aria-keyshortcuts', 'Alt+Y')
    expect(deny).toHaveAttribute(
      'aria-keyshortcuts',
      'Control+Shift+X Meta+Shift+X',
    )
    useClientSettings.setState({ keyOverrides: {} })
  })

  // The A key and the palette approve through the same verb as the button, so
  // while the engine cannot be reached none of them sends the decision; back online, A does.
  it('approves nothing from the key or the palette while the engine cannot be reached', async () => {
    const user = userEvent.setup()
    api.getApproval.mockResolvedValue(toolApproval)
    api.decide.mockReturnValue(new Promise(() => {}))
    // One client across the rerender: renderWithProviders' wrapper keeps it.
    const panel = (offline: boolean) => (
      <OfflineActionsContext.Provider
        value={offline ? { reason: 'Off.', lineId: 'l' } : null}
      >
        <ApprovalDetailPanel
          approvalId={toolApproval.id}
          approval={toolApproval}
        />
      </OfflineActionsContext.Provider>
    )
    const { rerender } = renderWithProviders(panel(true), { auth: AUTH })
    await screen.findByRole('button', { name: 'Approve once' })
    await user.keyboard('a')
    act(() =>
      useObjectActionsStore
        .getState()
        .current!.actions.find((action) => action.id === 'approve')!
        .run(),
    )
    expect(api.decide).not.toHaveBeenCalled()

    rerender(panel(false))
    await user.keyboard('a')
    expect(api.decide).toHaveBeenCalledTimes(1)
  })

  it('does not offer session approval on an ordinary request', async () => {
    openPanel(toolApproval)
    await screen.findByRole('button', { name: 'Approve once' })
    expect(
      screen.queryByRole('button', { name: 'Allow for this session' }),
    ).toBeNull()
  })

  it('lets the launcher decide a session-proposed request while naming the launcher', async () => {
    openPanel({
      ...toolApproval,
      action: 'sessions.run.launch',
      subject_kind: 'sessions.run',
      requested_by: 'session:osn_new',
      launched_by: 'user:reviewer',
      reason: 'A new session that writes to a classified folder.',
    })
    expect(await screen.findByText('You for a new session')).toBeVisible()
    expect(
      screen.getByRole('button', { name: /^approve once$/i }),
    ).toBeEnabled()
    expect(screen.getByRole('button', { name: /^deny$/i })).toBeEnabled()
    expect(
      screen.queryByText(
        'You cannot approve your own request. Another administrator must decide.',
      ),
    ).toBeNull()
    expect(screen.getByRole('button', { name: /^cancel$/i })).toBeEnabled()
    expect(screen.getByText('session:osn_new')).toBeInTheDocument()
    expect(api.decide).not.toHaveBeenCalled()
    // A launch runs nothing by itself: no command is expected, so no note.
    expect(screen.queryByText(NOTE)).toBeNull()
  })

  // the regression: a disabled primary says why, or shows it is working. While the decision
  // is sent, Approve once is that action in progress.
  it('shows Approve once working while the decision is sent', async () => {
    api.decide.mockReturnValue(new Promise(() => {}))
    const user = userEvent.setup()
    openPanel(toolApproval)
    await user.click(
      await screen.findByRole('button', { name: /^approve once$/i }),
    )
    const working = await screen.findByRole('button', { name: 'Approving…' })
    expect(working).toBeDisabled()
    expect(working.querySelector('.animate-spin')).not.toBeNull()
  })

  it('explains why a requester cannot decide their own pending request', async () => {
    openPanel({
      ...toolApproval,
      requested_by: 'user:reviewer',
    })
    expect(
      await screen.findByText(
        'You cannot approve your own request. Another administrator must decide.',
      ),
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: /^approve once$/i })).toBeNull()
    expect(screen.queryByRole('button', { name: /^deny$/i })).toBeNull()
    expect(screen.getByRole('button', { name: /^cancel$/i })).toBeEnabled()
  })

  it('shows a 16 KiB tool command whole, as code that wraps at any character', async () => {
    openPanel(toolApproval)

    const block = await screen.findByText(COMMAND)
    // Whole: no tail cut, so the reviewer never approves an unseen part.
    expect(block.textContent).toHaveLength(COMMAND.length)
    expect(block.tagName).toBe('PRE')
    expect(block).toHaveAttribute('data-slot', 'approval-command')
    // Wraps instead of widening the sheet; long commands scroll inside the block.
    expect(block.className).toMatch(/whitespace-pre-wrap/)
    expect(block.className).toMatch(/break-all/)
    expect(block.className).toMatch(/overflow-y-auto/)
    // A tool call stored without a review says so once.
    expect(screen.getAllByText(NOTE)).toHaveLength(1)
  })

  it('keeps a prose reason as text, and any long value still breaks anywhere', async () => {
    const prose = `Ship the hotfix to ${'x'.repeat(400)}`
    openPanel({
      ...toolApproval,
      subject_kind: 'deployment',
      reason: prose,
    })

    const value = await screen.findByText(prose, { selector: 'dd' })
    expect(value.tagName).toBe('DD')
    expect(value.className).toMatch(/\[overflow-wrap:anywhere\]/)
    expect(screen.queryByText(NOTE)).toBeNull()
  })
})

// acceptance: the requester of an estate re-enable cannot decide it; the panel offered only
// Cancel and Close, with no word on what is needed.
describe('ApprovalDetailPanel — the requester of an estate re-enable', () => {
  it('says two other admin accounts must approve, and where to create them', async () => {
    openPanel({
      ...toolApproval,
      action: 'security.killswitch.reenable',
      subject_kind: 'security.killswitch',
      requested_by: 'user:reviewer',
      required_approvals: 2,
      reason: 'Re-enable after the incident',
    })
    expect(
      await screen.findByText(/Two other admin accounts must approve this/),
    ).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Open People' })).toHaveAttribute(
      'href',
      '/identity',
    )
    // The command reads as a command (the inline chip), never between backticks.
    const line = document.querySelector('[data-slot="reenable-needs-admins"]')!
    expect(line.textContent).not.toContain('`')
    expect(
      line.querySelector('[data-slot="code-line"][data-inline="true"] code'),
    ).toHaveTextContent('olivares users create')
    expect(screen.queryByRole('button', { name: /^approve once$/i })).toBeNull()
  })

  it('says nothing of the kind to an admin who may decide it', async () => {
    openPanel({
      ...toolApproval,
      action: 'security.killswitch.reenable',
      requested_by: 'user:someone-else',
    })
    expect(
      await screen.findByRole('button', { name: /^approve once$/i }),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/Two other admin accounts must approve this/),
    ).toBeNull()
  })
})

describe('ApprovalDetailPanel — how long an approval lasts', () => {
  it('lets a Business approver choose 4 hours from a menu, sent in seconds', async () => {
    const user = userEvent.setup()
    serverInfo.data = {
      edition: 'business',
      licensed_edition: 'business',
      license: { status: 'valid' },
      version: 'v',
    }
    api.decide.mockReturnValue(new Promise(() => {}))
    openPanel(toolApproval, (permission) =>
      ['governance:approval:read', 'governance:approval:admin'].includes(
        permission,
      ),
    )
    await user.click(
      await screen.findByRole('combobox', { name: 'Approval lasts' }),
    )
    await user.click(screen.getByRole('option', { name: '4 hours' }))
    await user.click(screen.getByRole('button', { name: 'Approve once' }))
    expect(api.decide).toHaveBeenCalledWith(
      toolApproval.id,
      { decision: 'approve', expires_in_seconds: 14400 },
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('offers no window below Business, and approves as before', async () => {
    const user = userEvent.setup()
    api.decide.mockReturnValue(new Promise(() => {}))
    openPanel(toolApproval)
    await user.click(
      await screen.findByRole('button', { name: 'Approve once' }),
    )
    expect(
      screen.queryByRole('combobox', { name: 'Approval lasts' }),
    ).not.toBeInTheDocument()
    expect(api.decide).toHaveBeenCalledWith(
      toolApproval.id,
      { decision: 'approve' },
      expect.objectContaining({ tenant: 't1' }),
    )
  })
})

describe('ApprovalDetailPanel — until when an approval lasts', () => {
  it('says until when an approved request lasts, as the CLI does', async () => {
    const { formatDateTime } = await import('@/lib/format')
    openPanel({
      ...toolApproval,
      status: 'approved',
      approve_count: 1,
      decided_at: '2026-11-16T03:00:00Z',
      grant_expires_at: '2026-11-16T07:00:00Z',
    })
    expect(await screen.findByText('Approved until')).toBeInTheDocument()
    expect(
      screen.getByText(formatDateTime('2026-11-16T07:00:00Z')),
    ).toBeInTheDocument()
  })

  it('says nothing of an end when nobody chose one', async () => {
    openPanel({ ...toolApproval, status: 'approved', approve_count: 1 })
    await screen.findAllByText(/approved/i)
    expect(screen.queryByText('Approved until')).not.toBeInTheDocument()
  })
})

describe('ApprovalDetailPanel — a request a restart closed', () => {
  it('says so and offers no decision', async () => {
    openPanel({ ...toolApproval, status: 'canceled', closed_by_restart: true })
    expect(await screen.findByText('Closed by a restart')).toBeInTheDocument()
    expect(
      screen.getByText(/the server restarted while this request waited/i),
    ).toHaveTextContent(/did not run.*asks again/i)
    expect(screen.queryByText('Canceled')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Approve once' })).toBeNull()
  })

  it('keeps Canceled for a request that somebody withdrew', async () => {
    openPanel({ ...toolApproval, status: 'canceled' })
    expect(await screen.findByText('Canceled')).toBeInTheDocument()
    expect(screen.queryByText(/restart/i)).toBeNull()
  })
})

// Several requests may be open at once; only the one that leads is decided by a key.
describe('ApprovalDetailPanel — a request that does not lead', () => {
  it('keeps every answer, without the keys, the orange button or a poll of its own', async () => {
    const user = userEvent.setup()
    renderWithProviders(
      <ApprovalDetailPanel
        approvalId={toolApproval.id}
        approval={toolApproval}
        lead={false}
      />,
      { auth: AUTH },
    )
    const request = await screen.findByRole('group', { name: 'Request' })
    const approve = within(request).getByRole('button', {
      name: 'Approve once',
    })
    expect(approve).not.toHaveClass('bg-accent')
    expect(approve).not.toHaveAttribute('aria-keyshortcuts')
    expect(
      within(request).getByRole('button', { name: 'Deny' }),
    ).not.toHaveAttribute('aria-keyshortcuts')
    await user.keyboard('a')
    expect(api.decide).not.toHaveBeenCalled()
    expect(api.getApproval).not.toHaveBeenCalled()
    api.decide.mockResolvedValue({ ...toolApproval, status: 'approved' })
    await user.click(approve)
    expect(api.decide).toHaveBeenCalledTimes(1)
  })
})
