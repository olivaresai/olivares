// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The stops list declares its own truncation. Here the claim by omission is «this is
// what is frozen», the sentence with which someone decides they can carry on.
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import '@/features/_intel'

const toast = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  warning: vi.fn(),
}))
vi.mock('@/components/ui/toaster', () => ({ toast, Toaster: () => null }))
const authState = vi.hoisted(() => ({
  activeTenant: 't1' as string | null,
  can: (_p: string): boolean => true,
  principal: null as { actor: string; kind: string } | null,
}))
vi.mock('@/lib/auth/context', () => ({ useAuth: () => authState }))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  Link: ({ children, to }: { children: ReactNode; to: string }) => (
    <a href={to}>{children}</a>
  ),
}))

const api = vi.hoisted(() => ({
  list: vi.fn(),
  state: vi.fn(),
}))
vi.mock('./api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('./api')>()
  return { ...actual, killswitchApi: { ...actual.killswitchApi, ...api } }
})

import { killswitchKeys } from './api'
import { calmStateFixture } from './fixtures'
import KillswitchView from './killswitch-view'
import './i18n'

function wrap(ui: ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return {
    qc,
    ...render(<QueryClientProvider client={qc}>{ui}</QueryClientProvider>),
  }
}

beforeEach(() => {
  vi.clearAllMocks()
  authState.can = () => true
  api.state.mockResolvedValue(calmStateFixture)
  api.list.mockResolvedValue({ items: [], has_more: false })
})

describe('Stops — the list says how much is NOT being seen', () => {
  it('asks for the real ceiling of the engine, not the default one', async () => {
    wrap(<KillswitchView />)
    await waitFor(() => expect(api.list).toHaveBeenCalled())
    // FIRES IF: someone removes the `limit` — the engine paginates at 100 silently.
    expect(api.list).toHaveBeenCalledWith({ limit: 1000 })
  })

  it('DECLARES the cut with the figure, and says WHICH thousand they are', async () => {
    api.list.mockResolvedValue({ items: [], has_more: true })
    wrap(<KillswitchView />)
    const aviso = await screen.findByText(/Loaded the first/i)
    expect(aviso.textContent).toMatch(/1000/)
    expect(aviso.textContent).not.toMatch(/\b100\b/)
    const title = aviso.getAttribute('title') ?? ''
    // The page goes by id, NOT by when the stop was lifted.
    expect(title).toMatch(/by id/i)
    expect(title).toMatch(/recent freeze can be missing/i)
    // ⛔ And the negation is EPISTEMOLOGICAL. The earlier version said «what you do not see is not
    //    what is not frozen», and the default query brings `active` AND `reenabled`: an
    //    omitted stop may be precisely a re-enabled one.
    expect(title).toMatch(/does not demonstrate/i)
    expect(title).toMatch(/active and reenabled/i)
  })

  it('and does NOT declare it when there is none — the counterfactual in the other direction', async () => {
    wrap(<KillswitchView />)
    await waitFor(() => expect(api.list).toHaveBeenCalled())
    expect(screen.queryByText(/Loaded the first/i)).not.toBeInTheDocument()
  })

  it('el aviso no sobrevive a un error posterior', async () => {
    api.list.mockResolvedValue({ items: [], has_more: true })
    const { qc } = wrap(<KillswitchView />)
    expect(await screen.findByText(/Loaded the first/i)).toBeInTheDocument()
    api.list.mockRejectedValue(new Error('boom'))
    await qc.refetchQueries()
    await waitFor(() =>
      expect(screen.queryByText(/Loaded the first/i)).not.toBeInTheDocument(),
    )
  })
})

describe('killswitchKeys — the base key is a PREFIX of the filtered one', () => {
  it('invalidating the list reaches the live query with params', async () => {
    // This feature's factory ALREADY used the right form; the witness exists because the
    // day someone changes it to `?? null`, the invalidation silently stops reaching it
    // — which is exactly what happened to me in `security`.
    const qc = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    const viva = killswitchKeys.stops('t1', { limit: 1000 })
    qc.setQueryData(viva, { items: [], has_more: false })
    await qc.invalidateQueries({ queryKey: killswitchKeys.stops('t1') })
    expect(qc.getQueryState(viva)?.isInvalidated).toBe(true)

    // POSITIVE control that the assertion discriminates.
    const ajena = killswitchKeys.state('t1')
    qc.setQueryData(ajena, {})
    await qc.invalidateQueries({ queryKey: killswitchKeys.stops('t1') })
    expect(qc.getQueryState(ajena)?.isInvalidated).toBe(false)
  })
})
