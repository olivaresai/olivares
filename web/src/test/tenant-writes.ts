// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Records every request a test file sends while the session is in tenant B, so the tenant a
// wrapper is handed (A) is told apart from the session's. `expectEachSendsTenantA` runs each
// call with the session in B: a read must name A; a write naming A is refused by the client and
// sends nothing (lib/api/tenant-stamp.ts), and then, with the session in A, it
// must name A. A wrapper that dropped its tenant goes out under B and fails either way.
import { afterEach, beforeEach, expect, vi } from 'vitest'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { TenantMovedError } from '@/lib/api/tenant-stamp'
import { useTenantStore } from '@/stores/tenant'

export const tenantA = { tenant: 'tenant-A' } as const

export type SentRequest = { method: string; url: string; tenant: string | null }

/** Registers the file's hooks; the returned list holds that test's requests. */
export function recordTenantWrites(): SentRequest[] {
  const sent: SentRequest[] = []
  beforeEach(() => {
    __resetRefreshState()
    useTenantStore.getState().setActiveTenant('tenant-B')
    configureApiClient({
      getToken: () => 'olvs_test',
      getTenant: () => useTenantStore.getState().activeTenant,
      onUnauthorized: () => {},
      refreshSession: undefined,
      getExpiresAt: undefined,
    })
    vi.stubGlobal(
      'fetch',
      vi.fn(async (url: string, init?: RequestInit) => {
        sent.push({
          method: init?.method ?? 'GET',
          url,
          tenant: new Headers(init?.headers).get('X-Olivares-Tenant'),
        })
        return new Response(JSON.stringify({ items: [] }), {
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
    useTenantStore.getState().clear()
    sent.length = 0
  })
  return sent
}

export function expectOnlyTenantA(sent: SentRequest[], count: number): void {
  expect(sent).toHaveLength(count)
  expect(sent.map((r) => r.tenant)).toEqual(sent.map(() => 'tenant-A'))
}

/**
 * Runs each call with the session in B and requires that the tenant it was handed, A, is the
 * one that reaches the engine: a read goes out naming A; a write is refused with nothing sent
 * and then, with the session moved to A, goes out naming A. One request per call. The session is
 * left in B.
 */
export async function expectEachSendsTenantA(
  sent: Array<{ tenant: string | null }>,
  calls: Array<() => Promise<unknown>>,
  setSession: (tenant: string) => void = (tenant) =>
    useTenantStore.getState().setActiveTenant(tenant),
): Promise<void> {
  for (const [i, call] of calls.entries()) {
    setSession('tenant-B')
    const before = sent.length
    const refused = await call().then(
      () => false,
      (err: unknown) => err instanceof TenantMovedError,
    )
    if (refused) {
      expect(sent.length, `call ${i}: a refused write sent nothing`).toBe(
        before,
      )
      setSession('tenant-A')
      await call().catch(() => undefined)
      setSession('tenant-B')
    }
    expect(sent.length, `call ${i}: one request`).toBe(before + 1)
    expect(sent[sent.length - 1].tenant, `call ${i}: the tenant handed`).toBe(
      'tenant-A',
    )
  }
}
