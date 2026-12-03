// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { ApiError } from '@/lib/api/errors'
import { useSessionEmail } from './session-email'

const fixture = vi.hoisted(() => ({ tenant: 't1', get: vi.fn() }))
vi.mock('@/lib/auth/context', () => ({
  useAuth: () => ({ activeTenant: fixture.tenant }),
}))
vi.mock('@/lib/api/client', async (original) => ({
  ...(await original<typeof import('@/lib/api/client')>()),
  http: { get: fixture.get },
}))

let client: QueryClient
const wrapper = ({ children }: { children: ReactNode }) => (
  <QueryClientProvider client={client}>{children}</QueryClientProvider>
)

beforeEach(() => {
  fixture.tenant = 't1'
  fixture.get.mockReset()
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

it('answers the address email goes to, read for the tenant', async () => {
  fixture.get.mockResolvedValue({ address: 'alice@example.org' })
  const { result } = renderHook(() => useSessionEmail(), { wrapper })
  await waitFor(() =>
    expect(result.current).toEqual({
      state: 'ready',
      address: 'alice@example.org',
    }),
  )
  expect(fixture.get).toHaveBeenCalledExactlyOnceWith(
    '/v1/m/sessions/email',
    expect.objectContaining({ tenant: 't1' }),
  )
})

it('says email is unavailable when the server has no mail settings (503)', async () => {
  fixture.get.mockRejectedValue(
    new ApiError(503, 'unavailable', 'email needs mail settings'),
  )
  const { result } = renderHook(() => useSessionEmail(), { wrapper })
  await waitFor(() => expect(result.current).toEqual({ state: 'unavailable' }))
})

it('is loading first, and a failure that is not 503 is not called unavailable', async () => {
  fixture.get.mockRejectedValue(new ApiError(500, 'internal', 'boom'))
  const { result } = renderHook(() => useSessionEmail(), { wrapper })
  expect(result.current).toEqual({ state: 'loading' })
  await waitFor(() => expect(result.current).toEqual({ state: 'failed' }))
})

it('reads again for another tenant', async () => {
  fixture.get.mockResolvedValue({ address: 'alice@example.org' })
  const { result, rerender } = renderHook(() => useSessionEmail(), {
    wrapper,
  })
  await waitFor(() => expect(result.current.state).toBe('ready'))
  fixture.tenant = 't2'
  rerender()
  await waitFor(() => expect(fixture.get).toHaveBeenCalledTimes(2))
  expect(fixture.get).toHaveBeenLastCalledWith(
    '/v1/m/sessions/email',
    expect.objectContaining({ tenant: 't2' }),
  )
})
