// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http } from '@/lib/api'
import { withTestLicense } from '@/test/intel'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement, ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

const { api, authState } = vi.hoisted(() => ({
  api: {
    listWorkspaces: vi.fn(),
    createWorkspace: vi.fn(),
    updateWorkspace: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    activeRole: 'owner' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
}))

const panels = vi.hoisted(() => ({ scopesCards: [] as PanelExtension[] }))
vi.mock('@/features/extensions', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      get scopesCards() {
        return panels.scopesCards
      },
    },
  }
})
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/lib/hooks/use-workspace-filter', () => ({
  useWorkspaceFilter: () => ({ workspaceId: undefined, queryKey: '__all__' }),
}))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: ReactNode }) => <>{children}</>,
  RequireAssuranceDialog: ({ children }: { children: ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: api }
})
// The console the Community export builds: no folder fills the edition seam.
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))

import type { PanelExtension } from '@/features/panels'
import { ScopesTab } from './scopes-tab'

const workspace = {
  id: 'ws1',
  tenant_id: 't1',
  name: 'Engineering',
  slug: 'eng',
  status: 'active',
  is_default: true,
  created_at: '',
  updated_at: '',
  version: 1,
}
function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={withTestLicense(qc, 'business')}>
      {ui}
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  // An edition note is told once per person, then only tagged: each case starts unseen.
  window.localStorage.clear()
  authState.activeRole = 'owner'
  authState.isSuperadmin = true
  authState.can = (_p: string) => true
  api.listWorkspaces.mockResolvedValue({ items: [workspace], has_more: false })
})

describe('Community Scopes', () => {
  it('shows workspaces without offering or reading stored groups', async () => {
    const get = vi.spyOn(http, 'get')
    try {
      wrap(<ScopesTab />)
      await screen.findByRole('cell', { name: /Engineering/ })
      expect(
        screen.queryByRole('heading', { name: /agent.groups/i }),
      ).toBeNull()
      expect(
        screen.queryByRole('button', { name: /new agent.group/i }),
      ).toBeNull()
      expect(
        get.mock.calls
          .map(([path]) => path)
          .filter((path) => path.includes('/agent-groups')),
      ).toEqual([])
    } finally {
      get.mockRestore()
    }
  })

  it('creates a workspace with the slug derived from its name', async () => {
    api.createWorkspace.mockResolvedValue(workspace)
    const user = userEvent.setup()
    wrap(<ScopesTab />)

    await user.click(
      await screen.findByRole('button', { name: /new workspace/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^name/i), 'Platform Team')

    expect(within(dialog).getByLabelText(/^slug/i)).toHaveValue('platform-team')
    const submit = within(dialog).getByRole('button', {
      name: /new workspace/i,
    })
    expect(submit).toBeEnabled()
    await user.click(submit)
    await waitFor(() =>
      expect(api.createWorkspace).toHaveBeenCalledWith(
        { name: 'Platform Team', slug: 'platform-team' },
        { tenant: 't1' },
      ),
    )
  })

  it('suggests a folded slug for a name with accents', async () => {
    const accented = 'Ingeniería' // language-data: a department name with an accent
    api.createWorkspace.mockResolvedValue(workspace)
    const user = userEvent.setup()
    wrap(<ScopesTab />)

    await user.click(
      await screen.findByRole('button', { name: /new workspace/i }),
    )
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByLabelText(/^name/i), accented)

    expect(within(dialog).getByLabelText(/^slug/i)).toHaveValue('ingenieria')
    await user.click(
      within(dialog).getByRole('button', { name: /new workspace/i }),
    )
    await waitFor(() =>
      expect(api.createWorkspace).toHaveBeenCalledWith(
        { name: accented, slug: 'ingenieria' },
        { tenant: 't1' },
      ),
    )
  })

  it('keeps a hand-edited workspace slug when the name changes', async () => {
    api.createWorkspace.mockResolvedValue(workspace)
    const user = userEvent.setup()
    wrap(<ScopesTab />)

    await user.click(
      await screen.findByRole('button', { name: /new workspace/i }),
    )
    const dialog = await screen.findByRole('dialog')
    const slug = within(dialog).getByLabelText(/^slug/i)
    const submit = within(dialog).getByRole('button', {
      name: /new workspace/i,
    })
    await user.type(within(dialog).getByLabelText(/^name/i), 'Platform Team')
    await user.clear(slug)
    expect(submit).toBeDisabled()
    await user.type(slug, 'platform')
    await user.type(within(dialog).getByLabelText(/^name/i), ' EU')
    expect(slug).toHaveValue('platform')

    await user.click(submit)
    await waitFor(() =>
      expect(api.createWorkspace).toHaveBeenCalledWith(
        { name: 'Platform Team EU', slug: 'platform' },
        { tenant: 't1' },
      ),
    )
  })

  it('renames a workspace with PATCH', async () => {
    api.updateWorkspace.mockResolvedValue({ ...workspace, name: 'Platform' })
    const user = userEvent.setup()
    wrap(<ScopesTab />)

    const row = (
      await screen.findByRole('cell', { name: /^Engineering/ })
    ).closest('tr')!
    await user.click(within(row).getByRole('button', { name: /rename/i }))
    const dialog = await screen.findByRole('dialog', {
      name: /rename workspace/i,
    })
    await user.clear(within(dialog).getByLabelText(/^name/i))
    await user.type(within(dialog).getByLabelText(/^name/i), 'Platform')
    await user.click(within(dialog).getByRole('button', { name: /save name/i }))

    await waitFor(() =>
      expect(api.updateWorkspace).toHaveBeenCalledWith(
        'ws1',
        { name: 'Platform' },
        { tenant: 't1' },
      ),
    )
  })
})

describe('ScopesTab organization tree', () => {
  const child = {
    ...workspace,
    id: 'ws2',
    name: 'Platform',
    slug: 'platform',
    is_default: false,
    parent_id: 'ws1',
  }

  // Departments are Business: the default console draws no organization tree,
  // even over a stored one, and offers no move.
  it('draws no organization tree in the default console', async () => {
    panels.scopesCards = []
    api.listWorkspaces.mockResolvedValue({
      items: [workspace, child],
      has_more: false,
    })
    wrap(<ScopesTab />)
    await screen.findByRole('cell', { name: /^Platform/ })
    expect(
      screen.queryByRole('list', { name: /organization tree/i }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /^move /i }),
    ).not.toBeInTheDocument()
  })

  it('mounts extension cards below the workspaces, each only with its permission', async () => {
    authState.can = (p) => p !== 'fixture:hidden'
    panels.scopesCards = [
      { id: 'shown', Component: () => <p>Fixture card</p> },
      {
        id: 'hidden',
        permission: 'fixture:hidden',
        Component: () => <p>Hidden card</p>,
      },
    ]
    api.listWorkspaces.mockResolvedValue({
      items: [workspace],
      has_more: false,
    })
    wrap(<ScopesTab />)
    expect(await screen.findByText('Fixture card')).toBeInTheDocument()
    expect(screen.queryByText('Hidden card')).not.toBeInTheDocument()
    panels.scopesCards = []
    authState.can = () => true
  })
})

/**
 * ⛔ THE SIXTH NOTICE, with its witness. The cross-check (F-02) measured that the ratchet accepts a
 *    notice, any one, PER FEATURE, so none of the six was really covered: removing
 *    one turned nothing red. Reproduced and now closed list by list.
 */
describe('ScopesTab — la lista de workspaces declara su recorte', () => {
  it('with has_more ONE notice shows, and without it none', async () => {
    api.listWorkspaces.mockResolvedValue({ items: [workspace], has_more: true })
    wrap(<ScopesTab />)
    await screen.findByRole('cell', { name: /^Engineering/ })
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.listWorkspaces.mockResolvedValue({
      items: [workspace],
      has_more: false,
    })
    wrap(<ScopesTab />)
    await screen.findByRole('cell', { name: /^Engineering/ })
    expect(screen.queryByText(/there are more/i)).not.toBeInTheDocument()
  })
})
