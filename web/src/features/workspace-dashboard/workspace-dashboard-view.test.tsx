// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// C15-P3 — the last of the 53 console features with no test at all.
//
// The two properties worth pinning are not "it renders": they are the two ways this screen can
// LIE. Without a workspace selected it must request no workspace content, and without a summary
// it must say it does not know instead of printing a zero.
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { http } from '@/lib/api'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { ApiError } from '@/lib/api/errors'
import { useModulesStore } from '@/stores/modules'
import { clientAtEdition } from '@/test/edition-tree'
import { useWorkspaceStore } from '@/stores/workspace'

// The panel renders `<Link>` and jsdom has no router: without this, `useLinkProps` blows up with
// «Cannot read properties of null (reading 'isServer')», which says nothing about the component.
// Degraded to an anchor, as tenant-gate.test.tsx already does.
// The anchor carries `search` in its href, as the router renders it.
vi.mock('@tanstack/react-router', () => ({
  Link: ({
    to,
    search,
    children,
  }: {
    to: string
    search?: Record<string, string>
    children: ReactNode
  }) => (
    <a href={search ? `${to}?${new URLSearchParams(search)}` : to}>
      {children}
    </a>
  ),
  useNavigate: () => () => {},
  useRouterState: () => '/',
}))

const granted = new Set<string>()
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: (permission: string) => granted.has(permission),
  }),
}))

vi.mock('@/features/console/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/console/api')>()
  return {
    ...actual,
    consoleApi: {
      ...actual.consoleApi,
      listWorkspaces: () => Promise.resolve({ items: [], has_more: false }),
    },
  }
})

const summaryMock = vi.fn()
const agentsMock = vi.fn()
const groupsMock = vi.fn()
const contentsMock = vi.fn()
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    workspaceDashboardApi: {
      summary: (...a: unknown[]) => summaryMock(...a),
      agents: (...a: unknown[]) => agentsMock(...a),
      contents: (...a: unknown[]) => contentsMock(...a),
    },
  }
})

const { WorkspaceDashboardView } = await import('./workspace-dashboard-view')

function show(edition: 'business' | 'engineer' | 'pending' = 'business') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  if (edition !== 'pending') clientAtEdition(edition, qc)
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceDashboardView />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  useWorkspaceStore.getState().clear()
  summaryMock.mockReset().mockResolvedValue({
    id: 'w1',
    name: 'Engineering',
    slug: 'eng',
    is_default: true,
    agent_count: 7,
    session_count: 3,
    resource_count: 11,
    group_count: 2,
  })
  agentsMock.mockReset().mockResolvedValue({ items: [], has_more: false })
  groupsMock.mockReset().mockResolvedValue({ items: [], has_more: false })
  granted.clear()
  granted.add('inventory:catalog:read')
  granted.add('agent:read')
  const get = http.get
  vi.spyOn(http, 'get').mockImplementation((path, opts) => {
    if (path === '/v1/agent-groups') return groupsMock(opts?.query)
    return get(path, opts)
  })
  contentsMock.mockReset().mockResolvedValue({
    workspace_id: 'w1',
    kinds: [{ kind: 'core.agent', count: 7, capped: false }],
  })
})

afterEach(() => {
  vi.restoreAllMocks()
  useModulesStore.getState().setOff([])
})

describe('WorkspaceDashboardView', () => {
  /**
   * THE CONTROL: with NO workspace selected the view reads no workspace content.
   * The authorized workspace catalog is still available for explicit selection.
   *
   * THE MUTATION: move the guard below the queries — the screen still renders, and the three
   * reads go out with an empty workspace id. That is a request the engine answers 400 for, on
   * every mount, and it looks like a broken panel rather than a screen waiting for a choice.
   *
   * THE NON-FIRING DIRECTION is the next case: with a workspace the reads MUST happen, so a
   * view that never queried would satisfy this one and fail that.
   */
  it('does not read workspace content until a workspace is chosen', async () => {
    show()
    expect(
      await screen.findByText(/Select a workspace in the navigation rail/i),
    ).toBeInTheDocument()
    expect(summaryMock).not.toHaveBeenCalled()
    expect(agentsMock).not.toHaveBeenCalled()
    expect(groupsMock).not.toHaveBeenCalled()
  })

  it.each(['pending', 'revoked'] as const)(
    'withholds the group count and list when the licence or permission is %s',
    async (state) => {
      if (state === 'revoked') granted.delete('agent:read')
      useWorkspaceStore.getState().setActiveWorkspace('w1')
      show(state === 'pending' ? 'pending' : 'business')
      await screen.findByText('7')
      expect(screen.queryByRole('heading', { name: 'Agent groups' })).toBeNull()
      expect(screen.queryByText('2')).toBeNull()
      expect(groupsMock).not.toHaveBeenCalled()
    },
  )

  // The links to Inventory (EDITIONS M3: the next action without a workspace, the agents
  // preview's Show more, the overview's inventory actions) are tested with that page, in
  // features/inventory/workspace-dashboard-actions.test.tsx.

  it('reads the three sources once a workspace is chosen', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    show()
    await waitFor(() => expect(summaryMock).toHaveBeenCalledWith('w1'))
    expect(agentsMock).toHaveBeenCalledWith('w1')
    if (HOLDS_EDITION_FOLDERS)
      await waitFor(() =>
        expect(groupsMock).toHaveBeenCalledWith({
          workspace_id: 'w1',
          limit: 10,
        }),
      )
    else {
      expect(groupsMock).not.toHaveBeenCalled()
      expect(screen.queryByRole('heading', { name: 'Agent groups' })).toBeNull()
      expect(screen.queryByText('2')).toBeNull()
    }
    expect(await screen.findByText('7')).toBeInTheDocument()
  })

  // The engine's record kinds ("Sessions claim", "Sessions work outbox") are operator detail,
  // read in the Estate view. This screen is for what a person owns: even an admin never sees them.
  it('does not list the engine record kinds, even to an admin', async () => {
    granted.add('tenant:admin')
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    show()
    expect(await screen.findByText('7')).toBeInTheDocument()
    expect(
      screen.queryByRole('region', { name: 'Workspace contents' }),
    ).not.toBeInTheDocument()
    expect(contentsMock).not.toHaveBeenCalled()
  })

  /**
   * THE CONTROL: without a summary the tiles say "—", NOT zero.
   *
   * This is the difference between "I do not know" and "there are none", and printing a zero
   * for the first is the same class of defect this repository keeps closing elsewhere: a screen
   * that answers a question it could not observe. An operator reading "0 agents" on a workspace
   * that has seven acts on it.
   *
   * THE MUTATION: `value={formatInt(s?.agent_count ?? 0)}`. The tiles read 0 and this fires.
   */
  it('says it does not know, rather than printing a zero', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    summaryMock.mockRejectedValue(new Error('unavailable'))
    show()
    await waitFor(() =>
      expect(screen.getAllByText('—').length).toBeGreaterThan(0),
    )
    expect(screen.queryByText('0')).not.toBeInTheDocument()
  })

  it('says a list is loading as skeleton rows, never an empty table', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    agentsMock.mockReturnValue(new Promise(() => {}))
    groupsMock.mockReturnValue(new Promise(() => {}))
    show()
    for (const name of HOLDS_EDITION_FOLDERS
      ? ['Agents in workspace', 'Agent groups']
      : ['Agents in workspace']) {
      const section = (await screen.findByRole('heading', { name })).closest(
        'section',
      ) as HTMLElement
      const block = section.querySelector(
        '[data-slot="state-block"][data-state="loading"]',
      )
      expect(block).toHaveAttribute('role', 'status')
      expect(block).toHaveTextContent('Loading…')
    }
    expect(screen.queryByRole('table')).toBeNull()
  })

  it('says the agents could not be read, with Retry, instead of an empty table', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    agentsMock.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
    show()
    const failure = await screen.findByText(
      'The agents of this workspace could not be read.',
    )
    const state = failure.closest('[role="alert"]') as HTMLElement
    // Inside its section: the small page.
    expect(state).toHaveClass('py-8')
    expect(screen.queryByText('No agents in this workspace yet.')).toBeNull()
    expect(screen.queryByRole('table')).toBeNull()
    await userEvent.click(within(state).getByRole('button', { name: 'Retry' }))
    await waitFor(() => expect(agentsMock).toHaveBeenCalledTimes(2))
  })

  it('says the agent groups could not be read, with Retry', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    groupsMock.mockRejectedValue(new ApiError(503, 'unavailable', 'down'))
    show()
    if (!HOLDS_EDITION_FOLDERS) {
      await screen.findByText('7')
      expect(groupsMock).not.toHaveBeenCalled()
      expect(screen.queryByRole('heading', { name: 'Agent groups' })).toBeNull()
      return
    }
    const failure = await screen.findByText(
      'The agent groups of this workspace could not be read.',
    )
    const state = failure.closest('[role="alert"]') as HTMLElement
    expect(within(state).getByRole('button', { name: 'Retry' })).toBeVisible()
    expect(
      screen.queryByText('No agent groups in this workspace yet.'),
    ).toBeNull()
  })

  it('ends the groups preview with Show more when has_more is true', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    groupsMock.mockResolvedValue({
      items: Array.from({ length: 6 }, (_, i) => ({
        id: `group-${i}`,
        name: `Group ${i}`,
        slug: `group-${i}`,
        status: 'active',
      })),
      has_more: true,
    })
    show()
    if (!HOLDS_EDITION_FOLDERS) {
      await screen.findByText('7')
      expect(groupsMock).not.toHaveBeenCalled()
      expect(screen.queryByRole('heading', { name: 'Agent groups' })).toBeNull()
      return
    }
    expect(
      await screen.findByRole('link', { name: 'Show more' }),
    ).toHaveAttribute('href', '/console?tab=scopes')
  })

  it('keeps eleven complete rows when has_more is false instead of silently slicing to ten', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    agentsMock.mockResolvedValue({
      items: Array.from({ length: 11 }, (_, i) => ({
        id: `agent-${i}`,
        name: `Agent ${i}`,
        kind: 'assistant',
        status: 'active',
      })),
      has_more: false,
    })
    show()
    expect(await screen.findByText('Agent 10')).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'Show more' }),
    ).not.toBeInTheDocument()
  })

  /**
   * THE CONTROL: a page link to Inventory is offered only where Inventory opens. A
   * fresh install runs without the inventory module, and /inventory then shows only the
   * not-enabled notice, so these actions led nowhere.
   *
   * THE MUTATION: drop the `navigable(INVENTORY_VIEW)` gate. The three /inventory links come
   * back and both cases fire.
   */
  describe.each([
    [
      'the inventory module is off',
      () => useModulesStore.getState().setOff(['inventory']),
    ],
    [
      'the principal cannot read the inventory',
      () => granted.delete('inventory:catalog:read'),
    ],
  ])('when %s', (_, close) => {
    it('offers no inventory action on the selection page', async () => {
      close()
      show()
      expect(
        await screen.findByText(/Select a workspace in the navigation rail/i),
      ).toBeInTheDocument()
      expect(screen.queryByText(/inventory/i)).not.toBeInTheDocument()
      expect(screen.queryByRole('link')).not.toBeInTheDocument()
    })

    it('offers no inventory action on the workspace overview', async () => {
      close()
      useWorkspaceStore.getState().setActiveWorkspace('w1')
      agentsMock.mockResolvedValue({
        items: Array.from({ length: 7 }, (_, i) => ({
          id: `agent-${i}`,
          name: `Agent ${i}`,
          kind: 'assistant',
          status: 'active',
        })),
        has_more: true,
      })
      const page = show()
      expect(await screen.findByText('Agent 6')).toBeVisible()
      expect(
        screen.queryByRole('link', { name: 'Show more' }),
      ).not.toBeInTheDocument()
      // A capped list still says it is not whole, with no link to follow.
      expect(screen.getByText('Not every agent is shown.')).toBeInTheDocument()
      expect(screen.queryByTitle(/View all|inventory/i)).not.toBeInTheDocument()
      expect(
        screen.queryAllByRole('link').map((a) => a.getAttribute('href')),
      ).toEqual(
        HOLDS_EDITION_FOLDERS
          ? ['/console?tab=scopes', '/console?tab=scopes']
          : [],
      )
      page.unmount()

      agentsMock.mockResolvedValue({ items: [], has_more: false })
      show()
      expect(
        await screen.findByText('No agents in this workspace yet.'),
      ).toBeVisible()
      expect(
        screen.queryAllByRole('link').map((a) => a.getAttribute('href')),
      ).toEqual(
        HOLDS_EDITION_FOLDERS
          ? ['/console?tab=scopes', '/console?tab=scopes']
          : [],
      )
    })
  })
})
