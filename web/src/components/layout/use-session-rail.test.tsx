// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ComponentProps, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useWorkspaceStore } from '@/stores/workspace'
import { useModulesStore } from '@/stores/modules'

const auth = vi.hoisted(() => ({
  permissions: new Set<string>(),
  search: {} as Record<string, string>,
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'rail-tenant',
    principal: { user_id: 'rail-user', superadmin: false },
    isSuperadmin: false,
    can: (permission: string) => auth.permissions.has(permission),
  }),
}))
vi.mock('@tanstack/react-router', async (original) => ({
  ...(await original<typeof import('@tanstack/react-router')>()),
  useRouterState: ({ select }: { select: (state: unknown) => unknown }) =>
    select({ location: { pathname: '/sessions', search: auth.search } }),
  Link: ({
    children,
    to,
    search,
    ...props
  }: ComponentProps<'a'> & {
    to: string
    search?: Record<string, string>
  }) => (
    <a href={search ? `${to}?${new URLSearchParams(search)}` : to} {...props}>
      {children}
    </a>
  ),
}))

import { offeredHandoffsReader } from './offered-handoffs'
import {
  useReadableLive,
  useReadableRuns,
  useSessionRail,
  type SessionRailData,
} from './use-session-rail'
import { RAIL_ROWS_PER_GROUP } from './session-rail-model'

const RUN = {
  run_ref: 'rail-run',
  tenant_id: 'rail-tenant',
  state: 'running',
  name: 'Operated rail session',
  created_at: '2026-10-03T08:00:00Z',
  started_at: '2026-10-03T08:00:00Z',
}
const LIVE = {
  session_ref: 'rail-live',
  live_ref: 'rail-live-ref',
  attribution: 'legacy',
  cc_state: 'active',
  goal: 'Observed rail session',
  first_event_at: '2026-10-03T08:00:00Z',
  last_event_at: '2026-10-03T08:00:00Z',
}

let client: QueryClient
let requests: string[]
let pendingApproval: string | undefined
let replies: Map<string, () => Response | Promise<Response>>
const RUNS = '/v1/m/sessions/runs'
const OBSERVED = '/v1/m/sessions/live'
const HANDOFFS = '/v1/m/sessions/inbox/handoffs'

const HANDOFF = {
  carrier: {
    channel_id: 'rail-channel',
    message_id: 'rail-message',
    delivery_id: 'rail-delivery',
    delivery_version: 1,
  },
  deadline_elapsed: false,
  handoff: {
    id: 'rail-handoff',
    state: 'offered',
    created_at: '2026-10-03T08:00:00Z',
    from: { kind: 'agent', ref: 'rail-agent' },
    to: { kind: 'user', ref: 'user:rail-user' },
  },
  work_item: { id: 'rail-work-item' },
}

function failed(status = 500) {
  return Response.json({ error: 'rail read unavailable' }, { status })
}
function deferredResponse() {
  let finish: (response: Response) => void = () => {
    throw new Error('response gate not initialized')
  }
  const response = new Promise<Response>((resolve) => {
    finish = resolve
  })
  return { response, finish }
}
function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}
function mount() {
  return renderHook(() => useSessionRail(), { wrapper })
}
/** The rows the rail holds, each with the group it sits in. */
function rowsOf(rail: SessionRailData) {
  return rail.groups.flatMap((group) =>
    group.rows.map((row) => ({ group: group.id, ...row })),
  )
}
function titlesOf(rail: SessionRailData) {
  return rowsOf(rail).map((row) => row.title)
}

beforeEach(() => {
  licence.edition = 'engineer'
  requests = []
  auth.permissions = new Set()
  auth.search = {}
  pendingApproval = undefined
  replies = new Map([
    [
      RUNS,
      () =>
        Response.json({
          items: [{ ...RUN, pending_approval_ref: pendingApproval }],
          has_more: false,
        }),
    ],
    [OBSERVED, () => Response.json({ items: [LIVE], has_more: false })],
    [HANDOFFS, () => Response.json({ items: [HANDOFF], has_more: false })],
  ])
  useWorkspaceStore.setState({ activeWorkspace: null })
  useModulesStore.setState({ off: new Set() })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, gcTime: 0 } },
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const path = new URL(String(input), 'http://localhost').pathname
      requests.push(path)
      const reply = replies.get(path)
      if (reply) return reply()
      if (path === '/v1/auth/capabilities') return failed(503)
      throw new Error(`unexpected rail request: ${path}`)
    }),
  )
})

describe('session rail retrieval state', () => {
  // The handoff inbox is Engineer's (features/communications provides its reader): a build
  // without it, as the Community export, asks for no handoff (held below).
  it.each([
    { permission: 'sessions:run:read', path: RUNS },
    { permission: 'sessions:live:read', path: OBSERVED },
    ...(offeredHandoffsReader
      ? [{ permission: 'sessions:delivery:read', path: HANDOFFS }]
      : []),
  ])(
    'reports an enabled source failure without claiming an empty queue ($permission)',
    async ({ permission, path }) => {
      auth.permissions.add(permission)
      if (path === HANDOFFS)
        useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      replies.set(path, () => failed())
      const { result } = mount()
      await waitFor(() => expect(result.current.status.error).toBe(true))
      expect(result.current.status.loading).toBe(false)
      expect(result.current.visible).toBe(true)
      expect(rowsOf(result.current)).toEqual([])
      expect(requests.filter((p) => p.startsWith('/v1/m/sessions/'))).toEqual([
        path,
      ])
    },
  )

  it.skipIf(!offeredHandoffsReader)(
    'offers a handoff-only user their inbox and readable All destination',
    async () => {
      auth.permissions.add('sessions:delivery:read')
      useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      const { result } = mount()
      await waitFor(() => expect(rowsOf(result.current)).toHaveLength(1))
      expect(rowsOf(result.current)[0]).toMatchObject({
        group: 'needsYou',
        kind: 'handoff',
        state: 'need',
        from: 'rail-agent',
        href: '/communications/handoffs?handoff=rail-delivery',
      })
      expect(result.current.allTo).toBe('/communications/handoffs')
      expect(requests.filter((p) => p.startsWith('/v1/m/sessions/'))).toEqual([
        HANDOFFS,
      ])
    },
  )

  // Under a lapsed licence the handoffs page still opens, for the stored offers it shows; none
  // can be answered there, so none waits for the person here and the rail never asks for them.
  it.skipIf(!offeredHandoffsReader)(
    'asks for no handoff where the licence no longer holds them',
    async () => {
      licence.edition = 'community'
      auth.permissions = new Set([
        'sessions:live:read',
        'sessions:delivery:read',
      ])
      useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      const { result } = mount()
      await waitFor(() =>
        expect(titlesOf(result.current)).toEqual(['Observed rail session']),
      )
      expect(requests).not.toContain(HANDOFFS)
    },
  )

  // A build without the handoff feature has no reader (offered-handoffs.ts): the rail asks
  // for no handoff, so a person who may read only handoffs is offered no rail at all.
  it.skipIf(!!offeredHandoffsReader)(
    'asks for no handoff where the build holds none, and offers a handoff-only user no rail',
    async () => {
      auth.permissions.add('sessions:delivery:read')
      useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      const { result } = mount()
      await act(async () => {})
      expect(result.current.visible).toBe(false)
      expect(result.current.status).toEqual({ loading: false, error: false })
      expect(rowsOf(result.current)).toEqual([])
      expect(requests.some((p) => p.startsWith('/v1/m/sessions/'))).toBe(false)
    },
  )

  it.each([
    { failedPath: OBSERVED, kept: 'Operated rail session' },
    { failedPath: RUNS, kept: 'Observed rail session' },
  ])(
    'keeps the other successful source visible alongside a read failure ($failedPath)',
    async ({ failedPath, kept }) => {
      auth.permissions = new Set(['sessions:live:read', 'sessions:run:read'])
      replies.set(failedPath, () => failed())
      const { result } = mount()
      await waitFor(() => {
        expect(result.current.status.error).toBe(true)
        expect(result.current.status.loading).toBe(false)
      })
      expect(titlesOf(result.current)).toEqual([kept])
    },
  )

  it.skipIf(!offeredHandoffsReader)(
    'keeps observed sessions visible when the offered handoff inbox fails',
    async () => {
      auth.permissions = new Set([
        'sessions:live:read',
        'sessions:delivery:read',
      ])
      useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      replies.set(HANDOFFS, () => failed())
      const { result } = mount()
      await waitFor(() => {
        expect(result.current.status.error).toBe(true)
        expect(result.current.status.loading).toBe(false)
      })
      expect(titlesOf(result.current)).toEqual(['Observed rail session'])
    },
  )

  it.skipIf(!!offeredHandoffsReader)(
    'lists the observed sessions alone where the build holds no handoffs',
    async () => {
      auth.permissions = new Set([
        'sessions:live:read',
        'sessions:delivery:read',
      ])
      useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
      const { result } = mount()
      await waitFor(() =>
        expect(titlesOf(result.current)).toEqual(['Observed rail session']),
      )
      expect(result.current.status).toEqual({ loading: false, error: false })
      expect(requests.filter((p) => p.startsWith('/v1/m/sessions/'))).toEqual([
        OBSERVED,
      ])
    },
  )

  it('shows pending operated-run retrieval instead of an empty rail', async () => {
    auth.permissions.add('sessions:run:read')
    const gate = deferredResponse()
    replies.set(RUNS, () => gate.response)
    const { result } = mount()
    await waitFor(() => expect(result.current.status.loading).toBe(true))
    expect(result.current.visible).toBe(true)
    expect(result.current.status.error).toBe(false)
    expect(rowsOf(result.current)).toEqual([])
    await act(async () =>
      gate.finish(Response.json({ items: [RUN], has_more: false })),
    )
    await waitFor(() =>
      expect(titlesOf(result.current)).toEqual(['Operated rail session']),
    )
    expect(result.current.status.loading).toBe(false)
  })

  it('keeps successful operated runs visible while observed sessions are pending', async () => {
    auth.permissions = new Set(['sessions:live:read', 'sessions:run:read'])
    const gate = deferredResponse()
    replies.set(OBSERVED, () => gate.response)
    const { result } = mount()
    await waitFor(() =>
      expect(titlesOf(result.current)).toEqual(['Operated rail session']),
    )
    expect(result.current.status.loading).toBe(true)
    expect(result.current.status.error).toBe(false)
    await act(async () =>
      gate.finish(Response.json({ items: [LIVE], has_more: false })),
    )
    await waitFor(() =>
      expect(titlesOf(result.current).sort()).toEqual([
        'Observed rail session',
        'Operated rail session',
      ]),
    )
    expect(result.current.status.loading).toBe(false)
  })

  it('reports a failed source while another read is still pending', async () => {
    auth.permissions = new Set(['sessions:live:read', 'sessions:run:read'])
    const gate = deferredResponse()
    replies.set(OBSERVED, () => failed())
    replies.set(RUNS, () => gate.response)
    const { result } = mount()
    await waitFor(() => expect(result.current.status.error).toBe(true))
    expect(result.current.status.loading).toBe(true)
    await act(async () =>
      gate.finish(Response.json({ items: [RUN], has_more: false })),
    )
    await waitFor(() =>
      expect(titlesOf(result.current)).toEqual(['Operated rail session']),
    )
    expect(result.current.status).toEqual({ loading: false, error: true })
  })

  it('removes a cached source after a refused refresh and restores it only after a fresh successful read', async () => {
    auth.permissions = new Set(['sessions:live:read', 'sessions:run:read'])
    const { result } = mount()
    await waitFor(() => expect(titlesOf(result.current)).toHaveLength(2))
    replies.set(RUNS, () => failed(403))
    await act(async () => {
      await client.invalidateQueries({
        predicate: (query) => query.queryKey.includes('shell-rail'),
      })
    })
    await waitFor(() => expect(result.current.status.error).toBe(true))
    expect(titlesOf(result.current)).toEqual(['Observed rail session'])
    replies.set(RUNS, () => Response.json({ items: [RUN], has_more: false }))
    await act(async () => {
      await client.invalidateQueries({
        predicate: (query) => query.queryKey.includes('shell-rail'),
      })
    })
    await waitFor(() => expect(titlesOf(result.current)).toHaveLength(2))
    expect(result.current.status.error).toBe(false)
  })
})
afterEach(() => {
  client.clear()
  vi.unstubAllGlobals()
})

describe('session rail read authority', () => {
  it('offers no rail and makes no protected read without source authority', async () => {
    const { result } = mount()
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(result.current.visible).toBe(false)
    expect(rowsOf(result.current)).toEqual([])
    expect(requests).toEqual([])
  })

  it('offers run-only users their operated session and an allowed All destination without asking for live sessions', async () => {
    auth.permissions.add('sessions:run:read')
    const { result } = mount()
    await waitFor(() => expect(rowsOf(result.current)).toHaveLength(1))
    expect(rowsOf(result.current)[0]).toMatchObject({
      group: 'working',
      title: 'Operated rail session',
      href: '/sessions?session=run%3Arail-run',
    })
    expect(result.current.allTo).toBe('/sessions')
    expect(result.current.sessionCounts).toMatchObject({ live: 1, needsYou: 0 })
    expect(requests).toEqual(['/v1/m/sessions/runs'])
  })

  // A person's own folder lives in a directory named by their account's id; «My files» is
  // its name. The sidebar reads the folders' names where the person may read folders, and
  // its row never paints that id.
  it('calls a run in the person’s own folder by the folder’s name, never the directory’s id', async () => {
    auth.permissions.add('sessions:run:read')
    auth.permissions.add('sessions:workspace:read')
    const home = '/var/lib/olivares/personal/tenant-1/rail-user'
    replies.set(RUNS, () =>
      Response.json({
        items: [
          {
            ...RUN,
            name: undefined,
            provider_driver: 'claude',
            workspace_ref: 'ws-personal',
            workspace_path: home,
          },
        ],
        has_more: false,
      }),
    )
    replies.set('/v1/m/sessions/workspaces/ws-personal', () =>
      Response.json({
        workspace_ref: 'ws-personal',
        name: 'My files',
        personal: true,
        root_path: home,
        mount_mode: 'rw',
        max_read_bytes: 0,
        dlp_mode: 'off',
        state: 'active',
      }),
    )
    const { result } = mount()
    await waitFor(() =>
      expect(titlesOf(result.current)).toEqual(['Claude Code \u00b7 My files']),
    )
    expect(JSON.stringify(rowsOf(result.current))).not.toContain('rail-user')
    // The one folder the row names, never the whole folder list.
    expect(requests).toContain('/v1/m/sessions/workspaces/ws-personal')
    expect(requests).not.toContain('/v1/m/sessions/workspaces')
  })

  // The rail is on every page: it reads the folders of the rows it draws, under the cap,
  // and not those of every run the engine returned.
  it('reads only the folders of the rows it draws', async () => {
    auth.permissions.add('sessions:run:read')
    auth.permissions.add('sessions:workspace:read')
    const runs = Array.from({ length: 12 }, (_, i) => ({
      ...RUN,
      run_ref: `rail-run-${i}`,
      name: undefined,
      provider_driver: 'claude',
      workspace_ref: `ws-${i}`,
      workspace_path: `/srv/work/f${i}`,
    }))
    replies.set(RUNS, () => Response.json({ items: runs, has_more: false }))
    for (let i = 0; i < 12; i++)
      replies.set(`/v1/m/sessions/workspaces/ws-${i}`, () =>
        Response.json({
          workspace_ref: `ws-${i}`,
          name: `Folder ${i}`,
          root_path: `/srv/work/f${i}`,
          mount_mode: 'rw',
          max_read_bytes: 0,
          dlp_mode: 'off',
          state: 'active',
        }),
      )
    const { result } = mount()
    // Every drawn row is named once its folder's name is read.
    await waitFor(() => {
      const titles = titlesOf(result.current)
      expect(titles).toHaveLength(RAIL_ROWS_PER_GROUP)
      expect(titles.every((t) => /\u00b7 Folder \d+$/.test(t ?? ''))).toBe(true)
    })
    const folderReads = requests.filter((p) =>
      p.startsWith('/v1/m/sessions/workspaces/'),
    )
    expect(rowsOf(result.current)).toHaveLength(RAIL_ROWS_PER_GROUP)
    expect(new Set(folderReads).size).toBe(RAIL_ROWS_PER_GROUP)
  })

  it('keeps a snoozed session where the command menu searches, out of the counts and the notifications', async () => {
    auth.permissions.add('sessions:run:read')
    replies.set(RUNS, () =>
      Response.json({
        items: [
          {
            ...RUN,
            pending_approval_ref: 'approval-needed',
            snoozed_until: '2030-01-02T09:00:00Z',
          },
        ],
        has_more: false,
      }),
    )
    const { result } = mount()
    await waitFor(() => expect(rowsOf(result.current)).toHaveLength(1))
    // What `command-menu.tsx` searches: every group's session rows.
    expect(rowsOf(result.current)[0]).toMatchObject({
      group: 'snoozed',
      kind: 'session',
      title: 'Operated rail session',
    })
    expect(result.current.sessionCounts).toMatchObject({ live: 0, needsYou: 0 })
    // A snooze hides the row, never the agent: it still waits, so Stop all stays offered.
    expect(result.current.sessionCounts.active).toBe(1)
    expect(result.current.attention).toEqual([])
  })

  it('counts as open only what the list shows, and every alive session for Stop all', async () => {
    auth.permissions.add('sessions:run:read')
    replies.set(RUNS, () =>
      Response.json({
        items: [
          RUN,
          {
            ...RUN,
            run_ref: 'rail-archived',
            archived_at: '2026-10-03T09:00:00Z',
          },
          {
            ...RUN,
            run_ref: 'rail-snoozed',
            snoozed_until: '2030-01-02T09:00:00Z',
          },
          { ...RUN, run_ref: 'rail-ended', state: 'completed' },
        ],
        has_more: false,
      }),
    )
    const { result } = mount()
    await waitFor(() => expect(result.current.sessionCounts.running).toBe(3))
    expect(result.current.sessionCounts).toMatchObject({ running: 3, open: 1 })
  })

  it('lists, counts and announces only the person’s own sessions, and counts everybody’s for Stop all', async () => {
    auth.permissions.add('sessions:run:read')
    const by = (user_id: string) => ({ acts_for: { kind: 'user', user_id } })
    replies.set(RUNS, () =>
      Response.json({
        items: [
          { ...RUN, ...by('rail-user') },
          {
            ...RUN,
            ...by('another'),
            run_ref: 'rail-theirs',
            name: 'Their session',
            pending_approval_ref: 'approval-theirs',
          },
        ],
        has_more: false,
      }),
    )
    const { result } = mount()
    await waitFor(() =>
      expect(titlesOf(result.current)).toEqual(['Operated rail session']),
    )
    expect(result.current.sessionCounts).toEqual({
      live: 1,
      needsYou: 0,
      open: 1,
      // Stop all ends both.
      active: 2,
      running: 2,
    })
    expect(result.current.attention.map((s) => s.name)).toEqual([
      'Operated rail session',
    ])
    // A page that shows everybody's has them from the same read.
    const asked = requests.length
    const page = renderHook(() => useReadableRuns(), { wrapper })
    expect(
      page.result.current.runs.data?.items.map((run) => run.run_ref),
    ).toEqual(['rail-run', 'rail-theirs'])
    expect(requests).toHaveLength(asked)
  })

  it('offers live-only users their observed session without asking for operated runs', async () => {
    auth.permissions.add('sessions:live:read')
    const { result } = mount()
    await waitFor(() => expect(rowsOf(result.current)).toHaveLength(1))
    expect(rowsOf(result.current)[0]).toMatchObject({
      group: 'working',
      title: 'Observed rail session',
      href: '/sessions?session=sess%3Arail-live',
    })
    expect(result.current.allTo).toBe('/sessions')
    // A page that shows the observed ones has them from the same read.
    const page = renderHook(() => useReadableLive(), { wrapper })
    expect(
      page.result.current.live.data?.items.map((live) => live.session_ref),
    ).toEqual(['rail-live'])
    expect(requests).toEqual(['/v1/m/sessions/live'])
  })

  it('removes cached run rows on permission withdrawal and does not refetch a run opened afterward', async () => {
    auth.permissions = new Set(['sessions:live:read', 'sessions:run:read'])
    const { result, rerender } = mount()
    await waitFor(() => expect(titlesOf(result.current)).toHaveLength(2))
    expect(rowsOf(result.current).map((row) => row.group)).toEqual([
      'working',
      'working',
    ])
    const reads = requests.filter((p) => p.endsWith('/runs')).length
    act(() => {
      auth.permissions.delete('sessions:run:read')
      auth.search = { session: 'run:unreadable' }
    })
    rerender()
    // A refetch of the withdrawn source would be in flight here: let it settle first.
    await waitFor(() => expect(client.isFetching()).toBe(0))
    expect(titlesOf(result.current)).toEqual(['Observed rail session'])
    expect(requests.filter((p) => p.endsWith('/runs'))).toHaveLength(reads)
  })

  it.each([
    { permissions: [], href: '/sessions?session=run%3Arail-run' },
    {
      permissions: ['governance:identity:read'],
      href: '/sessions?session=run%3Arail-run',
    },
    {
      permissions: ['governance:approval:read'],
      href: '/sessions?session=run%3Arail-run',
    },
    {
      permissions: ['governance:identity:read', 'governance:approval:read'],
      href: '/permissions?tab=approvals&approval=approval-needed',
    },
  ])(
    'requires page and approval authority before opening a pending approval ($permissions)',
    async ({ permissions, href }) => {
      auth.permissions.add('sessions:run:read')
      for (const permission of permissions) auth.permissions.add(permission)
      pendingApproval = 'approval-needed'
      const { result } = mount()
      await waitFor(() => expect(rowsOf(result.current)).toHaveLength(1))
      expect(rowsOf(result.current)[0]).toMatchObject({
        group: 'needsYou',
        title: 'Operated rail session',
        href,
      })
      expect(result.current.sessionCounts).toMatchObject({
        live: 1,
        needsYou: 1,
      })
      expect(requests).toEqual(['/v1/m/sessions/runs'])
    },
  )
})

// Keep the real left navigation + query hook + HTTP client together for the count oracle.
vi.mock('./scope-switcher', () => ({ ScopeSwitcher: () => null }))
const licence = vi.hoisted(() => ({ edition: 'engineer' }))
vi.mock('@/lib/hooks/use-server-info', () => ({
  useServerInfo: () => ({
    isSuccess: true,
    data: {
      version: '1.0',
      engine: 'sqlite',
      setup_required: false,
      edition: 'enterprise',
      licensed_edition: licence.edition,
      license: { status: 'valid', licensee: 'Test organization' },
    },
  }),
}))
import { TooltipProvider } from '@/components/ui/tooltip'
import { Sidebar } from './sidebar'
/** The Sessions place in the left navigation: these cases are about its count and attention. */
function sessionsPin() {
  return within(
    screen.getByRole('navigation', { name: 'Main navigation' }),
  ).getByRole('link', { name: /Sessions/ })
}
function counts() {
  return render(
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <Sidebar />
      </TooltipProvider>
    </QueryClientProvider>,
  )
}
it('counts no offered handoff among the sessions that need the person', async () => {
  auth.permissions = new Set([
    'sessions:run:read',
    'sessions:live:read',
    'sessions:delivery:read',
  ])
  useWorkspaceStore.setState({ activeWorkspace: 'rail-workspace' })
  replies.set(OBSERVED, () => Response.json({ items: [], has_more: false }))
  counts()
  await screen.findByRole('link', { name: /^Operated rail session/ })
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(sessionsPin().querySelector('[data-slot="count-badge"]')).toBeNull()
})
it.each([
  ['the left navigation', RUNS],
  ['the left navigation', OBSERVED],
] as const)(
  'reads later pages in %s from %s, including attention beyond the first thirty',
  async (_bar, path) => {
    auth.permissions.add(
      path === RUNS ? 'sessions:run:read' : 'sessions:live:read',
    )
    auth.permissions.add('sessions:live:read')
    const pages: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = new URL(String(input), 'http://localhost')
        if (url.pathname !== path)
          return Response.json({ items: [], has_more: false })
        pages.push(url.searchParams.get('cursor') ?? '')
        const later = url.searchParams.has('cursor')
        const items = Array.from({ length: later ? 5 : 30 }, (_, i) =>
          path === RUNS
            ? {
                ...RUN,
                run_ref: `run-${later ? 30 + i : i}`,
                state: later && i === 4 ? 'waiting_approval' : 'running',
              }
            : {
                ...LIVE,
                session_ref: `live-${later ? 30 + i : i}`,
                live_ref: `ref-${later ? 30 + i : i}`,
                cc_state: later && i === 4 ? 'silent_evasion' : 'active',
              },
        )
        return Response.json({
          items,
          has_more: !later,
          cursor: later ? undefined : 'next-page',
        })
      }),
    )
    counts()
    await waitFor(() =>
      expect(
        sessionsPin().querySelector('[data-slot="count-badge"].text-warn'),
      ).toHaveTextContent(/^1$/),
    )
    // Five rows, and the rest by their number.
    screen.getByRole('link', { name: /^30 more\s*, See all 35 sessions$/ })
    expect(pages).toEqual(['', 'next-page'])
  },
)
