// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { consoleApi } from '@/features/console/api'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { expectEachSendsTenantA } from '@/test/tenant-writes'

const tenantA = { tenant: 'tenant-A' } as const
const sentRequests: Array<{ url: string; tenant: string | null }> = []
let session = 'tenant-B'
const setSession = (tenant: string) => {
  session = tenant
}

beforeEach(() => {
  __resetRefreshState()
  configureApiClient({
    getToken: () => 'olvs_test',
    // The session is in B: a read must still name the A it was handed, and a write naming A is
    // refused, then sent naming A once the session is in A (expectEachSendsTenantA).
    getTenant: () => session,
    onUnauthorized: () => {},
    refreshSession: undefined,
    getExpiresAt: undefined,
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string, init?: RequestInit) => {
      sentRequests.push({
        url,
        tenant: new Headers(init?.headers).get('X-Olivares-Tenant'),
      })
      return new Response(JSON.stringify({ items: [], deleted: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
})

afterEach(() => {
  vi.unstubAllGlobals()
  configureApiClient({
    getToken: () => null,
    getTenant: () => null,
    onUnauthorized: () => {},
    refreshSession: undefined,
    getExpiresAt: undefined,
  })
  __resetRefreshState()
  sentRequests.length = 0
  session = 'tenant-B'
})

describe('the censused console surface forwards its captured tenant', () => {
  it('uses A for every scoped wrapper with the session in B', async () => {
    await expectEachSendsTenantA(
      sentRequests,
      [() => consoleApi.listAgents({ limit: 1 }, tenantA)],
      setSession,
    )

    // Model groups and model access, read, removed and written, are Engineer: the withheld
    // features/model-access/api.ts holds them to the same binding in its own test.

    expect(sentRequests).toHaveLength(1)
    expect(sentRequests).toEqual(
      sentRequests.map(({ url }) => ({ url, tenant: 'tenant-A' })),
    )
  })
})
