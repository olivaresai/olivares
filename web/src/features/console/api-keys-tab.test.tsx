// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// This list contains live credentials. A token omitted by silent truncation still
// authenticates and cannot be revoked from this screen. `handleListTokens`
// (`core/api/handlers_core.go`) uses `parseListQuery` and publishes `has_more`; without
// `limit`, the store paginated at 100 while the screen appeared to show every key.
// The external review identified this as the next high-cost surface.
//
// This file did not previously exist.
import userEvent from '@testing-library/user-event'
import type { ReactElement } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { api, authState } = vi.hoisted(() => ({
  api: {
    listTokens: vi.fn(),
    createToken: vi.fn(),
    revokeToken: vi.fn(),
    rotateToken: vi.fn(),
  },
  authState: {
    activeTenant: 't1' as string | null,
    isSuperadmin: true,
    principal: { aal: 3 } as { aal?: number } | null,
    can: (_p: string): boolean => true,
  },
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@/features/identity/assurance', () => ({
  AAL: { PASSWORD: 1, MFA: 2, HARDWARE: 3 },
  RequireAssurance: ({ children }: { children: React.ReactNode }) => (
    <>{children}</>
  ),
}))
vi.mock('@/components/ui/toaster', () => ({
  toast: { success: vi.fn(), error: vi.fn(), warning: vi.fn() },
  Toaster: () => null,
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, consoleApi: { ...actual.consoleApi, ...api } }
})

import { consoleKeys } from './api'
import { ApiKeysTab } from './api-keys-tab'
import './i18n'

const token = {
  id: 'tok-1',
  name: 'ci',
  prefix: 'olv_ci',
  superadmin: false,
  revoked: false,
  created_at: '2026-07-01T00:00:00Z',
}

function wrap(ui: ReactElement) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>)
}

beforeEach(() => {
  vi.clearAllMocks()
  api.listTokens.mockResolvedValue({ items: [token], has_more: false })
})

describe('ApiKeysTab — el techo se pide y el recorte se declara', () => {
  /**
   * TRANSPORT WITNESS, and here the double matters: `listTokens`' body discarded everything
   * except `include_revoked`, so adding `limit?` to the TYPE would not have been enough — the ceiling
   * would have stayed in the signature without reaching the URL.
   */
  it('el techo llega a la llamada', async () => {
    wrap(<ApiKeysTab />)
    await waitFor(() => expect(api.listTokens).toHaveBeenCalled())
    expect(api.listTokens).toHaveBeenLastCalledWith({ limit: 1000 })
  })

  it('declares the cut with has_more and not without it, with the figure loaded', async () => {
    api.listTokens.mockResolvedValue({ items: [token], has_more: true })
    wrap(<ApiKeysTab />)
    expect(
      await screen.findByText('Loaded 1 keys; there are more'),
    ).toBeVisible()
    // Assert exact cardinality: differently worded duplicate notices pass `findByText`.
    // Review (F-01) counted two here.
    expect(screen.getAllByText(/there are more/i)).toHaveLength(1)

    cleanup()
    api.listTokens.mockResolvedValue({ items: [token], has_more: false })
    wrap(<ApiKeysTab />)
    await screen.findByText('ci')
    expect(screen.queryByText(/Loaded \d+ keys; there are more/i)).toBeNull()
  })

  /** «I could not read» is not «there are more»: the notice does not stay floating over an error. */
  it('a read failure does not draw the notice', async () => {
    api.listTokens.mockRejectedValue(new Error('boom'))
    wrap(<ApiKeysTab />)
    await waitFor(() => expect(api.listTokens).toHaveBeenCalled())
    expect(screen.queryByText(/Loaded \d+ keys; there are more/i)).toBeNull()
  })

  /**
   * ⛔ AND THE CASE THAT REALLY EXERCISES THE GUARD. The one above rejects from the first attempt, so
   * `data` is `undefined` and the cell passes WITHOUT reaching the `!error`; a mutant that
   * removed it caught it and escaped. react-query KEEPS the last good data while flagging the error: that is
   * the real scenario, and without the guard a truncation notice would stay floating over a failure.
   */
  it('un refetch fallido retira el aviso aunque el dato viejo diga has_more', async () => {
    const clave = consoleKeys.tokens('t1', { limit: 1000 })
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: 0 } },
    })
    qc.setQueryData(clave, { items: [token], has_more: true })
    api.listTokens.mockRejectedValue(new Error('boom'))
    render(
      <QueryClientProvider client={qc}>
        <ApiKeysTab />
      </QueryClientProvider>,
    )
    await waitFor(() => expect(api.listTokens).toHaveBeenCalled())
    await waitFor(() => expect(qc.getQueryState(clave)?.error).toBeTruthy())
    expect(screen.queryByText(/Loaded \d+ keys; there are more/i)).toBeNull()
  })
})

it('clears a copied one-time API key when leaving the page', async () => {
  const user = userEvent.setup()
  api.rotateToken.mockResolvedValue({ token: 'synthetic-api-key' })
  wrap(<ApiKeysTab />)
  await user.click(await screen.findByRole('button', { name: 'Rotate' }))
  await user.click(
    within(screen.getByRole('dialog')).getByRole('button', { name: 'Rotate' }),
  )
  await screen.findByText('synthetic-api-key')
  await user.click(screen.getByRole('button', { name: 'Copy' }))
  expect(await navigator.clipboard.readText()).toBe('synthetic-api-key')
  // The test clipboard has no text left to read once it is emptied, so watch the write.
  const write = vi.spyOn(navigator.clipboard, 'writeText')
  window.dispatchEvent(new Event('pagehide'))
  // The clear reads the clipboard before it writes: wait for it to land.
  await waitFor(() => expect(write).toHaveBeenLastCalledWith(''))
})
