// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A row whose tool says it is not installed: on AI tools the deployment administrator
// installs it from the row itself (the page's own review, as its Install menu starts it),
// and the command stays beside the button; anywhere else the row names the command alone.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({
    activeTenant: 't1',
    can: () => true,
    isSuperadmin: true,
    principal: { user_id: 'u1', aal: 1 },
  }),
}))
const signIn = vi.hoisted(() => ({
  status: vi.fn(),
  start: vi.fn(),
  code: vi.fn(),
  get: vi.fn(),
  cancel: vi.fn(),
}))
vi.mock('@/features/first-hour/api', async (orig) => ({
  ...((await orig()) as object),
  signInApi: signIn,
}))

import { InstallToolContext, type InstallToolAction } from './install-tool'
import { ProviderAccountSignIn } from './provider-account-signin'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'

const account: ProviderAccountDTO = {
  account_ref: 'ppf_x',
  name: 'antigravity-b',
  driver: 'antigravity',
  environment_ref: 'xenv_1',
  state: 'active',
  home_mode: 'managed',
  home_generation: 0,
  home_relative: '',
  isolation_level: 'shared',
  auth_source: 'provider_account_home',
  identity: '',
  identity_source: 'none',
  created_at: '2026-10-01T10:00:00Z',
  updated_at: '2026-10-01T10:00:00Z',
}

function mount(installTool: InstallToolAction | null) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <InstallToolContext.Provider value={installTool}>
        <ProviderAccountSignIn account={account} />
      </InstallToolContext.Provider>
    </QueryClientProvider>,
  )
}

beforeEach(() => {
  vi.clearAllMocks()
  signIn.status.mockResolvedValue({
    driver: 'antigravity',
    installed: false,
    signed_in: false,
  })
})

describe('A row whose tool is not installed', () => {
  it('installs it from the row on AI tools, with the command beside the button', async () => {
    const review = vi.fn()
    mount({ review })
    const install = await screen.findByRole('button', {
      name: 'Install Antigravity',
    })
    expect(screen.getByText('Not installed')).toBeInTheDocument()
    expect(
      screen.getByText('olivares tool install antigravity'),
    ).toBeInTheDocument()
    await userEvent.click(install)
    expect(review).toHaveBeenCalledOnce()
    expect(review).toHaveBeenCalledWith('antigravity')
    expect(signIn.start).not.toHaveBeenCalled()
  })

  it('says why no install can be planned now, and plans none', async () => {
    const review = vi.fn()
    mount({ review, disabledReason: 'Installing…' })
    const install = await screen.findByRole('button', {
      name: 'Install Antigravity',
    })
    expect(install).toHaveAttribute('aria-disabled', 'true')
    expect(install).toHaveAccessibleDescription('Installing…')
    expect(screen.getByText('Installing…')).toBeVisible()
    await userEvent.click(install)
    expect(review).not.toHaveBeenCalled()
  })

  it('names only the command where no install is offered', async () => {
    mount(null)
    expect(
      await screen.findByText('olivares tool install antigravity'),
    ).toBeInTheDocument()
    expect(screen.getByText('Not installed')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: /^Install/ }),
    ).not.toBeInTheDocument()
  })

  it('offers no install once the tool is installed', async () => {
    signIn.status.mockResolvedValue({
      driver: 'antigravity',
      installed: true,
      signed_in: false,
    })
    mount({ review: vi.fn() })
    expect(await screen.findByText('Not signed in')).toBeInTheDocument()
    expect(
      screen.queryByRole('button', { name: 'Install Antigravity' }),
    ).not.toBeInTheDocument()
    expect(
      screen.queryByText('olivares tool install antigravity'),
    ).not.toBeInTheDocument()
  })
})
