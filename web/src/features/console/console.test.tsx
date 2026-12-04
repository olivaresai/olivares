// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createTestQueryClient, withTestLicense } from '@/test/intel'
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from '@tanstack/react-query'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import { NetworkError } from '@/lib/api/errors'
import { queryKeys } from '@/lib/api/query'
import './i18n'

const { api, authState } = vi.hoisted(() => ({
  api: {
    onboard: vi.fn(),
    listInvites: vi.fn(),
    revokeInvite: vi.fn(),
    memberRoster: vi.fn(),
    removeMember: vi.fn(),
    listSuperadmins: vi.fn(),
    setSuperadminActive: vi.fn(),
    listWorkspaces: vi.fn(),
    createWorkspace: vi.fn(),
    updateWorkspace: vi.fn(),
    listAgentGroups: vi.fn(),
    deleteAgentGroup: vi.fn(),
    rbacCatalog: vi.fn(),
    delegationAuthority: vi.fn(),
    listRoles: vi.fn(),
    createRole: vi.fn(),
    updateRole: vi.fn(),
    deleteRole: vi.fn(),
    listPermGroups: vi.fn(),
    createPermGroup: vi.fn(),
    updatePermGroup: vi.fn(),
    deletePermGroup: vi.fn(),
    listGrants: vi.fn(),
    revokeGrant: vi.fn(),
    listGroups: vi.fn(),
    searchSubjects: vi.fn(),
    searchResources: vi.fn(),
    accessReviewExport: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
}))

const extensionState = vi.hoisted(() => ({ withoutAuthorizationForms: false }))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      get authorizationForms() {
        return extensionState.withoutAuthorizationForms
          ? undefined
          : actual.PANEL_EXTENSIONS.authorizationForms
      },
    },
  }
})

vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  // Passthrough gate (AAL3 enforcement is covered by the backend -race tests).
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
  RequireAssuranceDialog: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})

import { PeopleTab } from './people-tab'
import { RolesTab } from './roles-tab'
import { ScopesTab } from './scopes-tab'

vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)

function wrap(ui: ReactElement) {
  const qc = withTestLicense(
    new QueryClient({ defaultOptions: { queries: { retry: false } } }),
    'business',
  )
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const emptyList = { items: [], has_more: false }

beforeEach(() => {
  vi.clearAllMocks()
  extensionState.withoutAuthorizationForms = false
  authState.isSuperadmin = true
  authState.activeRole = 'owner'
  authState.can = (_p: string) => true
  api.listInvites.mockResolvedValue(emptyList)
  api.memberRoster.mockResolvedValue(emptyList)
  api.listSuperadmins.mockResolvedValue(emptyList)
  api.listWorkspaces.mockResolvedValue(emptyList)
  api.listAgentGroups.mockResolvedValue(emptyList)
  api.rbacCatalog.mockResolvedValue({
    kinds: ['agent', 'model'],
    tree_kinds: ['agent', 'model'],
    permissions: [],
    verbs: ['read', 'write', 'admin'],
    builtin_roles: ['viewer', 'editor', 'admin', 'owner'],
    scope_trees: ['tenant', 'workspace', 'agent_group'],
  })
  api.delegationAuthority.mockResolvedValue({ superadmin: true, domains: [] })
  api.listRoles.mockResolvedValue(emptyList)
  api.listPermGroups.mockResolvedValue(emptyList)
  api.listGrants.mockResolvedValue(emptyList)
  api.listGroups.mockResolvedValue({ groups: [] })
})

describe('PeopleTab', () => {
  it('replaces a failed member load with an actionable error and retries', async () => {
    api.memberRoster.mockRejectedValueOnce(new NetworkError('Failed to fetch'))
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    expect(await screen.findByText('Server unreachable')).toBeInTheDocument()
    expect(
      screen.getByText(/check your connection and that the engine is running/i),
    ).toBeInTheDocument()
    expect(screen.queryByText('No active members.')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('status', { name: /loading/i }),
    ).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /retry/i }))
    expect(await screen.findByText('No active members.')).toBeInTheDocument()
    expect(api.memberRoster).toHaveBeenCalledTimes(2)
    expect(screen.queryByText('Server unreachable')).not.toBeInTheDocument()
  })

  it('opens the onboarding dialog in invite mode when the palette asks for it', async () => {
    const handled = vi.fn()
    const user = userEvent.setup()
    wrap(<PeopleTab inviteRequested onInviteHandled={handled} />)
    // The dialog is the button's own dialog, already set to send an invitation.
    expect(
      await screen.findByRole('combobox', { name: /how they sign in/i }),
    ).toHaveTextContent('Send an email invitation')
    expect(screen.queryByLabelText(/initial password/i)).toBeNull()
    await user.keyboard('{Escape}')
    expect(handled).toHaveBeenCalled()
  })

  it('onboards a user with an admin-set password', async () => {
    api.onboard.mockResolvedValue({
      user: {
        id: 'u1',
        email: 'new@acme.io',
        status: 'active',
        is_superadmin: false,
        created_at: '',
      },
      created: true,
      membership: { id: 'm1', user_id: 'u1', tenant: 't1', role: 'editor' },
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    // The dialog opens on an invitation; a password is one choice away.
    await user.click(await screen.findByRole('button', { name: 'Invite' }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByLabelText('How they sign in'))
    await user.click(
      await screen.findByRole('option', { name: 'Set an initial password' }),
    )
    await user.type(within(dialog).getByLabelText(/^Email/), 'new@acme.io')
    await user.type(
      within(dialog).getByLabelText(/^Initial password/),
      'newuserpass1',
    )
    await user.click(within(dialog).getByRole('button', { name: 'Add person' }))

    await waitFor(() =>
      expect(api.onboard).toHaveBeenCalledWith(
        expect.objectContaining({
          email: 'new@acme.io',
          mode: 'password',
          role: 'editor',
        }),
        { tenant: 't1' },
      ),
    )
  })

  it('shows pending invitations', async () => {
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'pending@acme.io',
          tenant: 't1',
          role: 'viewer',
          expires_at: '2026-07-01T00:00:00Z',
          created_at: '',
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    expect(await screen.findByText('pending@acme.io')).toBeInTheDocument()
  })

  it('disables an active superadmin', async () => {
    api.listSuperadmins.mockResolvedValue({
      items: [
        {
          id: 'a1',
          email: 'root@acme.io',
          status: 'active',
          is_superadmin: true,
          created_at: '',
        },
        {
          id: 'b1',
          email: 'two@acme.io',
          status: 'active',
          is_superadmin: true,
          created_at: '',
        },
      ],
      has_more: false,
    })
    api.setSuperadminActive.mockResolvedValue({
      id: 'b1',
      email: 'two@acme.io',
      status: 'inactive',
      is_superadmin: true,
      created_at: '',
    })
    const user = userEvent.setup()
    wrap(<PeopleTab />)

    const row = (await screen.findByText('two@acme.io')).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /disable/i }))
    const dialog = await screen.findByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: /disable/i }))
    await waitFor(() =>
      expect(api.setSuperadminActive).toHaveBeenCalledWith('b1', false),
    )
  })

  it('offers no Disable for the last active superadmin', async () => {
    // A fresh install has one: the engine refuses it (409 last_superadmin) every time.
    api.listSuperadmins.mockResolvedValue({
      items: [
        {
          id: 'a1',
          email: 'root@acme.io',
          status: 'active',
          is_superadmin: true,
          created_at: '',
        },
        {
          id: 'b1',
          email: 'off@acme.io',
          status: 'inactive',
          is_superadmin: true,
          created_at: '',
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    const last = (await screen.findByText('root@acme.io')).closest('tr')!
    expect(
      within(last).queryByRole('button', { name: /disable/i }),
    ).not.toBeInTheDocument()
    const off = screen.getByText('off@acme.io').closest('tr')!
    expect(
      within(off).getByRole('button', { name: /enable/i }),
    ).toBeInTheDocument()
  })

  it('hides the superadmins section from non-superadmins', async () => {
    authState.can = (p: string) => !p.startsWith('user:')
    // One invitation pending, so the invitations group is drawn (an empty one is not) and the
    // page has settled before the superadmins section is looked for.
    api.listInvites.mockResolvedValue({
      items: [
        {
          id: 'i1',
          email: 'sophia.reed@larkspur.example',
          tenant: 't1',
          role: 'member',
          expires_at: '2030-01-01T00:00:00Z',
          created_at: '2026-01-01T00:00:00Z',
        },
      ],
      has_more: false,
    })
    wrap(<PeopleTab />)
    await screen.findByRole('heading', { name: 'Pending invitations' })
    expect(
      screen.queryByText(/^Installation administrators$/),
    ).not.toBeInTheDocument()
    expect(api.listSuperadmins).not.toHaveBeenCalled()
  })
})

describe('ScopesTab', () => {
  it('lists workspaces', async () => {
    api.listWorkspaces.mockResolvedValue({
      items: [
        {
          id: 'w1',
          tenant_id: 't1',
          name: 'Payments',
          slug: 'payments',
          status: 'active',
          is_default: false,
          created_at: '',
          updated_at: '',
          version: 1,
        },
      ],
      has_more: false,
    })
    wrap(<ScopesTab />)
    expect(
      await screen.findByRole('cell', { name: 'Payments' }),
    ).toBeInTheDocument()
  })

  it('creates a workspace (owner)', async () => {
    api.createWorkspace.mockResolvedValue({
      id: 'w2',
      tenant_id: 't1',
      name: 'EU',
      slug: 'eu',
      status: 'active',
      is_default: false,
      created_at: '',
      updated_at: '',
      version: 1,
    })
    const user = userEvent.setup()
    wrap(<ScopesTab />)
    await user.click(
      await screen.findByRole('button', { name: /new workspace/i }),
    )
    const dialog = await screen.findByRole('dialog')
    // The slug is derived from the name ("EU" -> "eu"); no hand-typed slug.
    await user.type(within(dialog).getByLabelText(/name/i), 'EU')
    // The dialog's submit button (the create label, also "New workspace").
    await user.click(
      within(dialog).getByRole('button', { name: /new workspace/i }),
    )
    await waitFor(() =>
      expect(api.createWorkspace).toHaveBeenCalledWith(
        { name: 'EU', slug: 'eu' },
        { tenant: 't1' },
      ),
    )
  })
})

describe('RolesTab', () => {
  it('shows the superadmin delegation authority', async () => {
    wrap(<RolesTab />)
    expect(
      await screen.findByText(/you administer this installation/i),
    ).toBeInTheDocument()
  })

  it('shows a load error (never "no authority") when the ceiling fetch fails', async () => {
    api.delegationAuthority.mockRejectedValue(new Error('boom'))
    wrap(<RolesTab />)
    expect(
      await screen.findByText(/could not load your delegation authority/i),
    ).toBeInTheDocument()
    expect(
      screen.queryByText(/you have no delegation authority/i),
    ).not.toBeInTheDocument()
  })

  it('shows a scoped delegation ceiling for a non-superadmin', async () => {
    api.delegationAuthority.mockResolvedValue({
      superadmin: false,
      domains: [
        {
          scope_tree: 'workspace',
          scope_ref: 'payments',
          permissions: ['agent:read', 'agent:write'],
        },
      ],
    })
    wrap(<RolesTab />)
    expect(await screen.findByText('Workspace: payments')).toBeInTheDocument()
    expect(await screen.findByText('agent:write')).toBeInTheDocument()
  })

  it('lists scoped grants', async () => {
    api.listGrants.mockResolvedValue({
      items: [
        {
          id: 'g1',
          subject_kind: 'user',
          subject_ref: 'u-123',
          role: 'admin',
          scope_tree: 'workspace',
          scope_ref: 'payments',
        },
      ],
      has_more: false,
    })
    wrap(<RolesTab />)
    expect(await screen.findByText('u-123')).toBeInTheDocument()
    expect(await screen.findByText('Workspace: payments')).toBeInTheDocument()
  })

  it('lists custom roles', async () => {
    api.listRoles.mockResolvedValue({
      items: [{ name: 'auditor', permissions: ['finding:read', 'cost:read'] }],
      has_more: false,
    })
    wrap(<RolesTab />)
    expect(await screen.findByText('auditor')).toBeInTheDocument()
  })

  it('keeps stored roles and grants readable and revocable without authoring', async () => {
    extensionState.withoutAuthorizationForms = true
    api.listRoles.mockResolvedValue({
      items: [{ name: 'auditor', permissions: ['agent:read'] }],
      has_more: false,
    })
    api.listGrants.mockResolvedValue({
      items: [
        {
          id: 'g1',
          subject_kind: 'user',
          subject_ref: 'u1',
          role: 'auditor',
          role_custom: true,
          scope_tree: 'tenant',
        },
      ],
      has_more: false,
    })
    wrap(<RolesTab />)
    expect(await screen.findAllByText('auditor')).not.toHaveLength(0)
    expect(
      screen.getByText(/editing.*requires Olivares AI Business\./i),
    ).toBeInTheDocument()
    expect(
      screen.queryByRole('button', {
        name: /new role|new grant|new permission-group|edit role/i,
      }),
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /^revoke$/i }),
    ).toBeInTheDocument()
    expect(
      screen.getByRole('button', { name: /^delete$/i }),
    ).toBeInTheDocument()
  })

  it('does not grant access when can() is false (the client never decides)', async () => {
    authState.can = (_p: string) => false
    wrap(<RolesTab />)
    expect(await screen.findByText(/you need governance/i)).toBeInTheDocument()
    expect(api.rbacCatalog).not.toHaveBeenCalled()
    expect(api.listGrants).not.toHaveBeenCalled()
    expect(api.listGroups).not.toHaveBeenCalled()
  })
})

// The group hierarchy under Roles is the GroupHierarchy slot's, filled by a Business
// section: its cases are that section's (roles-groups-section.roles-tab.test.tsx). The
// inheritance filters are the InheritanceFilters slot's, likewise
// (roles-filters-section.roles-tab.test.tsx).

// Model groups and model access under Roles are the ModelGovernanceSection slot's, filled by an
// Engineer section: its cases are that section's (model-access/roles-model-section.test.tsx).

describe('RolesTab — access review', () => {
  it.each(['absent', 'pending'])(
    'explains the closed export at the Roles entry point when the licence is %s',
    async (licence) => {
      authState.can = (p) =>
        [
          'tenant:admin',
          'governance:rbac:read',
          'authz:read',
          'authz:admin',
        ].includes(p)
      const client = createTestQueryClient()
      client.setQueryDefaults(queryKeys.serverInfo, { gcTime: Infinity })
      if (licence === 'absent') {
        client.setQueryData(queryKeys.serverInfo, {
          edition: 'community',
          licensed_edition: 'community',
        })
      } else {
        void client
          .fetchQuery({
            queryKey: queryKeys.serverInfo,
            queryFn: () => new Promise<never>(() => {}),
          })
          .catch(() => undefined)
      }
      const post = vi.spyOn(http, 'post')
      try {
        render(
          <QueryClientProvider client={client}>
            <RolesTab />
          </QueryClientProvider>,
        )
        const section = await screen.findByRole('region', {
          name: 'Export access review',
        })
        expect(within(section).getByRole('status')).toHaveTextContent(
          /Olivares AI Business/i,
        )
        expect(screen.queryByRole('button', { name: 'Export' })).toBeNull()
        expect(
          post.mock.calls.filter(
            ([path]) => path === '/access/v1/access-review/export',
          ),
        ).toEqual([])
      } finally {
        post.mockRestore()
        client.clear()
      }
    },
  )

  it('does not render access review search UI when authz:read is missing', async () => {
    authState.can = (p: string) => !p.startsWith('authz:')
    wrap(<RolesTab />)
    await screen.findByText(/you administer this installation/i)
    // The gate notice is shown instead of the search tabs
    expect(
      await screen.findByText(/you need authz read access/i),
    ).toBeInTheDocument()
    // The interactive tab UI is not rendered (no tab elements in the DOM)
    expect(screen.queryByRole('tab')).not.toBeInTheDocument()
  })
})

// scripts/check-tenant-bound-writes.sh: a write paused offline and resumed
// after a tenant switch goes out with the tenant that started it, never the
// new one. The switch moves useAuth only: the step-up owner reads the tenant
// store, which in the product refuses such a resume outright, so here the
// request itself is what is proven to carry the origin tenant.
describe('RolesTab — a paused write keeps its tenant', () => {
  afterEach(() => {
    onlineManager.setOnline(true)
    authState.activeTenant = 't1'
  })

  /** Mounts the tab; the returned step switches to t2 and comes back online. */
  function mountSwitchable() {
    const qc = withTestLicense(createTestQueryClient(), 'business')
    const tree = () => (
      <QueryClientProvider client={qc}>
        <RolesTab />
      </QueryClientProvider>
    )
    const view = render(tree())
    return () => {
      authState.activeTenant = 't2'
      view.rerender(tree())
      act(() => onlineManager.setOnline(true))
    }
  }

  it('revokes the grant in the tenant that asked', async () => {
    api.listGrants.mockResolvedValue({
      items: [
        {
          id: 'g1',
          subject_kind: 'user',
          subject_ref: 'u-123',
          role: 'admin',
          scope_tree: 'workspace',
          scope_ref: 'payments',
        },
      ],
      has_more: false,
    })
    api.revokeGrant.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await screen.findByText('u-123')
    await user.click(screen.getByRole('button', { name: /^revoke$/i }))
    const dialog = await screen.findByRole('dialog', { name: /revoke grant/i })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^revoke$/i }))
    expect(api.revokeGrant).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.revokeGrant).toHaveBeenCalledWith('g1', { tenant: 't1' }),
    )
    expect(api.revokeGrant).not.toHaveBeenCalledWith('g1', { tenant: 't2' })
  })

  it('deletes the custom role in the tenant that asked', async () => {
    api.listRoles.mockResolvedValue({
      items: [{ name: 'auditor', permissions: ['agent:read'] }],
      has_more: false,
    })
    api.deleteRole.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await screen.findByText('auditor')
    await user.click(screen.getByRole('button', { name: /^delete$/i }))
    const dialog = await screen.findByRole('dialog', {
      name: /delete custom role/i,
    })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^delete$/i }))
    expect(api.deleteRole).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.deleteRole).toHaveBeenCalledWith('auditor', { tenant: 't1' }),
    )
    expect(api.deleteRole).not.toHaveBeenCalledWith('auditor', {
      tenant: 't2',
    })
  })

  it('deletes the permission group in the tenant that asked', async () => {
    api.listPermGroups.mockResolvedValue({
      items: [{ name: 'readers', permissions: ['agent:read'] }],
      has_more: false,
    })
    api.deletePermGroup.mockResolvedValue(undefined)
    const user = userEvent.setup()
    const resumeInT2 = mountSwitchable()
    await screen.findByText('readers')
    await user.click(screen.getByRole('button', { name: /^delete$/i }))
    const dialog = await screen.findByRole('dialog', {
      name: /delete permission-group/i,
    })
    onlineManager.setOnline(false)
    await user.click(within(dialog).getByRole('button', { name: /^delete$/i }))
    expect(api.deletePermGroup).not.toHaveBeenCalled()

    resumeInT2()
    await waitFor(() =>
      expect(api.deletePermGroup).toHaveBeenCalledWith('readers', {
        tenant: 't1',
      }),
    )
    expect(api.deletePermGroup).not.toHaveBeenCalledWith('readers', {
      tenant: 't2',
    })
  })
})
