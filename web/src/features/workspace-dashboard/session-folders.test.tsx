// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Issue: the Workspace page showed only the organization workspace. The folders
// sessions work in are registered by the sessions module; the page lists them and says
// how they differ from the workspace, where Sessions opens them.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { agentOpsApi } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { useModulesStore } from '@/stores/modules'
import { useWorkspaceStore } from '@/stores/workspace'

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

vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    workspaceDashboardApi: {
      summary: () =>
        Promise.resolve({
          id: 'w1',
          name: 'Default',
          slug: 'default',
          is_default: true,
          agent_count: 0,
          session_count: 0,
          resource_count: 0,
          group_count: 0,
        }),
      agents: () => Promise.resolve({ items: [], has_more: false }),
      groups: () => Promise.resolve({ items: [], has_more: false }),
      contents: () => Promise.resolve({ workspace_id: 'w1', kinds: [] }),
    },
  }
})

const { WorkspaceDashboardView } = await import('./workspace-dashboard-view')

const folder = (
  ref: string,
  name: string | undefined,
  path: string,
): WorkspaceDTO => ({
  workspace_ref: ref,
  name,
  root_path: path,
  mount_mode: 'rw',
  max_read_bytes: 0,
  dlp_mode: 'label',
  state: 'active',
})

function folders(items: WorkspaceDTO[], has_more = false) {
  return vi
    .spyOn(agentOpsApi, 'listWorkspaces')
    .mockResolvedValue({ items, has_more })
}

function show() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <WorkspaceDashboardView />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.restoreAllMocks()
  useWorkspaceStore.getState().clear()
  granted.clear()
  granted.add('sessions:run:read')
  granted.add('sessions:workspace:read')
})

afterEach(() => useModulesStore.getState().setOff([]))

describe('session folders on the Workspace page', () => {
  it('lists the folders sessions use, beside the organization workspace', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    const read = folders([
      folder('ws_1', 'payments-api', '/srv/work/payments-api'),
      folder('ws_2', undefined, '/srv/work/web-app'),
    ])
    show()
    expect(
      await screen.findByRole('heading', { name: 'Session folders' }),
    ).toBeVisible()
    expect(
      await screen.findByRole('row', {
        name: /^payments-api \/srv\/work\/payments-api/,
      }),
    ).toBeVisible()
    // A folder registered without a name shows the last segment of its path.
    expect(
      screen.getByRole('row', { name: /^web-app \/srv\/work\/web-app/ }),
    ).toBeVisible()
    expect(read).toHaveBeenCalledWith(
      expect.objectContaining({ state: 'active' }),
      expect.objectContaining({ tenant: 't1' }),
    )
    // A reader of folders is not offered to manage them: that is Files, for an
    // administrator of folders.
    expect(screen.queryByRole('link', { name: 'Manage folders' })).toBeNull()
    expect(screen.getByText(/separate from workspaces/)).toBeVisible()
  })

  it('focuses the folder filter on entry, so typing finds a folder and one click opens it', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders([
      folder('ws_1', 'payments-api', '/srv/work/payments-api'),
      folder('ws_2', undefined, '/srv/work/web-app'),
    ])
    const user = userEvent.setup()
    show()
    const find = await screen.findByRole('searchbox', { name: 'Find a folder' })
    expect(find).toHaveFocus()
    await screen.findByRole('row', { name: /^payments-api / })
    // By name or by path, accents and case aside.
    await user.keyboard('WEB')
    expect(screen.queryByRole('row', { name: /^payments-api / })).toBeNull()
    expect(screen.getByRole('row', { name: /^web-app / })).toBeVisible()
    await user.clear(find)
    await user.type(find, 'srv/work/pay')
    expect(screen.getByRole('row', { name: /^payments-api / })).toBeVisible()
    expect(screen.queryByRole('row', { name: /^web-app / })).toBeNull()
    // The second click: the folder's wiki opens beside the list.
    await user.click(
      screen.getByRole('button', { name: 'Open wiki for payments-api' }),
    )
    expect(
      await screen.findByRole('dialog', { name: 'payments-api' }),
    ).toBeVisible()
  })

  // An administrator's listing holds the «My files» of the people who left, to manage in
  // Settings › Folders: the page lists only the folders whose files are the person's, so no Wiki opens
  // on one whose files they may not read.
  it("lists the person's own «My files» and no other person's", async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    const home = (ref: string, owner: string, own: boolean): WorkspaceDTO => ({
      ...folder(ref, 'My files', `/data/files/${ref}`),
      owner_name: owner,
      personal: true,
      personal_kind: own ? 'own' : 'other',
      access: own ? 'work' : 'manage',
    })
    folders([
      home('olivia', 'Olivia Hayes', false),
      { ...folder('ws_lab', 'lab', '/srv/lab'), access: 'read' },
      home('emma', 'Emma Carter', true),
    ])
    show()
    expect(
      await screen.findByRole('row', { name: /^lab \/srv\/lab/ }),
    ).toBeVisible()
    expect(
      screen
        .getAllByRole('row', { name: /^My files / })
        .map((r) => r.textContent),
    ).toEqual([expect.stringContaining('/data/files/emma')])
    expect(screen.queryByText('/data/files/olivia')).toBeNull()
    expect(
      screen.getAllByRole('button', { name: /^Open wiki for / }),
    ).toHaveLength(2)
  })

  it("goes on in Files when the first folders listed are all other people's", async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders(
      [
        {
          ...folder('olivia', 'My files', '/data/files/olivia'),
          owner_name: 'Olivia Hayes',
          personal: true,
          personal_kind: 'other',
          access: 'manage',
        },
      ],
      true,
    )
    show()
    expect(
      await screen.findByRole('link', { name: 'Show more' }),
    ).toHaveAttribute('href', '/workspace')
    expect(screen.queryByText(/No session folders yet/)).toBeNull()
    expect(screen.queryByRole('row', { name: /^My files / })).toBeNull()
  })

  it('tells two folders of one name apart: by the path in the row, and in its Wiki', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders([
      folder('ws_fin', 'reports', '/srv/finance/reports'),
      folder('ws_legal', 'reports', '/srv/legal/reports'),
    ])
    show()
    expect(
      await screen.findByRole('row', {
        name: /^reports \/srv\/finance\/reports/,
      }),
    ).toBeVisible()
    expect(
      screen.getByRole('button', {
        name: 'Open wiki for reports · /srv/legal/reports',
      }),
    ).toBeVisible()
  })

  it('says when no folder matches the filter, not that there are none', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders([folder('ws_1', 'payments-api', '/srv/work/payments-api')])
    const user = userEvent.setup()
    show()
    await screen.findByRole('row', { name: /^payments-api / })
    await user.type(
      screen.getByRole('searchbox', { name: 'Find a folder' }),
      'nothing-like-it',
    )
    expect(
      screen.getByText('No folder matches “nothing-like-it”.'),
    ).toBeVisible()
    expect(screen.queryByText(/No session folders yet/)).toBeNull()
  })

  it('shows them on the selection page too, when no workspace is chosen', async () => {
    folders([folder('ws_1', 'payments-api', '/srv/work/payments-api')])
    show()
    expect(await screen.findByText('No workspace selected')).toBeVisible()
    expect(
      await screen.findByRole('row', {
        name: /^payments-api \/srv\/work\/payments-api/,
      }),
    ).toBeVisible()
  })

  it('says where a folder comes from when none is registered yet', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders([])
    show()
    expect(await screen.findByText(/No session folders yet/)).toBeVisible()
  })

  it('ends a list cut short with Show more, which goes on in Files', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    folders([folder('ws_1', 'a', '/srv/a')], true)
    show()
    expect(
      await screen.findByRole('link', { name: 'Show more' }),
    ).toHaveAttribute('href', '/workspace')
  })

  it('goes on in Files for a reader of folders who may not read runs', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    granted.delete('sessions:run:read')
    folders([folder('ws_1', 'a', '/srv/a')], true)
    show()
    expect(
      await screen.findByRole('link', { name: 'Show more' }),
    ).toHaveAttribute('href', '/workspace')
  })

  it('says it is reading them, not that there are none', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockReturnValue(
      new Promise(() => {}),
    )
    show()
    expect(await screen.findByText('Reading session folders…')).toBeVisible()
    expect(screen.queryByText(/No session folders yet/)).toBeNull()
  })

  it('says it cannot read them, not that there are none', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockRejectedValue(
      new Error('offline'),
    )
    show()
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Session folders are unavailable.',
    )
    expect(screen.queryByText(/No session folders yet/)).toBeNull()
  })

  it('offers Retry on a failed read, as the small page inside its section', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    const list = vi
      .spyOn(agentOpsApi, 'listWorkspaces')
      .mockRejectedValue(new Error('offline'))
    show()
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveClass('py-8')
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
    await vi.waitFor(() => expect(list).toHaveBeenCalledTimes(2))
  })

  it('reads as skeleton rows with a status for a screen reader', () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    vi.spyOn(agentOpsApi, 'listWorkspaces').mockReturnValue(
      new Promise(() => {}),
    )
    show()
    const loading = document.querySelector(
      '[data-slot="state-block"][data-state="loading"]',
    )
    expect(loading).toHaveAttribute('role', 'status')
    expect(loading).toHaveTextContent('Reading session folders…')
  })

  // THE MUTATION: drop the gate. A principal who cannot read folders, or an install with the
  // sessions module off, would send a read the engine refuses and see an error panel.
  describe.each([
    [
      'the sessions module is off',
      () => useModulesStore.getState().setOff(['sessions']),
    ],
    [
      'the principal cannot read folders',
      () => granted.delete('sessions:workspace:read'),
    ],
  ])('when %s', (_, deny) => {
    it('offers no folders and reads none', async () => {
      useWorkspaceStore.getState().setActiveWorkspace('w1')
      deny()
      const read = folders([folder('ws_1', 'a', '/srv/a')])
      show()
      // The overview has rendered: its slug, not the title the "Default" badge repeats.
      await screen.findByText('default')
      expect(screen.queryByText('Session folders')).toBeNull()
      expect(read).not.toHaveBeenCalled()
    })
  })

  // Files is where folders are managed, by an administrator of folders
  // (sessions:workspace:admin); reading runs or observing live sessions does not offer it.
  it.each([
    ['cannot read runs', () => granted.delete('sessions:run:read')],
    [
      'can only observe live sessions',
      () => {
        granted.delete('sessions:run:read')
        granted.add('sessions:live:read')
      },
    ],
  ])(
    'lists the folders without a link when the principal %s',
    async (_, deny) => {
      useWorkspaceStore.getState().setActiveWorkspace('w1')
      deny()
      folders([folder('ws_1', 'a', '/srv/a')])
      show()
      expect(
        await screen.findByRole('row', { name: /^a \/srv\/a/ }),
      ).toBeVisible()
      expect(screen.queryByRole('link', { name: 'Manage folders' })).toBeNull()
    },
  )

  it('offers an administrator of folders to manage them in Files', async () => {
    useWorkspaceStore.getState().setActiveWorkspace('w1')
    granted.add('sessions:workspace:admin')
    folders([folder('ws_1', 'a', '/srv/a')])
    show()
    expect(
      await screen.findByRole('link', { name: 'Manage folders' }),
    ).toHaveAttribute('href', '/workspace')
  })
})
