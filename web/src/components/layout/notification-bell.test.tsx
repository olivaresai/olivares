// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { act, type ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { FLAG_ARM_MS } from '@/features/governance/approval-preview'
import type { ApprovalDTO } from '@/features/governance/types'
import { ADMIN_READS } from '@/features/navigation/admin-reads.fixture'
import { ApiError } from '@/lib/api/errors'

const { identity } = vi.hoisted(() => ({
  identity: {
    activeTenant: 't1',
    principal: { kind: 'user', user_id: 'u-self' },
    can: (_p: string): boolean => true,
  },
}))

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ ...identity, isSuperadmin: true }),
}))

vi.mock('@/features/console/api', () => ({
  consoleKeys: { members: (t: string | null) => ['console', t, 'members'] },
  consoleApi: {
    listMembers: async () => ({
      items: [{ user_id: 'u-ada', email: 'ada@acme.io', display_name: 'Ada' }],
    }),
  },
}))

vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  Link: ({
    to,
    search,
    children,
    onClick,
  }: {
    to: string
    search?: Record<string, string>
    children: ReactNode
    onClick?: () => void
  }) => (
    <a
      href={search ? `${to}?${new URLSearchParams(search)}` : to}
      onClick={onClick}
    >
      {children}
    </a>
  ),
}))

// The actions the fixture cycles through, each with the sentence the bell tells for it
// (the ledger's actor is neither a person nor a token: the bell says "Olivares").
const { sentences } = vi.hoisted(() => ({
  sentences: {
    'workspace.create': 'Olivares created a workspace',
    'workspace.update': 'Olivares updated a workspace',
    'sessions.work.item.create': 'Olivares created a work item',
    'sessions.work.item.ready': 'Olivares marked a work item ready',
    'sessions.work.item.complete': 'Olivares completed a work item',
    'sessions.work.item.block': 'Olivares blocked a work item',
    'sessions.work.item.cancel': 'Olivares canceled a work item',
    'user.invite': 'Olivares invited someone',
    'user.invite.accept': 'Olivares joined',
    'sso.login': 'Olivares signed in with SSO',
    'consoleviews.view.create': 'Olivares saved a view',
    'audit.checkpoint': 'Audit checkpoint created',
  } as Record<string, string>,
}))

// The engine's GET /v1/audit/recent, reproduced: newest first, no audit.read rows, and
// the read itself appends nothing.
const { ledger, recentMock, listMock, resetLedger } = vi.hoisted(() => {
  const size = 30
  const actions = Object.keys(sentences)
  const at = (seq: number) =>
    new Date(Date.UTC(2026, 5, 26, 10, 0, 0) + seq * 60_000).toISOString()
  const make = (seq: number, action: string) => ({
    id: `ev${seq}`,
    seq,
    occurred_at: at(seq),
    actor: 'admin@test.com',
    actor_kind: 'user',
    action,
    target_kind: 'core.api_token',
    target_id: `tok-${seq}`,
    prev_hash: '',
    hash: `h${seq}`,
  })
  // Every third event is a person's ledger read: the bell must never show one. The
  // others take the sentenced actions in turn, so the ten the bell lists are ten
  // different sentences (a repeated one would match more than once).
  const seed = () => {
    let turn = 0
    return Array.from({ length: size }, (_, i) =>
      make(
        i + 1,
        (i + 1) % 3 === 0 ? 'audit.read' : actions[turn++ % actions.length]!,
      ),
    )
  }
  const events = seed()
  const recent = vi.fn(async (params?: { limit?: number }) => ({
    items: events
      .filter((e) => e.action !== 'audit.read')
      .reverse()
      .slice(0, params?.limit ?? 10),
    head_seq: events.length,
  }))
  return {
    ledger: events,
    recentMock: recent,
    listMock: vi.fn(),
    resetLedger: () => events.splice(0, events.length, ...seed()),
  }
})

vi.mock('@/lib/api/endpoints', () => ({
  auditApi: { recent: recentMock, list: listMock },
}))

// The approval queue's own pending read and decision route, as the engine answers them.
const { approvalsMock, decideMock } = vi.hoisted(() => ({
  approvalsMock: vi.fn(),
  decideMock: vi.fn(),
}))
vi.mock('@/features/governance/api', async (importOriginal) => {
  const real =
    await importOriginal<typeof import('@/features/governance/api')>()
  return {
    ...real,
    governanceApi: {
      ...real.governanceApi,
      listApprovals: approvalsMock,
      decide: decideMock,
    },
  }
})

// The sessions list's Needs you group: none waits unless a test says so.
// Whether the approvals page opens is the real rule.
vi.mock('./use-session-rail', async (importOriginal) => ({
  ...(await importOriginal<typeof import('./use-session-rail')>()),
  useSessionRail: () => ({ groups: [] }),
}))

import { NotificationBell } from './notification-bell'
import { placeKey, SENTENCE_ACTIONS } from './bell-events'
import { preferenceStorage } from '@/lib/preference-storage'
import { useModulesStore } from '@/stores/modules'

// The read mark lives in the person's server-kept preferences.
const READ_KEY = 'olivares.notifications.lastSeen'

// What the bell says where it may not read the ledger: who sees recent activity.
const AUDIT_ONLY =
  'Recent activity is shown to people who can read the audit ledger.'

const shown = () => ledger.filter((e) => e.action !== 'audit.read')
const labelOf = (event: { action: string }) => sentences[event.action]!

function Wrapper({ children }: { children: ReactNode }) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return <QueryClientProvider client={qc}>{children}</QueryClientProvider>
}

const mount = () =>
  render(
    <Wrapper>
      <NotificationBell />
    </Wrapper>,
  )

beforeEach(() => {
  identity.activeTenant = 't1'
  identity.principal = { kind: 'user', user_id: 'u-self' }
  identity.can = () => true
  recentMock.mockClear()
  listMock.mockClear()
  approvalsMock.mockReset()
  approvalsMock.mockResolvedValue({ items: [], has_more: false })
  decideMock.mockReset()
  resetLedger()
  // A read mark one test leaves is the next test's: each starts with none.
  preferenceStorage.clear()
  // Every module runs unless a test turns one off.
  useModulesStore.getState().setOff([])
})

describe('NotificationBell', () => {
  it('names its icon on hover as it does to a screen reader', () => {
    mount()
    expect(
      screen.getByRole('button', { name: 'Recent activity' }),
    ).toHaveAttribute('title', 'Recent activity')
  })

  it('closes the popover on tenant switch', async () => {
    identity.principal = { kind: 'token', user_id: 'u-self' }
    const user = userEvent.setup()
    const view = mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    expect(screen.getByRole('link', { name: /view all/i })).toBeVisible()
    identity.activeTenant = 't2'
    view.rerender(
      <Wrapper>
        <NotificationBell />
      </Wrapper>,
    )
    await waitFor(() =>
      expect(screen.queryByRole('link', { name: /view all/i })).toBeNull(),
    )
  })

  it('reaches a work action behind ten internal records within the recent API bound', async () => {
    const items = [
      ...Array.from({ length: 10 }, (_, i) => ({
        ...ledger[i]!,
        id: `internal-${i}`,
        action: 'authorization_decision.record',
      })),
      {
        ...ledger[10]!,
        actor: 'user:u-self',
        action: 'sessions.work.item.create',
      },
    ]
    // The published API accepts 1..50 and falls back to ten for an invalid limit.
    // Real use returned only ten rows for the former request of 100.
    recentMock.mockImplementationOnce(async (params?: { limit?: number }) => ({
      head_seq: 11,
      items: items.slice(
        0,
        params?.limit && params.limit >= 1 && params.limit <= 50
          ? params.limit
          : 10,
      ),
    }))
    mount()
    await userEvent.click(
      screen.getByRole('button', { name: 'Recent activity' }),
    )
    expect(await screen.findByText('You created a work item')).toBeVisible()
  })

  it('asks the engine to leave internal records out of its own scan', async () => {
    // A busy server's last positions hold only internal records: filtered after the
    // read, the bell was empty. The engine filters before it counts.
    mount()
    await userEvent.click(
      screen.getByRole('button', { name: 'Recent activity' }),
    )
    await waitFor(() =>
      expect(recentMock).toHaveBeenCalledWith(
        expect.objectContaining({ exclude_internal: true }),
      ),
    )
    for (const [params] of recentMock.mock.calls) {
      expect(params).toMatchObject({ exclude_internal: true })
    }
  })

  it("shows people's actions, never internal records, and offers no way to include them", async () => {
    recentMock.mockResolvedValueOnce({
      head_seq: 2,
      items: [
        {
          ...ledger[0]!,
          id: 'internal',
          action: 'authorization_decision.record',
        },
        {
          ...ledger[1]!,
          id: 'work',
          actor: 'user:u-self',
          action: 'sessions.work.item.ready',
        },
        // A record with no sentence would show only its own name: it is not a person's action.
        { ...ledger[3]!, id: 'unnamed', action: 'availability.create' },
      ],
    })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    expect(
      await screen.findByText('You marked a work item ready'),
    ).toBeVisible()
    expect(screen.queryByText('Authorization decision record')).toBeNull()
    expect(screen.queryByText('Availability create')).toBeNull()
    expect(screen.queryByRole('checkbox')).toBeNull()
    expect(screen.queryByText(/include internal records/i)).toBeNull()
  })

  it('shows the newest events first, never a ledger read, and never reads the ledger list', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button'))
    const newest = shown().at(-1)!
    await screen.findByText(labelOf(newest))
    const expected = shown().reverse().slice(0, 10).map(labelOf)
    const rendered = screen
      .getAllByText((text) => Object.values(sentences).includes(text))
      .map((node) => node.textContent)
    expect(rendered).toEqual(expected)
    expect(screen.queryByText('audit read')).toBeNull()
    // The audited list appends an audit.read per call: the bell must not poll it.
    expect(listMock).not.toHaveBeenCalled()
  })

  it('offers a retry when recent activity fails instead of claiming it is empty', async () => {
    recentMock.mockRejectedValueOnce(new Error('Unavailable'))
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    await screen.findByRole('alert')
    expect(screen.queryByText('No recent activity.')).not.toBeInTheDocument()
    recentMock.mockResolvedValueOnce({ items: [], head_seq: 0 })
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    await screen.findByText('No recent activity.')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('shows the empty state for an empty ledger', async () => {
    recentMock.mockResolvedValueOnce({ items: [], head_seq: 0 })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button'))
    await screen.findByText(/no recent activity/i)
    expect(screen.queryAllByText('Unread')).toHaveLength(0)
  })

  it('tells each unread event in words and clears them with "Mark all as read"', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    await screen.findByText(labelOf(shown().at(-1)!))
    // Nothing was marked yet: every event is unread, and a screen reader hears it.
    expect(screen.getAllByText('Unread')).toHaveLength(10)
    await user.click(screen.getByRole('button', { name: 'Mark all as read' }))
    expect(screen.queryAllByText('Unread')).toHaveLength(0)
    // The mark is the person's, per organization, up to the newest event read.
    expect(JSON.parse(preferenceStorage.getItem(READ_KEY) ?? '{}')).toEqual({
      t1: shown().at(-1)!.occurred_at,
    })
  })

  it('draws each event as its unread dot, a title, one line naming its place, and its time', async () => {
    // V2: the bell menu is the concept's inbox row, not one sentence.
    const places: Record<string, string> = {
      'workspace.create': 'Workspace',
      'workspace.update': 'Workspace',
      'sessions.work.item.create': 'Sessions',
      'sessions.work.item.ready': 'Sessions',
      'sessions.work.item.complete': 'Sessions',
      'sessions.work.item.block': 'Sessions',
      'sessions.work.item.cancel': 'Sessions',
      'user.invite': 'People',
      'user.invite.accept': 'People',
      'sso.login': 'People',
      'consoleviews.view.create': 'Saved views',
      'audit.checkpoint': 'Ledger',
    }
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    await screen.findByText(labelOf(shown().at(-1)!))
    const newest = shown().slice(-10)
    for (const event of newest) {
      const title = screen.getByText(labelOf(event))
      const row = title.closest('.border-b') as HTMLElement
      // The dot, then the title and its time on one line, then one line under it.
      // Unread is not a call to act: its dot is the text's ink, never orange nor amber.
      expect(row.querySelector('.rounded-full')).toHaveClass('text-text')
      const line = within(row).getByText(places[event.action]!)
      expect(line).not.toBe(title)
      expect(title.contains(line)).toBe(false)
      expect(line).toHaveClass('truncate')
      expect(
        title.compareDocumentPosition(line) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy()
      expect(row.querySelector('time')).toHaveAttribute(
        'dateTime',
        event.occurred_at,
      )
    }
  })

  it('names a place for every event the bell tells', () => {
    for (const action of SENTENCE_ACTIONS)
      expect(placeKey(action), action).not.toBeNull()
  })

  it('tells as unread only what happened after the mark', async () => {
    preferenceStorage.setItem(
      READ_KEY,
      JSON.stringify({ t1: shown().at(-2)!.occurred_at }),
    )
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    await screen.findByText(labelOf(shown().at(-1)!))
    expect(screen.getAllByText('Unread')).toHaveLength(1)
  })

  it('tells every event as unread when the mark cannot be read', async () => {
    preferenceStorage.setItem(READ_KEY, JSON.stringify({ t1: 'x' }))
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    await screen.findByText(labelOf(shown().at(-1)!))
    expect(screen.getAllByText('Unread')).toHaveLength(10)
  })

  it('opens on its panel and names the list before "Mark all as read"', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    // The bell opens on the panel, never on a control: a second Enter changes nothing.
    // The panel carries the bell's name, so a screen reader says what opened.
    expect(
      screen.getByRole('dialog', { name: 'Recent activity' }),
    ).toHaveFocus()
    const mark = await screen.findByRole('button', { name: 'Mark all as read' })
    const heading = screen.getByRole('heading', { name: 'Recent activity' })
    // Heading navigation lands on the list's name, then reaches its action.
    expect(
      heading.compareDocumentPosition(mark) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
  })

  it('opens on its panel when a request waits, never on its Approve', async () => {
    approvalsMock.mockResolvedValue({
      items: [
        {
          id: 'apr-1',
          status: 'pending',
          action: 'killswitch.release',
          reason: 'Release the kill switch',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
          may_decide: true,
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    mount()
    await user.click(
      await screen.findByRole('button', {
        name: 'Recent activity, Needs you',
      }),
    )
    // Approve is the panel's first control: a second Enter must not reach it.
    expect(
      screen.getByRole('dialog', { name: 'Recent activity, Needs you' }),
    ).toHaveFocus()
    expect(
      screen.getByRole('button', { name: 'Approve once' }),
    ).not.toHaveFocus()
  })

  it('gives focus back to the bell on Escape', async () => {
    const user = userEvent.setup()
    mount()
    const bell = screen.getByRole('button', { name: 'Recent activity' })
    await user.click(bell)
    expect(screen.getByRole('dialog')).toHaveFocus()
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await waitFor(() => expect(bell).toHaveFocus())
  })

  it('tells events as sentences, hides routine ones and links an approval to its request', async () => {
    const at = (m: number) =>
      new Date(Date.UTC(2026, 9, 1, 12, m, 0)).toISOString()
    recentMock.mockResolvedValueOnce({
      head_seq: 5,
      items: [
        {
          id: 'e5',
          seq: 5,
          occurred_at: at(5),
          actor: 'user:u-ada',
          actor_kind: 'user',
          action: 'governance.approval.create',
          target_kind: 'governance.approval',
          target_id: 'apr-1',
          prev_hash: '',
          hash: '',
        },
        {
          id: 'e4',
          seq: 4,
          occurred_at: at(4),
          actor: 'user:u-self',
          actor_kind: 'user',
          action: 'auth.login',
          target_kind: '',
          target_id: '',
          prev_hash: '',
          hash: '',
        },
        {
          id: 'e3',
          seq: 3,
          occurred_at: at(3),
          actor: 'user:u-self',
          actor_kind: 'user',
          action: 'sessions.run.launched',
          target_kind: '',
          target_id: '',
          prev_hash: '',
          hash: '',
        },
        {
          id: 'e2',
          seq: 2,
          occurred_at: at(2),
          actor: 'user:u-ada',
          actor_kind: 'user',
          action: 'mcp_gateway.read',
          target_kind: '',
          target_id: '',
          prev_hash: '',
          hash: '',
        },
        {
          id: 'e1',
          seq: 1,
          occurred_at: at(1),
          actor: 'system',
          actor_kind: 'system',
          action: 'audit.checkpoint',
          target_kind: '',
          target_id: '',
          prev_hash: '',
          hash: '',
        },
      ],
    })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button'))
    const approval = await screen.findByText('Ada requested approval')
    expect(approval.closest('a')).toHaveAttribute(
      'href',
      '/permissions?approval=apr-1',
    )
    expect(screen.getByText('You started a session')).toBeInTheDocument()
    expect(screen.getByText('You signed in')).toBeInTheDocument()
    expect(screen.getByText('Audit checkpoint created')).toBeInTheDocument()
    expect(screen.queryByText(/auth login|mcp gateway read/i)).toBeNull()
    expect(screen.queryByText(/system: system|user:u-/)).toBeNull()
  })

  it('opens with the request this person may decide; a refused decision keeps it and the dot', async () => {
    const pending: ApprovalDTO = {
      id: 'apr-1',
      status: 'pending',
      action: 'killswitch.release',
      reason: 'Release the kill switch',
      required_approvals: 1,
      approve_count: 0,
      reject_count: 0,
      escalated: false,
    }
    // The server's read says this reader may decide it; the server still refuses.
    approvalsMock.mockResolvedValue({
      items: [{ ...pending, may_decide: true }],
      has_more: false,
    })
    decideMock.mockRejectedValue(
      new ApiError(403, 'forbidden', 'This decision needs a fresh sign-in'),
    )
    const user = userEvent.setup()
    mount()
    // The dot means something needs the person, and says so to a screen reader.
    await user.click(
      await screen.findByRole('button', {
        name: 'Recent activity, Needs you',
      }),
    )
    const needs = screen.getByRole('heading', { name: 'Needs you' })
    const recent = screen.getByRole('heading', { name: 'Recent activity' })
    expect(
      needs.compareDocumentPosition(recent) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy()
    expect(screen.getByText('Release the kill switch')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeVisible()
    const details = screen.getByRole('link', { name: 'Details' })
    expect(details).toHaveAttribute(
      'href',
      '/permissions?tab=approvals&approval=apr-1',
    )
    // Every request keeps its actions in reach: Needs you is no scroller of its own
    // (a fourth request's buttons hid under one); the popover scrolls as a whole.
    expect(screen.getByRole('region', { name: 'Needs you' })).not.toHaveClass(
      'overflow-y-auto',
    )
    expect(screen.getByRole('dialog')).toHaveClass('overflow-y-auto')
    // The bell opens over a page that keeps its own primary action: no orange here.
    expect(
      screen.getByRole('button', { name: 'Approve once' }),
    ).not.toHaveClass('bg-accent')
    await act(() => new Promise((done) => setTimeout(done, FLAG_ARM_MS + 50)))
    await user.click(screen.getByRole('button', { name: 'Approve once' }))
    await waitFor(() =>
      expect(decideMock).toHaveBeenCalledWith(
        'apr-1',
        { decision: 'approve' },
        expect.objectContaining({ tenant: 't1' }),
      ),
    )
    // Refused: nothing was consumed, the request still waits and the bell still says so.
    expect(
      await screen.findByRole('button', { name: 'Approve once' }),
    ).toBeEnabled()
    expect(
      screen.getByRole('button', { name: 'Recent activity, Needs you' }),
    ).toBeInTheDocument()
  })

  it('links an event only where its page opens for this person', async () => {
    // This person reads the ledger, not the approvals or the sessions page.
    identity.can = (p) =>
      p !== 'governance:identity:read' && p !== 'sessions:live:read'
    recentMock.mockResolvedValueOnce({
      head_seq: 2,
      items: [
        {
          ...ledger[1]!,
          id: 'asked',
          actor: 'user:u-ada',
          action: 'governance.approval.create',
          target_kind: 'governance.approval',
          target_id: 'apr-1',
        },
        { ...ledger[0]!, id: 'failed', action: 'sessions.run.failed' },
      ],
    })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    const asked = await screen.findByText('Ada requested approval')
    expect(asked.closest('a')).toBeNull()
    const failed = screen.getByText('A session failed to start')
    expect(failed.closest('a')).toBeNull()
  })

  it('links no event to a page whose module is off', async () => {
    // The governance module is off here: its approvals page does not open.
    useModulesStore.getState().setOff(['governance'])
    recentMock.mockResolvedValueOnce({
      head_seq: 1,
      items: [
        {
          ...ledger[0]!,
          id: 'asked',
          actor: 'user:u-ada',
          action: 'governance.approval.create',
          target_kind: 'governance.approval',
          target_id: 'apr-1',
        },
      ],
    })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    const asked = await screen.findByText('Ada requested approval')
    expect(asked.closest('a')).toBeNull()
  })

  it('links a session event to the sessions page where it opens', async () => {
    recentMock.mockResolvedValueOnce({
      head_seq: 1,
      items: [{ ...ledger[0]!, id: 'failed', action: 'sessions.run.failed' }],
    })
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    const failed = await screen.findByText('A session failed to start')
    expect(failed.closest('a')).toHaveAttribute('href', '/sessions')
  })

  it("offers a request's details only where the approvals page opens", async () => {
    // This person may decide the request, but the approvals page is not theirs.
    identity.can = (p) => p !== 'governance:identity:read'
    approvalsMock.mockResolvedValue({
      items: [
        {
          id: 'apr-1',
          status: 'pending',
          action: 'killswitch.release',
          reason: 'Release the kill switch',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
          may_decide: true,
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    mount()
    await user.click(
      await screen.findByRole('button', {
        name: 'Recent activity, Needs you',
      }),
    )
    // The request and its decision stay; no door to a page that refuses them.
    expect(screen.getByText('Release the kill switch')).toBeVisible()
    expect(screen.getByRole('button', { name: 'Deny' })).toBeVisible()
    expect(screen.queryByRole('link', { name: 'Details' })).toBeNull()
  })

  it('marks what needs the person with the accent dot', async () => {
    approvalsMock.mockResolvedValue({
      items: [
        {
          id: 'apr-1',
          status: 'pending',
          action: 'killswitch.release',
          reason: 'Release the kill switch',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
          may_decide: true,
        },
      ],
      has_more: false,
    })
    mount()
    const bell = await screen.findByRole('button', {
      name: 'Recent activity, Needs you',
    })
    // Amber says a person is waited for; orange is the one button of the page.
    const dot = bell.querySelector('.rounded-full')!
    expect(dot).toHaveClass('text-warn')
    // It is placed on the bell itself, whatever the size of the button around it.
    expect(dot.parentElement).toHaveClass('relative')
    expect(dot.parentElement!.querySelector('svg')).not.toBeNull()
    expect(dot.parentElement).not.toBe(bell)
  })

  it('links "view all" to the audit ledger', async () => {
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button'))
    const link = await screen.findByRole('link', { name: /view all/i })
    expect(link).toHaveAttribute('href', '/audit')
  })

  it('asks nothing of the ledger for a member and says who sees recent activity', async () => {
    // A member holds no audit:read: the engine refuses them the recent read.
    identity.can = () => false
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    expect(await screen.findByText(AUDIT_ONLY)).toBeVisible()
    expect(recentMock).not.toHaveBeenCalled()
    expect(screen.queryByText(/no recent activity/i)).toBeNull()
    expect(screen.queryByRole('button', { name: /retry/i })).toBeNull()
    // Nothing waits for this person: the bell carries no dot.
    expect(
      screen.getByRole('button', { name: 'Recent activity' }),
    ).toBeInTheDocument()
  })

  it('says who sees recent activity when the engine refuses the read', async () => {
    // The console thought this person could read (permissions changed, a stale session).
    recentMock.mockRejectedValueOnce(
      new ApiError(403, 'forbidden', 'You may not read the audit ledger'),
    )
    const user = userEvent.setup()
    mount()
    await user.click(screen.getByRole('button', { name: 'Recent activity' }))
    expect(await screen.findByText(AUDIT_ONLY)).toBeVisible()
    expect(recentMock).toHaveBeenCalledTimes(1)
    expect(screen.queryByText(/no recent activity/i)).toBeNull()
  })

  it('shows an editor the request they may decide, reads no ledger and offers no "view all"', async () => {
    // An editor holds none of the administrator's reads: the ledger is not theirs.
    identity.can = (p) => !ADMIN_READS.has(p)
    approvalsMock.mockResolvedValue({
      items: [
        {
          id: 'apr-2',
          status: 'pending',
          action: 'killswitch.release',
          reason: 'Release the kill switch',
          required_approvals: 1,
          approve_count: 0,
          reject_count: 0,
          escalated: false,
          may_decide: true,
        },
      ],
      has_more: false,
    })
    const user = userEvent.setup()
    mount()
    await user.click(
      await screen.findByRole('button', {
        name: 'Recent activity, Needs you',
      }),
    )
    expect(screen.getByText('Release the kill switch')).toBeVisible()
    expect(await screen.findByText(AUDIT_ONLY)).toBeVisible()
    expect(recentMock).not.toHaveBeenCalled()
    expect(screen.queryByText(/no recent activity/i)).toBeNull()
    expect(screen.queryByRole('checkbox')).toBeNull()
    expect(screen.queryByRole('link', { name: /view all/i })).toBeNull()
  })
})
