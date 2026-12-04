// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person's own account whose sign-in the vendor revoked (measured by real use: the engine
// answered signed_in false, last_signed_in_at kept, ended_reason credential_refused, and the
// console showed only «Usage unknown»). Its owner's row says Expired, in amber, says why, and
// offers Sign in, on the account's own routes; nobody else is asked on the operator's routes.
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ principal: 'u_noah', superadmin: false }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: () => true,
    isSuperadmin: auth.superadmin,
    principal: { user_id: auth.principal, aal: 1 },
  }),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  Toaster: () => null,
}))
const api = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  getAccount: vi.fn(),
  listProfiles: vi.fn(),
  listBindings: vi.fn(),
  listRuns: vi.fn(),
}))
vi.mock('@/lib/api/sessions/api', async (orig) => {
  const real = (await orig()) as Record<string, unknown>
  return { ...real, agentOpsApi: { ...(real.agentOpsApi as object), ...api } }
})
vi.mock('@/features/edition-slots', () => ({ EDITION_SLOTS: {} }))
const operator = vi.hoisted(() => ({
  status: vi.fn(),
  start: vi.fn(),
  code: vi.fn(),
  get: vi.fn(),
  cancel: vi.fn(),
}))
const own = vi.hoisted(() => ({
  status: vi.fn(),
  start: vi.fn(),
  code: vi.fn(),
  get: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: operator,
  ownSignInApi: () => own,
}))

import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { createTestQueryClient } from '@/test/intel'
import { ProviderAccountsPanel } from './provider-accounts-panel'

const noahs: ProviderAccountDTO = {
  account_ref: 'ppf_noah',
  name: 'claude',
  driver: 'claude',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'managed',
  home_generation: 1,
  home_relative: '',
  isolation_level: 'dedicated',
  auth_source: 'provider_account_home',
  owner_id: 'u_noah',
  identity: '',
  identity_source: 'none',
  created_at: '2026-11-21T09:00:00Z',
  updated_at: '2026-11-21T09:00:00Z',
}

function mount() {
  const qc = createTestQueryClient()
  return render(
    <QueryClientProvider client={qc}>
      <ProviderAccountsPanel />
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.principal = 'u_noah'
  auth.superadmin = false
  api.listAccounts.mockResolvedValue({ items: [noahs], has_more: false })
  api.getAccount.mockResolvedValue(noahs)
  api.listProfiles.mockResolvedValue({ items: [], has_more: false })
  own.status.mockResolvedValue({
    driver: 'claude',
    installed: true,
    signed_in: false,
    last_signed_in_at: '2026-11-21T14:00:00Z',
    ended_reason: 'credential_refused',
  })
})

describe('a revoked sign-in on its owner’s account row', () => {
  it('says Expired, why it ended, and offers Sign in on the account’s own routes', async () => {
    const user = userEvent.setup()
    mount()
    const row = (await screen.findByText('claude')).closest('tr') as HTMLElement
    expect(await within(row).findByText('Expired')).toBeInTheDocument()
    expect(
      within(row).getByText(/the tool no longer accepts its sign-in/),
    ).toBeInTheDocument()
    await user.click(within(row).getByRole('button', { name: /^Sign in/ }))
    // Its sheet holds the sign-in, on the account's own routes, for its owner.
    const sheet = await screen.findByRole('dialog')
    await waitFor(() => expect(own.status).toHaveBeenCalled())
    expect(await within(sheet).findByText('Not signed in')).toBeInTheDocument()
    expect(
      within(sheet).getByRole('button', { name: /sign in/i }),
    ).toBeInTheDocument()
    expect(operator.status).not.toHaveBeenCalled()
  })

  it('is not asked of the operator’s routes by anyone but its owner', async () => {
    auth.principal = 'u_emma'
    auth.superadmin = true
    mount()
    await screen.findByText('claude')
    await screen.findByText(/Usage unknown/)
    expect(screen.queryByText('Expired')).toBeNull()
    expect(own.status).not.toHaveBeenCalled()
    expect(operator.status).not.toHaveBeenCalled()
  })
})
