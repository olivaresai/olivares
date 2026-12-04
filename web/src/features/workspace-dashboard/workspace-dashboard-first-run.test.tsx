// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { beforeEach, expect, it, vi } from 'vitest'
import { clientAtEdition, HOLDS_EDITION_FOLDERS } from '@/test/edition-tree'
import { useWorkspaceStore } from '@/stores/workspace'
import { WorkspaceDashboardView } from './workspace-dashboard-view'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children }: { to: string; children: ReactNode }) => (
    <a href={to}>{children}</a>
  ),
  useNavigate: () => () => {},
  useRouterState: () => '/',
}))
// The overview reads the department's summary, which asks tenant:read.
const granted = vi.hoisted(() => new Set<string>())
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 'tenant-one',
    can: (permission: string) => granted.has(permission),
  }),
}))
const { listWorkspaces, summary } = vi.hoisted(() => ({
  listWorkspaces: vi.fn(),
  summary: vi.fn(),
}))
vi.mock('@/features/console/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/console/api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, listWorkspaces } }
})
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return {
    ...actual,
    workspaceDashboardApi: {
      summary,
      agents: () => Promise.resolve({ items: [], has_more: false }),
      groups: () => Promise.resolve({ items: [], has_more: false }),
    },
  }
})
function show() {
  const client = clientAtEdition(
    'engineer',
    new QueryClient({
      defaultOptions: { queries: { retry: false } },
    }),
  )
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <WorkspaceDashboardView />
      </QueryClientProvider>,
    ),
  }
}
// The overview of one workspace: the page heading is shared with the "select one" prompt, so
// the workspace's own name in the subtitle is what tells the two apart. The overview re-mounts
// when the scope changes, so both are read together until they settle.
async function expectOverviewOf(name: string) {
  await waitFor(() => {
    expect(
      screen.getByRole('heading', { level: 1, name: 'Workspace overview' }),
    ).toBeVisible()
    expect(screen.getByTitle(name)).toBeVisible()
  })
}
// The prompt to choose a workspace offers Inventory where it opens, the page of
// features/inventory (EDITIONS M3): a tree without that page prompts with no action.
async function expectSelectionPrompt() {
  if (HOLDS_EDITION_FOLDERS) {
    await screen.findByRole('link', { name: 'Open discovered resources' })
  } else {
    expect(screen.getByText('No workspace selected')).toBeVisible()
    expect(
      screen.queryByRole('link', { name: 'Open discovered resources' }),
    ).toBeNull()
  }
}
beforeEach(() => {
  useWorkspaceStore.getState().clear()
  granted.clear()
  granted.add('inventory:catalog:read').add('tenant:read')
  listWorkspaces.mockReset().mockResolvedValue({
    items: [
      {
        id: 'opaque-workspace-17',
        name: 'Default',
        slug: 'default',
        status: 'active',
        is_default: true,
        tenant_id: 'tenant-one',
        created_at: '2026-09-30T00:00:00Z',
        updated_at: '2026-09-30T00:00:00Z',
        version: 1,
      },
    ],
    has_more: false,
  })
  summary.mockReset().mockResolvedValue({
    workspace_id: 'opaque-workspace-17',
    name: 'Default',
    slug: 'default',
    is_default: true,
    agent_count: 0,
    session_count: 0,
    resource_count: 0,
    group_count: 0,
  })
})
it('opens the sole active workspace overview without asking the user to select it', async () => {
  show()
  await waitFor(() =>
    expect(summary).toHaveBeenCalledWith('opaque-workspace-17'),
  )
  expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
  await expectOverviewOf('Default')
  expect(screen.queryByText('No workspace selected')).not.toBeInTheDocument()
})
// A member of Olivares AI Business reads the departments they are in, but not a
// department's summary (tenant:read): their Files page stays the folders they were given,
// and no department overview is opened or offered for them.
it('opens no department overview for a person who cannot read its summary', async () => {
  granted.delete('tenant:read')
  const { client } = show()
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(listWorkspaces).not.toHaveBeenCalled()
  expect(summary).not.toHaveBeenCalled()
  expect(
    screen.queryByRole('button', { name: 'Open Default' }),
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('heading', { level: 1, name: 'Workspace overview' }),
  ).toBeInTheDocument()
  expect(screen.queryByTitle('Default')).not.toBeInTheDocument()
})
it('does not turn an inactive workspace named Default into an available selection', async () => {
  listWorkspaces.mockResolvedValue({
    items: [
      {
        id: 'inactive-id',
        name: 'Default',
        slug: 'default',
        status: 'disabled',
        is_default: true,
        tenant_id: 'tenant-one',
        created_at: '2026-09-30T00:00:00Z',
        updated_at: '2026-09-30T00:00:00Z',
        version: 1,
      },
    ],
    has_more: false,
  })
  const { client } = show()
  await waitFor(() => expect(client.isFetching()).toBe(0))
  await expectSelectionPrompt()
  expect(
    screen.queryByRole('button', { name: 'Open Default' }),
  ).not.toBeInTheDocument()
  expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
  expect(summary).not.toHaveBeenCalled()
})

it.each([0, 2])(
  'keeps the inventory action without implicitly choosing from %i workspaces',
  async (count) => {
    listWorkspaces.mockResolvedValue({
      items: Array.from({ length: count }, (_, index) => ({
        id: `workspace-${index}`,
        name: index === 0 ? 'Default' : 'Engineering',
        slug: `workspace-${index}`,
        status: 'active',
        is_default: index === 0,
        tenant_id: 'tenant-one',
        created_at: '2026-09-30T00:00:00Z',
        updated_at: '2026-09-30T00:00:00Z',
        version: 1,
      })),
      has_more: false,
    })
    const { client } = show()
    await waitFor(() => expect(client.isFetching()).toBe(0))
    await expectSelectionPrompt()
    expect(
      screen.queryByRole('button', { name: 'Open Default' }),
    ).not.toBeInTheDocument()
    expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
    expect(summary).not.toHaveBeenCalled()
  },
)

it('keeps an existing workspace selection', async () => {
  useWorkspaceStore.getState().setActiveWorkspace('selected-id', 'Engineering')
  show()
  await waitFor(() => expect(summary).toHaveBeenCalledWith('selected-id'))
  expect(listWorkspaces).not.toHaveBeenCalled()
  expect(useWorkspaceStore.getState().activeWorkspace).toBe('selected-id')
})

it('does not auto-select from an incomplete list, but Open still opens its overview', async () => {
  const user = userEvent.setup()
  const page = await listWorkspaces()
  listWorkspaces.mockResolvedValue({ ...page, has_more: true })
  show()
  const open = await screen.findByRole('button', { name: 'Open Default' })
  expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
  expect(summary).not.toHaveBeenCalled()
  await user.click(open)
  await expectOverviewOf('Default')
  expect(summary).toHaveBeenCalledWith('opaque-workspace-17')
})

it('does not invent a workspace when the workspace list fails', async () => {
  listWorkspaces.mockRejectedValue(new Error('Workspace list unavailable'))
  const { client } = show()
  await waitFor(() => expect(listWorkspaces).toHaveBeenCalled())
  await waitFor(() => expect(client.isFetching()).toBe(0))
  expect(screen.getByText('No workspace selected')).toBeVisible()
  expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
  expect(summary).not.toHaveBeenCalled()
})

it('keeps an explicit All workspaces scope while showing the sole workspace overview', async () => {
  useWorkspaceStore
    .getState()
    .setActiveWorkspace('opaque-workspace-17', 'Default')
  show()
  await expectOverviewOf('Default')
  act(() => useWorkspaceStore.getState().setActiveWorkspace(null))
  await waitFor(() => expect(listWorkspaces).toHaveBeenCalled())
  await expectOverviewOf('Default')
  expect(useWorkspaceStore.getState().activeWorkspace).toBeNull()
})
