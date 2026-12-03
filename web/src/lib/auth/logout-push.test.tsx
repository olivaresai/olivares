// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { act, cleanup, render, waitFor } from '@testing-library/react'
import { useEffect } from 'react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { AuthProvider, useAuth, type AuthContextValue } from './context'

const logout = vi.hoisted(() => vi.fn())
vi.mock('@/lib/api/endpoints', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api/endpoints')>()
  return {
    ...actual,
    authApi: {
      ...actual.authApi,
      logout,
      whoami: async () => ({
        kind: 'user',
        user_id: 'person-a',
        grants: [{ tenant: 'tenant-a', role: 'owner', permissions: [] }],
        superadmin: false,
      }),
    },
  }
})

let auth: AuthContextValue
let client: QueryClient
const order: string[] = []
const unsubscribe = vi.fn()

function Consumer() {
  const value = useAuth()
  useEffect(() => {
    auth = value
  })
  return null
}

beforeEach(() => {
  order.length = 0
  logout.mockReset().mockImplementation(async () => {
    order.push('logout')
  })
  unsubscribe.mockReset().mockImplementation(async () => {
    order.push('unsubscribe')
    return true
  })
  vi.stubGlobal('PushManager', function PushManager() {})
  vi.stubGlobal('Notification', { permission: 'granted' })
  vi.stubGlobal('navigator', {
    serviceWorker: {
      getRegistration: async () => ({
        pushManager: {
          getSubscription: async () => ({
            endpoint: 'https://fcm.googleapis.com/fcm/send/logout-test',
            unsubscribe,
          }),
        },
      }),
    },
  })
  vi.spyOn(http, 'delete').mockImplementation(async () => {
    expect(useSessionStore.getState().csrfToken).toBe('test-csrf')
    order.push('delete-device')
    return undefined as never
  })
  useSessionStore.getState().setSession({
    csrfToken: 'test-csrf',
    sessionId: 'session-a',
    expiresAt: new Date(Date.now() + 3_600_000).toISOString(),
  })
  useTenantStore.getState().setActiveTenant('tenant-a')
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <AuthProvider>
        <Consumer />
      </AuthProvider>
    </QueryClientProvider>,
  )
})

afterEach(() => {
  cleanup()
  client.clear()
  useSessionStore.getState().clear()
  useTenantStore.getState().clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('deletes this device and unsubscribes before revoking the authenticated session', async () => {
  await waitFor(() => expect(auth.status).toBe('authenticated'))
  await act(async () => auth.logout())
  expect(order).toEqual(['delete-device', 'unsubscribe', 'logout'])
  expect(http.delete).toHaveBeenCalledWith(
    expect.stringMatching(
      /^\/v1\/m\/sessions\/push\/subscriptions\/[0-9a-f]{64}$/,
    ),
    undefined,
    expect.objectContaining({ askedIn: 'tenant-a' }),
  )
  expect(useSessionStore.getState().csrfToken).toBeNull()
})

it('still signs out when the browser refuses to unsubscribe', async () => {
  await waitFor(() => expect(auth.status).toBe('authenticated'))
  unsubscribe.mockRejectedValue(new Error('Browser refused'))
  await act(async () => auth.logout())
  expect(logout).toHaveBeenCalledTimes(1)
  expect(useSessionStore.getState().csrfToken).toBeNull()
})
