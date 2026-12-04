// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The real client wired to the real tenant store, as app/providers.tsx wires it, with every
// request recorded and answered: what a test switches in the store is what the client reads,
// so a write that reaches the network names the tenant it went to.
import { afterEach, beforeEach, vi } from 'vitest'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { useTenantStore } from '@/stores/tenant'

export type SentRequest = { method: string; url: string; tenant: string | null }

export interface TenantSession {
  /** Every request that reached the network, in order. */
  sent: SentRequest[]
  /** The writes among them. */
  writes: () => SentRequest[]
  /** Answers a request: the default is 200 `{ items: [] }`. */
  answer: (
    respond: (req: SentRequest) => Response | Promise<Response> | undefined,
  ) => void
  /** Holds the next write at a renewal of the credential, during which the person switches to
   * `tenant`; the client then replays it. */
  switchDuringRenewal: (tenant: string) => void
}

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}
const jsonResponse = json

/** Registers the file's hooks; the session starts in tenant-A. */
export function tenantSession(): TenantSession {
  const sent: SentRequest[] = []
  let respond: (
    req: SentRequest,
  ) => Response | Promise<Response> | undefined = () => undefined
  beforeEach(() => {
    __resetRefreshState()
    useTenantStore.getState().setActiveTenant('tenant-A')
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
        const req = {
          method: init?.method ?? 'GET',
          url: String(url),
          tenant: new Headers(init?.headers).get('X-Olivares-Tenant'),
        }
        sent.push(req)
        return (await respond(req)) ?? json({ items: [] })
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
    respond = () => undefined
  })
  return {
    sent,
    writes: () => sent.filter((r) => r.method !== 'GET'),
    answer: (fn) => {
      respond = fn
    },
    switchDuringRenewal: (tenant) => {
      // The first write is answered 401 (an expired credential); while the client renews it, the
      // person switches tenant; the client then replays the same write.
      let renewed = false
      respond = (req) =>
        req.method !== 'GET' && !renewed
          ? jsonResponse({ error: { code: 'unauthenticated' } }, 401)
          : undefined
      configureApiClient({
        refreshSession: async () => {
          renewed = true
          useTenantStore.getState().setActiveTenant(tenant)
          return true
        },
      })
    },
  }
}

export { jsonResponse }
