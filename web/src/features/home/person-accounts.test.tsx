// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, within } from '@/test/intel'
import { http } from '@/lib/api'
import { ApiError } from '@/lib/api/errors'
import { toolName } from '@/lib/api/sessions/engine-tools'
import { PersonAccounts, type OwnedAccount } from './person-accounts'

vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't-1' }),
}))

const at = new Date().toISOString()
const account = (over: Partial<OwnedAccount> = {}): OwnedAccount =>
  ({
    account_ref: 'ppf_ana',
    name: 'Ana',
    driver: 'claude',
    environment_ref: 'env_1',
    state: 'active',
    home_mode: 'managed',
    home_generation: 1,
    home_relative: '',
    isolation_level: 'dedicated',
    auth_source: 'provider_account_home',
    identity: 'ana@conservas.example',
    identity_source: 'tool',
    created_at: at,
    updated_at: at,
    owner_id: 'u-ana',
    ...over,
  }) as OwnedAccount

afterEach(() => vi.restoreAllMocks())

describe("A person's accounts, as an administrator sees them (B1 §2.6)", () => {
  it('shows each account by tool with its state, and only a Sign out, in the tenant of the click', async () => {
    const post = vi.spyOn(http, 'post').mockResolvedValue(account())
    renderIntel(
      <PersonAccounts
        accounts={[
          account(),
          account({ account_ref: 'ppf_ana_2', driver: 'codex', identity: '' }),
        ]}
      />,
    )
    const list = screen.getByRole('list', { name: 'Their accounts' })
    const [signedIn, notSignedIn] = within(list).getAllByRole('listitem')
    expect(signedIn).toHaveTextContent(
      `${toolName('claude')}Signed in as ana@conservas.example`,
    )
    expect(notSignedIn).toHaveTextContent(`${toolName('codex')}Not signed in.`)
    // No Use, Open or Sign in: the state, and a Sign out where there is a login.
    expect(within(notSignedIn).queryByRole('button')).toBeNull()
    expect(within(signedIn).getAllByRole('button')).toHaveLength(1)
    await userEvent.click(
      within(signedIn).getByRole('button', { name: 'Sign out' }),
    )
    expect(post).toHaveBeenCalledWith(
      '/v1/m/sessions/provider-accounts/ppf_ana/sign-out',
      {},
      { tenant: 't-1' },
    )
  })

  it('a session still on the account holds the sign-out, and says so', async () => {
    vi.spyOn(http, 'post').mockRejectedValue(
      new ApiError(
        409,
        'conflict',
        'a session on this account is still running',
      ),
    )
    renderIntel(<PersonAccounts accounts={[account()]} />)
    await userEvent.click(screen.getByRole('button', { name: 'Sign out' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'A session on this account is still running.',
    )
  })

  it('a person with no account of their own shows nothing', () => {
    renderIntel(<PersonAccounts accounts={[]} />)
    expect(screen.queryByRole('list')).toBeNull()
  })
})
