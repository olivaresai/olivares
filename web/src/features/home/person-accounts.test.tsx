// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

import { afterEach, describe, expect, it, vi } from 'vitest'
import { renderIntel, screen, userEvent, waitFor, within } from '@/test/intel'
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

/** Sign out in the account's row, then the answer in the dialog that asks first. */
async function signOut(row: HTMLElement, answer: 'Sign out' | 'Cancel') {
  await userEvent.click(within(row).getByRole('button', { name: 'Sign out' }))
  const dialog = await screen.findByRole('dialog')
  expect(dialog).toHaveAccessibleName(
    `Sign out of this ${toolName('claude')} account?`,
  )
  expect(dialog).toHaveTextContent(
    'the login and the conversation records in it are removed',
  )
  await userEvent.click(within(dialog).getByRole('button', { name: answer }))
}

describe("A person's accounts, as an administrator sees them", () => {
  // The engine names nobody (`identity` is empty for every account today): the account's state
  // comes from what it does say, never «Not signed in» for a login nobody looked for.
  it.each([
    ['holds a login', { login_present: true }, 'Signed in.', true],
    ['holds none', { login_present: false }, 'Not signed in.', false],
    [
      'the server cannot look, and it was signed in before',
      { last_login_at: '2026-12-20T09:30:00Z' },
      'Last signed in',
      true,
    ],
    [
      'the server cannot look',
      {},
      'This server cannot tell whether it is signed in.',
      true,
    ],
    [
      'it runs on a provider key',
      {
        auth_source: 'managed_injection',
        provider_record_ref: 'prv_1',
        provider_name: 'Team key',
      },
      'API key · Team key',
      false,
    ],
    [
      'its key is no longer there',
      { auth_source: 'managed_injection', provider_record_ref: 'prv_1' },
      'Claude Code runs on an API key, not a sign-in.',
      false,
    ],
    [
      'it is turned off',
      { state: 'disabled', login_present: true },
      'Turned off by an administrator.',
      false,
    ],
    [
      'its home is one the operator keeps',
      { home_mode: 'adopted', login_present: true },
      'Signed in.',
      false,
    ],
  ] as const)('an account: %s', (_name, over, words, signOut) => {
    renderIntel(
      <PersonAccounts accounts={[account({ identity: '', ...over })]} />,
    )
    const row = screen.getByRole('listitem')
    expect(row).toHaveTextContent(words)
    expect(
      within(row).queryAllByRole('button', { name: 'Sign out' }),
    ).toHaveLength(signOut ? 1 : 0)
  })

  it('shows each account by tool with its state, and only a Sign out, in the tenant of the click', async () => {
    const post = vi.spyOn(http, 'post').mockResolvedValue(account())
    renderIntel(
      <PersonAccounts
        accounts={[
          account(),
          account({
            account_ref: 'ppf_ana_2',
            driver: 'codex',
            identity: '',
            login_present: false,
          }),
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
    await signOut(signedIn, 'Sign out')
    expect(post).toHaveBeenCalledExactlyOnceWith(
      '/v1/m/sessions/provider-accounts/ppf_ana/sign-out',
      {},
      { tenant: 't-1' },
    )
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('a Sign out that is cancelled sends nothing', async () => {
    const post = vi.spyOn(http, 'post').mockResolvedValue(account())
    renderIntel(<PersonAccounts accounts={[account()]} />)
    await signOut(screen.getByRole('listitem'), 'Cancel')
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(post).not.toHaveBeenCalled()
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
    await signOut(screen.getByRole('listitem'), 'Sign out')
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'A session on this account is still running.',
    )
  })

  it('a person with an account of many tools shows three, and the rest when asked', async () => {
    const of = (count: number) =>
      Array.from({ length: count }, (_, i) =>
        account({
          account_ref: `ppf_${i}`,
          identity: `a${i}@conservas.example`,
        }),
      )
    const { unmount } = renderIntel(<PersonAccounts accounts={of(9)} />)
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
    const more = screen.getByRole('button', { name: '6 more' })
    expect(more).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(more)
    expect(screen.getAllByRole('listitem')).toHaveLength(9)
    await userEvent.click(screen.getByRole('button', { name: 'Show fewer' }))
    expect(screen.getAllByRole('listitem')).toHaveLength(3)
    unmount()
    // The control never stands for one row it could have drawn.
    renderIntel(<PersonAccounts accounts={of(4)} />)
    expect(screen.getAllByRole('listitem')).toHaveLength(4)
    expect(screen.queryByRole('button', { name: /more/ })).toBeNull()
  })

  it('a person with no account of their own shows nothing', () => {
    renderIntel(<PersonAccounts accounts={[]} />)
    expect(screen.queryByRole('list')).toBeNull()
  })
})
