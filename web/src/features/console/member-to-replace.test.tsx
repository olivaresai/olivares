// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// dev, «What to replace»: the administrator sees, for a person who left, the secrets their
// sessions were given and the vault items they could read, by name, and the product says to
// replace them: a person who could read a password still knows it.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import en from './i18n/en.json'
import './i18n'

const consoleLocales = Object.fromEntries(
  Object.entries(
    import.meta.glob<typeof en>('./i18n/*.json', {
      eager: true,
      import: 'default',
    }),
  ).map(([path, bundle]) => [/(\w+)\.json$/.exec(path)![1], bundle]),
)

const { api } = vi.hoisted(() => ({
  api: { memberToReplace: vi.fn() },
}))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: 't1' }),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...api } }
})

import { ApiError } from '@/lib/api/errors'
import { MemberToReplaceDialog } from './member-to-replace'

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

const ivan = { userId: 'u-ivan', label: 'ivan@acme.io' }

beforeEach(() => {
  vi.clearAllMocks()
})
afterEach(cleanup)

describe('MemberToReplaceDialog', () => {
  it('lists, by name, the secrets the sessions were given and the vault items the person could read', async () => {
    api.memberToReplace.mockResolvedValue({
      session_secrets: ['env/facturas'],
      vault_items: ['Payroll / portal', 'Suppliers / bank'],
      removed_at: '2026-11-16T10:00:00Z',
    })
    wrap(<MemberToReplaceDialog person={ivan} onClose={() => {}} />)

    const dialog = await screen.findByRole('dialog', {
      name: 'What to replace now that ivan@acme.io has left',
    })
    // The product does not pretend: what was read is still known.
    expect(within(dialog).getByText(en.toReplace.body)).toBeInTheDocument()
    const secrets = await within(dialog).findByRole('list', {
      name: en.toReplace.sessionSecrets,
    })
    expect(
      within(secrets)
        .getAllByRole('listitem')
        .map((li) => li.textContent),
    ).toEqual(['env/facturas'])
    const vault = within(dialog).getByRole('list', {
      name: en.toReplace.vaultItems,
    })
    expect(
      within(vault)
        .getAllByRole('listitem')
        .map((li) => li.textContent),
    ).toEqual(['Payroll / portal', 'Suppliers / bank'])
    expect(api.memberToReplace).toHaveBeenCalledWith(
      'u-ivan',
      expect.objectContaining({ tenant: 't1' }),
    )
  })

  it('says «none» for a list the person held nothing in, and warns when the lists could not be read', async () => {
    api.memberToReplace.mockResolvedValue({
      session_secrets: [],
      vault_items: [],
      unread:
        'the list of what this person could read could not be read before the removal',
      removed_at: '2026-11-16T10:00:00Z',
    })
    wrap(<MemberToReplaceDialog person={ivan} onClose={() => {}} />)

    const dialog = await screen.findByRole('dialog')
    expect(
      await within(dialog).findByText(en.toReplace.unread),
    ).toBeInTheDocument()
    expect(within(dialog).getAllByText(en.toReplace.none)).toHaveLength(2)
    expect(within(dialog).queryByRole('listitem')).toBeNull()
  })

  it('says nothing was kept when no removal or suspension of the person is on record', async () => {
    api.memberToReplace.mockRejectedValue(
      new ApiError(404, 'not_found', 'not found'),
    )
    wrap(<MemberToReplaceDialog person={ivan} onClose={() => {}} />)

    const dialog = await screen.findByRole('dialog')
    expect(
      await within(dialog).findByText(en.toReplace.nothingKept),
    ).toBeInTheDocument()
  })

  it('closes', async () => {
    api.memberToReplace.mockResolvedValue({
      session_secrets: [],
      vault_items: [],
      removed_at: '2026-11-16T10:00:00Z',
    })
    const onClose = vi.fn()
    const user = userEvent.setup()
    wrap(<MemberToReplaceDialog person={ivan} onClose={onClose} />)

    // The footer's Close, after the dialog's own close control.
    const closes = await screen.findAllByRole('button', { name: 'Close' })
    await user.click(closes[closes.length - 1])
    expect(onClose).toHaveBeenCalled()
  })

  it('asks nothing while closed', () => {
    wrap(<MemberToReplaceDialog person={null} onClose={() => {}} />)
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(api.memberToReplace).not.toHaveBeenCalled()
  })

  it('has every sentence in every language the console ships', () => {
    const keys = Object.keys(en.toReplace).sort()
    for (const [lang, bundle] of Object.entries(consoleLocales)) {
      const got = (bundle as { toReplace?: Record<string, string> }).toReplace
      expect(Object.keys(got ?? {}).sort(), lang).toEqual(keys)
      for (const key of keys) expect(got?.[key], `${lang} ${key}`).toBeTruthy()
    }
  })
})
