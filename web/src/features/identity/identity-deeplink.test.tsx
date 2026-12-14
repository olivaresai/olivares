// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// People with the panels a licensed build adds (PANEL_EXTENSIONS.identityTabs). People is one
// page (CONCEPT §1.1); a licensed build may add panels of its own beside it, and only then
// does the page draw a tab strip: People first, then each panel the person may open, each
// reachable by its `?tab=` link. A tab change REPLACES the history entry and keeps the rest
// of the address. The panels and People are stubbed: what is under test is which one a URL
// selects.
import {
  createTestQueryClient,
  renderWithProviders,
  withTestLicense,
} from '@/test/intel'
import type { QueryClient } from '@tanstack/react-query'
import { screen } from '@testing-library/react'
import { queryKeys } from '@/lib/api/query'
import { liveCapabilityContext } from '@/lib/auth/capabilities'
import { useCommandStore } from '@/stores/command'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { useWorkspaceStore } from '@/stores/workspace'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import './i18n'

import { fakeRouter } from '@/test/fake-router'

// Two panels as the licensed overlay offers them: one every reader of identities may open,
// one only a workspace administrator may.
vi.mock('@/features/extensions', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/extensions')>()),
  PANEL_EXTENSIONS: {
    identityTabs: [
      {
        id: 'handovers',
        group: 'people',
        permission: 'sessions:workspace:admin',
        label: () => 'Handovers',
        Component: () => <div>Handovers mounted</div>,
      },
      {
        id: 'posture',
        group: 'posture',
        permission: 'governance:identity:read',
        label: () => 'Key & residency posture',
        Component: () => <div>Posture mounted</div>,
      },
    ],
  },
}))

const navigate = vi.fn()
vi.mock('@tanstack/react-router', async () => ({
  ...(await import('@/test/fake-router')).fakeRouterModule(),
  useNavigate: () => navigate,
  // No RouterProvider in this test: the shared Tabs strip consults useRouter, and the real
  // hook answers undefined here (console-tab-scroll-restoration R2, 2026-09-06).
  useRouter: () => undefined,
}))

// People is an organization admin's; by default this principal reads identities and is
// not one.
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
  // The view listens for its ⌘K verb (Invite people), whose authority reads the query
  // cache, so it mounts inside a client as it does in the app.
  return renderWithProviders(<IdentityView />, {
    queryClient: withTestLicense(client ?? createTestQueryClient(), 'business'),
    auth: {
      can: (p: string) =>
        p === 'governance:identity:read' ||
        ((p === 'tenant:admin' ||
          p === 'membership:write' ||
          p === 'sessions:workspace:admin') &&
          auth.admin),
      activeTenant: 't1',
    },
  })
}

const tabNames = () => screen.getAllByRole('tab').map((t) => t.textContent)

beforeEach(() => {
  fakeRouter.reset('/identity')
  navigate.mockClear()
  auth.admin = false
})

describe('People with the panels a licensed build adds', () => {
  it('draws one strip: People first, then the panels the person may open', () => {
    auth.admin = true
    renderAt('')
    expect(screen.getAllByRole('tablist')).toHaveLength(1)
    expect(tabNames()).toEqual([
      'People',
      'Handovers',
      'Key & residency posture',
    ])
    expect(screen.getByText('PeopleTab mounted')).toBeInTheDocument()
  })

  it('opens a panel by its link', () => {
    auth.admin = true
    renderAt('?tab=posture')
    expect(screen.getByText('Posture mounted')).toBeInTheDocument()
    expect(screen.queryByText('PeopleTab mounted')).toBeNull()
  })

  it('opens People for an address that names no tab it offers', () => {
    auth.admin = true
    renderAt('?tab=inventory')
    expect(screen.getByText('PeopleTab mounted')).toBeInTheDocument()
  })

  it('offers anyone else the panels they may open, and no People', () => {
    renderAt('')
    expect(tabNames()).toEqual(['Key & residency posture'])
    expect(screen.getByText('Posture mounted')).toBeInTheDocument()
    expect(screen.queryByText(/PeopleTab mounted/)).toBeNull()
  })
})

describe('People with panels — the URL follows a manual tab change', () => {
  it('writes the new tab, REPLACING the history entry rather than pushing one', async () => {
    const user = userEvent.setup()
    auth.admin = true
    renderAt('')
    await user.click(screen.getByRole('tab', { name: 'Handovers' }))

    expect(navigate).toHaveBeenCalledTimes(1)
    const arg = navigate.mock.calls[0]![0] as {
      search: (p: Record<string, unknown>) => Record<string, unknown>
      replace: boolean
      resetScroll: boolean
    }
    expect(arg.replace).toBe(true)
    expect(arg.search({ q: 'svc' })).toEqual({ q: 'svc', tab: 'handovers' })
    // Out of scroll restoration too, like the console's setter: a tab switch is not a
    // page change (console-tab-scroll-restoration, 2026-09-06).
    expect(arg.resetScroll).toBe(false)
  })

  it('does NOT navigate on the initial deep-linked render', () => {
    // Non-firing direction: writing while reading would fight the caller's own navigation.
    auth.admin = true
    renderAt('?tab=posture')
    expect(navigate).not.toHaveBeenCalled()
  })
})

describe('People with panels — the Invite people verb', () => {
  it('opens People with its onboarding dialog requested in invite mode', async () => {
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
    renderAt('?tab=posture', qc)
    expect(
      await screen.findByText('PeopleTab mounted · invite'),
    ).toBeInTheDocument()
    expect(useCommandStore.getState().pendingAction).toBeNull()
  })

  it('opens People with the invite dialog requested when linked with ?action=invite', async () => {
    auth.admin = true
    renderAt('?action=invite')
    expect(
      await screen.findByText('PeopleTab mounted · invite'),
    ).toBeInTheDocument()
    expect(navigate).toHaveBeenCalledWith(
      expect.objectContaining({ replace: true, resetScroll: false }),
    )
  })

  it('does not request the invite dialog from ?action=invite for a non-administrator', () => {
    auth.admin = false
    renderAt('?action=invite')
    expect(screen.queryByText(/PeopleTab mounted/)).toBeNull()
  })
})
