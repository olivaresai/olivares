// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The scoped grants of People › Roles: a grant is listed by
// the names of the person and the folder, never by their ids, and New grant offers the
// shapes the licence held authors: under Olivares AI Engineer the folder granted to a person
// (the edition seam's form), from Business up the edition's whole form, below Engineer none.
import { AuthContext, type AuthContextValue } from '@/lib/auth/context'
import { createTestQueryClient, mockAuth, withTestLicense } from '@/test/intel'
import { QueryClientProvider } from '@tanstack/react-query'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, sessions, authState, extensions, slots } = vi.hoisted(() => ({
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
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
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

function renderRoles(edition: 'community' | 'engineer' | 'business') {
  const qc = createTestQueryClient()
  qc.setDefaultOptions({ queries: { retry: false } })
  withTestLicense(qc, edition)
  return render(
    <QueryClientProvider client={qc}>
      <AuthContext.Provider
        value={mockAuth({
          ...authState,
        } as unknown as Partial<AuthContextValue>)}
      >
        <RolesTab />
      </AuthContext.Provider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  extensions.authorizationForms = {
    GrantForm: WholeForm,
    RoleForm: () => null,
    GroupForm: () => null,
  }
  for (const key of Object.keys(slots)) delete slots[key]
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

describe('scoped grants on People › Roles', () => {
  it('lists a grant by the names of the person and the folder', async () => {
    renderRoles('engineer')
    expect(
      await screen.findByText('Noah Bennett · noah@larkspur.example'),
    ).toBeInTheDocument()
    expect(await screen.findByText('Folder: My files')).toBeInTheDocument()
    expect(screen.queryByText('u-noah')).not.toBeInTheDocument()
    expect(screen.queryByText(/res-my-files/)).not.toBeInTheDocument()
  })

  it('lists by name a grant on a folder past the first page of folders', async () => {
    sessions.listWorkspaces.mockImplementation(
      async (params?: { cursor?: string }) =>
        params?.cursor === 'page-2'
          ? {
              items: [
                {
                  workspace_ref: 'payments',
                  name: 'payments',
                  root_path: '/srv/payments',
                  resource_id: 'res-payments',
                  mount_mode: 'rw',
                  max_read_bytes: 0,
                  dlp_mode: 'off',
                  state: 'active',
                },
              ],
              has_more: false,
            }
          : {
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
              has_more: true,
              cursor: 'page-2',
            },
    )
    api.listGrants.mockResolvedValue({
      items: [
        {
          id: 'g-2',
          subject_kind: 'user',
          subject_ref: 'u-noah',
          role: 'viewer',
          scope_tree: 'folder',
          scope_ref: 'res-payments',
        },
      ],
      has_more: false,
    })
    renderRoles('engineer')
    expect(await screen.findByText('Folder: payments')).toBeInTheDocument()
    expect(screen.queryByText(/res-payments/)).not.toBeInTheDocument()
    expect(sessions.listWorkspaces).toHaveBeenCalledWith(
      expect.objectContaining({ pagination: 'cursor', cursor: 'page-2' }),
      expect.anything(),
    )
  })

  it('lists by name a person and a grant past the first page of their lists', async () => {
    api.listMembers.mockImplementation(
      async (_factors?: boolean, cursor?: string) =>
        cursor === 'people-2'
          ? {
              items: [
                {
                  user_id: 'u-noah',
                  email: 'noah@larkspur.example',
                  display_name: 'Noah Bennett',
                  status: 'active',
                  sso_only: false,
                },
              ],
              has_more: false,
            }
          : {
              items: [
                {
                  user_id: 'u-marta',
                  email: 'marta@example.com',
                  display_name: 'Marta Gil',
                  status: 'active',
                  sso_only: false,
                },
              ],
              has_more: true,
              cursor: 'people-2',
            },
    )
    api.listGrants.mockImplementation(
      async (_workspace?: string | null, cursor?: string) =>
        cursor === 'grants-2'
          ? {
              items: [
                {
                  id: 'g-3',
                  subject_kind: 'user',
                  subject_ref: 'u-noah',
                  role: 'editor',
                  scope_tree: 'folder',
                  scope_ref: 'res-my-files',
                },
              ],
              has_more: false,
            }
          : { items: [], has_more: true, cursor: 'grants-2' },
    )
    renderRoles('engineer')
    expect(
      await screen.findByText('Noah Bennett · noah@larkspur.example'),
    ).toBeInTheDocument()
    expect(await screen.findByText('Folder: My files')).toBeInTheDocument()
    expect(screen.queryByText('u-noah')).not.toBeInTheDocument()
  })

  it('says so by name when the folders are more than it reads, and cuts nothing silently', async () => {
    sessions.listWorkspaces.mockImplementation(
      async (params?: { cursor?: string }) => {
        const page = params?.cursor ? Number(params.cursor) : 0
        return { items: [], has_more: true, cursor: String(page + 1) }
      },
    )
    renderRoles('engineer')
    expect(
      await screen.findByText(
        /more people or folders than the console reads at once/,
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument()
  })

  it('under Engineer, New grant grants a folder to a person and nothing else', async () => {
    renderRoles('engineer')
    fireEvent.click(
      (await screen.findAllByRole('button', { name: 'New grant' }))[0],
    )
    expect(
      await screen.findByText('The folder grant form: My files=res-my-files'),
    ).toBeInTheDocument()
    expect(screen.queryByText('The whole grant form')).not.toBeInTheDocument()
  })

  it("under Business, New grant is the edition's whole form", async () => {
    renderRoles('business')
    fireEvent.click(
      (await screen.findAllByRole('button', { name: 'New grant' }))[0],
    )
    expect(await screen.findByText('The whole grant form')).toBeInTheDocument()
    expect(screen.queryByText(/The folder grant form/)).not.toBeInTheDocument()
  })

  it('below Engineer, no grant is offered', async () => {
    renderRoles('community')
    // The section is drawn and its grants are read; only then is the absence meaningful.
    await screen.findByRole('heading', { name: 'Scoped grants' })
    await waitFor(() => expect(api.listGrants).toHaveBeenCalled())
    expect(
      screen.queryByRole('button', { name: 'New grant' }),
    ).not.toBeInTheDocument()
  })
})

// Olivares AI Engineer gives a person the helpdesk role; Olivares AI Business has it among its
// ready-made roles, and Olivares AI Community has neither.
describe('People › Roles: the helpdesk', () => {
  it.each([
    ['community', false],
    ['engineer', true],
    ['business', false],
  ] as const)('is offered on %s: %s', async (edition, offered) => {
    slots.HelpdeskSection = ({ canAdmin }: { canAdmin: boolean }) => (
      <p>The helpdesk section, administrator {String(canAdmin)}</p>
    )
    renderRoles(edition)
    await waitFor(() => expect(api.delegationAuthority).toHaveBeenCalled())
    if (offered)
      expect(
        await screen.findByText('The helpdesk section, administrator true'),
      ).toBeInTheDocument()
    else expect(screen.queryByText(/The helpdesk section/)).toBeNull()
  })
})
