// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A read of People › Roles that fails says so, with Retry, and is never shown as «nothing»: the
// grants, and the people, groups and folders the grants are named by. Before, a failed read of a
// name left the raw ids in the list and a failed read of the folders left the folder form empty.
import {
  createTestQueryClient,
  renderWithProviders,
  testUserPrincipal,
  withTestLicense,
} from '@/test/intel'
import { useQuery } from '@tanstack/react-query'
import { fireEvent, screen, waitFor } from '@testing-library/react'
import { ApiError } from '@/lib/api/errors'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, sessions, extensions, slots } = vi.hoisted(() => ({
  api: {
    listRoles: vi.fn(),
    listPermGroups: vi.fn(),
    listGrants: vi.fn(),
    listGroups: vi.fn(),
    listMembers: vi.fn(),
    listModelGroups: vi.fn(),
    listModelAccess: vi.fn(),
    listWorkspaces: vi.fn(),
    listAgentGroups: vi.fn(),
    rbacCatalog: vi.fn(),
    delegationAuthority: vi.fn(),
  },
  sessions: { listWorkspaces: vi.fn() },
  extensions: {
    authorizationForms: undefined as unknown,
  },
  slots: {} as Record<string, unknown>,
}))

vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})
vi.mock('@/lib/api/sessions/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/sessions/api')>()
  return { ...actual, agentOpsApi: { ...actual.agentOpsApi, ...sessions } }
})
vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  PANEL_EXTENSIONS: {
    identityTabs: [],
    get authorizationForms() {
      return extensions.authorizationForms
    },
  },
}))
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: slots }))

import { RolesTab } from './roles-tab'

// The names of groups come from the Business directory fill: here it reads them through the
// mocked client, as the licensed fill does, so a failed read and its Retry are the ones the
// page shows.
function useGroupsFill(enabled: boolean) {
  const read = useQuery({
    queryKey: ['roles-read-errors', 'groups'],
    queryFn: () => api.listGroups(),
    enabled,
  })
  return {
    rows: read.data?.groups ?? [],
    canRead: true,
    canChoose: true,
    isSuccess: read.isSuccess,
    isLoading: read.isLoading,
    isError: read.isError,
    error: read.error,
    refetch: () => void read.refetch(),
  }
}

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

const emptyList = { items: [], has_more: false }

function WholeForm() {
  return <p>The whole grant form</p>
}

function FolderForm({ folders }: { folders: { ref: string; name: string }[] }) {
  return (
    <p>
      The folder grant form: {folders.map((f) => `${f.name}=${f.ref}`).join()}
    </p>
  )
}

// The signed-in owner, through the real auth context.
const authState = {
  activeTenant: 't1',
  activeRole: 'owner',
  isSuperadmin: true,
  principal: testUserPrincipal('u-marta', 3),
  can: (_p: string): boolean => true,
}

function renderRoles(edition: 'community' | 'engineer' | 'business') {
  return renderWithProviders(<RolesTab />, {
    queryClient: withTestLicense(createTestQueryClient(), edition),
    auth: authState,
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  extensions.authorizationForms = {
    GrantForm: WholeForm,
    RoleForm: () => null,
    GroupForm: () => null,
  }
  for (const key of Object.keys(slots)) delete slots[key]
  slots.useProvisionedGroups = useGroupsFill
  slots.FolderGrantForm = FolderForm
  authState.can = (_p: string) => true
  for (const list of [
    api.listRoles,
    api.listPermGroups,
    api.listModelGroups,
    api.listModelAccess,
    api.listWorkspaces,
    api.listAgentGroups,
  ])
    list.mockResolvedValue(emptyList)
  api.listGroups.mockResolvedValue({ groups: [] })
  // Marta grants Noah: the grant names Noah and the folder by their ids.
  api.listMembers.mockResolvedValue({
    items: [
      {
        user_id: 'u-marta',
        email: 'marta@example.com',
        display_name: 'Marta Gil',
        status: 'active',
        sso_only: false,
      },
      {
        user_id: 'u-noah',
        email: 'noah@larkspur.example',
        display_name: 'Noah Bennett',
        status: 'active',
        sso_only: false,
      },
    ],
    has_more: false,
  })
  api.listGrants.mockResolvedValue({
    items: [
      {
        id: 'g-1',
        subject_kind: 'user',
        subject_ref: 'u-noah',
        role: 'editor',
        scope_tree: 'folder',
        scope_ref: 'res-my-files',
      },
    ],
    has_more: false,
  })
  sessions.listWorkspaces.mockResolvedValue({
    items: [
      {
        workspace_ref: 'my-files',
        name: 'My files',
        root_path: '/srv/my-files',
        resource_id: 'res-my-files',
        mount_mode: 'rw',
        max_read_bytes: 0,
        dlp_mode: 'off',
        state: 'active',
      },
    ],
    has_more: false,
  })
  api.rbacCatalog.mockResolvedValue({
    kinds: ['agent'],
    tree_kinds: ['agent'],
    permissions: [],
    verbs: ['read', 'write', 'admin'],
    builtin_roles: ['viewer', 'editor', 'admin', 'owner'],
    scope_trees: ['tenant'],
  })
  api.delegationAuthority.mockResolvedValue({ superadmin: true, domains: [] })
})

const failed = () => new ApiError(500, 'internal', 'internal error')

async function retryNamed(title: string, call: { mock: { calls: unknown[] } }) {
  expect(await screen.findByText(title)).toBeInTheDocument()
  const before = call.mock.calls.length
  fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
  await waitFor(() => expect(call.mock.calls.length).toBeGreaterThan(before))
}

describe('a failed read of People › Roles', () => {
  it('says the names of people could not be read, with Retry', async () => {
    api.listMembers.mockRejectedValue(failed())
    renderRoles('engineer')
    await retryNamed('Could not load the names of people', api.listMembers)
  })

  it('says the names of groups could not be read, with Retry', async () => {
    api.listGroups.mockRejectedValue(failed())
    renderRoles('business')
    await retryNamed('Could not load the names of groups', api.listGroups)
  })

  it('says the folders could not be read, with Retry, and the folder form says so too', async () => {
    sessions.listWorkspaces.mockRejectedValue(failed())
    slots.FolderGrantForm = ({
      foldersFailed,
    }: {
      foldersFailed?: { retry: () => void }
    }) => (
      <p>
        {foldersFailed
          ? 'The folder form knows the folders failed'
          : 'The folder form has no folders'}
      </p>
    )
    renderRoles('engineer')
    await retryNamed('Could not load the folders', sessions.listWorkspaces)
    fireEvent.click(await screen.findByRole('button', { name: /new grant/i }))
    expect(
      await screen.findByText('The folder form knows the folders failed'),
    ).toBeInTheDocument()
  })

  it('says the grants could not be read, with Retry, never «no grants»', async () => {
    api.listGrants.mockRejectedValue(failed())
    renderRoles('engineer')
    await retryNamed('Something went wrong', api.listGrants)
    expect(screen.queryByText('No scoped grants yet.')).not.toBeInTheDocument()
  })
})
