// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, vi } from 'vitest'
import { identityApi } from '@/features/identity/api'
import { SettingsSectionNavigation } from '@/components/layout/settings-section-navigation'
import { SettingsPage as SettingsContent } from '@/app/pages/settings'
import { fakeRouter } from './fake-router'
import { oneKey, readPolicy, state } from './settings-sign-in-state'

export { readPolicy, state } from './settings-sign-in-state'

// The section navigation lives in the shell sidebar, not in the page: mount it beside the content.
export function SettingsPage() {
  return (
    <>
      <SettingsSectionNavigation />
      <SettingsContent />
    </>
  )
}

// A section click moves the address the page reads, so the router double keeps one location.
vi.mock('@tanstack/react-router', async () =>
  (await import('@/test/fake-router')).fakeRouterModule(),
)
vi.mock('@/lib/auth/context', async () => {
  const { state } = await import('@/test/settings-sign-in-state')
  return {
    useAuth: () => ({
      principal: {
        kind: 'user',
        user_id: 'user-one',
        aal: 1,
        amr: state.amr,
        admin_step_up: 'none',
        step_up_satisfied: state.satisfied,
        session_ttl_seconds: 43200,
      },
      isSuperadmin: state.admin,
      can: (permission: string) => {
        const tenantAdmin = state.tenantAdmin ?? state.admin
        if (permission === 'tenant:admin') return tenantAdmin
        if (permission === 'token:read') return tenantAdmin && !state.department
        return permission === 'system:admin' && state.admin
      },
      activeTenant: 'tenant-one',
      grants: [],
    }),
  }
})
// An edition's own sign-in card, as the identity page's login tab offered it.
vi.mock('@/features/extensions', async (original) => {
  const actual = await original<typeof import('@/features/extensions')>()
  return {
    ...actual,
    PANEL_EXTENSIONS: {
      ...actual.PANEL_EXTENSIONS,
      identityLoginCards: [
        { id: 'hardware-key', Component: () => 'Hardware key card' },
        {
          id: 'admin-card',
          permission: 'system:admin',
          Component: () => 'Admin card',
        },
      ],
    },
  }
})
// Single sign-on is Business (I4, I7): a build that holds it fills the edition seam with its
// set-up and its live state, stubbed here, and a Business licence reads them.
vi.mock('@/features/edition-slots', async (original) => {
  const actual = await original<typeof import('@/features/edition-slots')>()
  return {
    EDITION_SLOTS: {
      ...actual.EDITION_SLOTS,
      IdentitySSO: () => 'SSO set-up',
      IdentityFederation: () => 'SSO live state',
    },
  }
})
vi.mock('@/features/console/commercial-edition', async (original) => {
  const actual =
    await original<typeof import('@/features/console/commercial-edition')>()
  const { state } = await import('@/test/settings-sign-in-state')
  return {
    ...actual,
    useLicensedCapability: (
      minimum: Parameters<typeof actual.useLicensedCapability>[0],
    ) =>
      state.business === undefined
        ? actual.useLicensedCapability(minimum)
        : { readsStored: state.business, canAuthor: state.business },
  }
})
vi.mock('@/features/console/api-keys-tab', () => ({
  ApiKeysTab: () => 'API keys of this organization',
}))
vi.mock('@/lib/hooks/use-server-info', async () => {
  const { state } = await import('@/test/settings-sign-in-state')
  return {
    useServerInfo: () => ({
      isSuccess: state.success,
      data: {
        edition: state.build,
        licensed_edition: state.tier,
        license: { status: state.status },
        sso_providers: state.providers,
      },
    }),
  }
})
vi.mock('@/features/identity/api', async (original) => {
  const { oneKey } = await import('@/test/settings-sign-in-state')
  return {
    ...(await original<typeof import('@/features/identity/api')>()),
    identityApi: {
      ownPasswordStatus: vi.fn(async () => ({
        local_password: true,
        changed_at: new Date(Date.now() - 120 * 86_400_000).toISOString(),
      })),
      pivStatus: vi.fn(async () => ({ configured: false, presented: false })),
      webauthnCredentials: vi.fn(async () => oneKey),
      authSessions: vi.fn(async () => ({ items: [] })),
      authSessionDelete: vi.fn(async () => undefined),
      pairSession: vi.fn(async () => ({
        token: 'one-time-secret',
        expires_at: '2026-10-28T00:00:00Z',
      })),
    },
    totpApi: {
      status: vi.fn(async () => ({
        enrolled: false,
        recovery_codes_remaining: 0,
      })),
      policy: vi.fn(async () => ({ require_for_admins: false })),
    },
  }
})

beforeEach(() => {
  vi.mocked(identityApi.ownPasswordStatus)
    .mockReset()
    .mockResolvedValue({
      local_password: true,
      changed_at: new Date(Date.now() - 120 * 86_400_000).toISOString(),
    })
  state.admin = true
  state.tenantAdmin = undefined
  state.department = false
  state.business = undefined
  state.build = 'community'
  state.tier = 'community'
  state.status = 'none'
  state.success = true
  readPolicy.mockReset()
  readPolicy.mockResolvedValue({
    require_sso: false,
    enforced_by: 'unavailable',
  })
  state.satisfied = true
  state.amr = ['pwd']
  state.providers = []
  vi.mocked(identityApi.webauthnCredentials).mockResolvedValue(oneKey)
  vi.mocked(identityApi.authSessions).mockClear()
  vi.mocked(identityApi.authSessions).mockResolvedValue({ items: [] })
  vi.mocked(identityApi.authSessionDelete).mockClear()
  fakeRouter.reset('/settings')
})

export async function openSignInSettings(
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } }),
) {
  const settings = () => (
    <QueryClientProvider client={client}>
      <SettingsPage />
    </QueryClientProvider>
  )
  const view = render(settings())
  await userEvent.click(screen.getByRole('button', { name: 'Sign-in' }))
  return () => view.rerender(settings())
}

export function methodRow(name: string) {
  const methods = screen.getByRole('region', { name: 'Sign-in methods' })
  return within(methods).getByText(name).closest('[data-slot="boxed-list-row"]')
}
