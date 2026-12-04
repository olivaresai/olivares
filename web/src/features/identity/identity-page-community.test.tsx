// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The People page of the console the Community export builds. A place is one page with one
// tab strip (CONCEPT §1.1): People is one page, the people of the organization and the
// invitation (an internal design note (not shipped) I1), with no second navigation. The sections it used to list
// live where their concept does, and their old links land there (app/old-urls.test.ts). No
// edition panel fills the page here, so nothing draws a tab strip. People is stubbed: what is
// under test is what the page offers and mounts.
import type { QueryClient } from '@tanstack/react-query'
import { screen } from '@testing-library/react'
import { queryKeys } from '@/lib/api/query'
import { liveCapabilityContext } from '@/lib/auth/capabilities'
import { useCommandStore } from '@/stores/command'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceStore } from '@/stores/workspace'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createTestQueryClient, renderWithProviders } from '@/test/intel'
import './i18n'

import { fakeRouter } from '@/test/fake-router'

// The console the Community export builds: no folder fills the edition seam.
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  PANEL_EXTENSIONS: { identityTabs: [] },
}))

const navigate = vi.fn()
vi.mock('@tanstack/react-router', async () => ({
  ...(await import('@/test/fake-router')).fakeRouterModule(),
  useNavigate: () => navigate,
  // No RouterProvider in this test: the shared Tabs strip consults useRouter.
  useRouter: () => undefined,
}))

const auth = vi.hoisted(() => ({ admin: false }))
vi.mock('@/features/console/people-tab', () => ({
  PeopleTab: ({ inviteRequested }: { inviteRequested?: boolean }) => (
    <div>
      {inviteRequested ? 'PeopleTab mounted · invite' : 'PeopleTab mounted'}
    </div>
  ),
}))

import IdentityView from './identity-page'

function renderAt(search: string, client?: QueryClient) {
  fakeRouter.reset(`/identity${search}`)
  // The person, through the real auth context: an administrator when a case says so.
  return renderWithProviders(<IdentityView />, {
    queryClient: client ?? createTestQueryClient(),
    auth: {
      can: (p: string) =>
        (p === 'tenant:admin' || p === 'membership:write') && auth.admin,
      activeTenant: 't1',
      activeRole: auth.admin ? 'admin' : 'editor',
      isSuperadmin: false,
    },
  })
}

beforeEach(() => {
  fakeRouter.reset('/identity')
  navigate.mockClear()
  auth.admin = false
})

describe('the Community People page', () => {
  it('is one page: People, and no section list beside it', () => {
    auth.admin = true
    renderAt('')
    expect(screen.getByText('PeopleTab mounted')).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
    expect(screen.queryByRole('tab')).toBeNull()
  })

  it.each(['?tab=people', '?tab=nope'])(
    'opens People for the address %s',
    (search) => {
      auth.admin = true
      renderAt(search)
      expect(screen.getByText('PeopleTab mounted')).toBeInTheDocument()
      expect(screen.queryByRole('tablist')).toBeNull()
    },
  )

  it('names no edition: People is every edition’s', () => {
    auth.admin = true
    renderAt('')
    expect(document.querySelector('[data-slot="edition-note"]')).toBeNull()
  })

  it('opens People with its invitation for the Invite people verb', async () => {
    auth.admin = true
    useTenantStore.setState({ activeTenant: 't1' })
    useSessionStore.setState({ credentialGeneration: 0 })
    useWorkspaceStore.setState({ activeWorkspace: null })
    useCommandStore.setState({ pendingAction: null, open: false, opener: null })
    const qc = createTestQueryClient()
    qc.setQueryData(queryKeys.whoami, {
      kind: 'user',
      user_id: 'u-1',
      actor: 'u-1',
      display_name: 'Ada',
      superadmin: false,
      grants: [],
    })
    useCommandStore
      .getState()
      .setPendingAction('identity', 'invite', liveCapabilityContext(qc))
    renderAt('', qc)
    expect(
      await screen.findByText('PeopleTab mounted · invite'),
    ).toBeInTheDocument()
    expect(useCommandStore.getState().pendingAction).toBeNull()
  })

  it('tells a person who does not administer the organization that People is not in their role', () => {
    renderAt('')
    expect(screen.queryByText(/PeopleTab mounted/)).toBeNull()
    expect(screen.getByText('People is not in your role')).toBeInTheDocument()
    expect(screen.queryByRole('tablist')).toBeNull()
  })
})
