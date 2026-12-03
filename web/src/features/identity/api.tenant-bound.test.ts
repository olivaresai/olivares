// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// AN ACCOUNT WRITE GOES TO THE TENANT IT WAS ASKED FOR, whatever tenant is active when it
// leaves. A write paused offline and resumed after a tenant switch must
// still land in the tenant that pressed the button, so each write takes the tenant as an
// argument and sends it as the request's tenant header. Here the client's active tenant is
// another one; the header must still name the tenant the call was given. The request must carry the original tenant.
// The sign-in writes (pairing, WebAuthn, PIV, a person's own TOTP) belong to the person, not
// a tenant: they are exempt, with their engine lines, in docs/tenant-bound-writes-exemptions.txt.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { configureApiClient } from '@/lib/api/client'
import { TenantMovedError } from '@/lib/api/tenant-stamp'
import { totpApi } from './api'

const ORIGIN = { tenant: 't-origin' }
const ACTIVE = 't-active'

let requests: { url: string; init: RequestInit | undefined }[] = []
const realFetch = globalThis.fetch

beforeEach(() => {
  requests = []
  configureApiClient({ getTenant: () => ACTIVE })
  globalThis.fetch = vi.fn(async (url: string, init?: RequestInit) => {
    requests.push({ url: String(url), init })
    return new Response('{}', {
      status: 200,
      headers: new Headers({ 'Content-Type': 'application/json' }),
    })
  }) as never
})

afterEach(() => {
  globalThis.fetch = realFetch
  configureApiClient({ getTenant: () => null })
  vi.restoreAllMocks()
})

/** The tenant header of the one request the call made to the engine. */
function tenantOf(): string | null {
  const sent = requests.filter((r) => r.url.includes('/v1/'))
  expect(sent, 'exactly one engine request').toHaveLength(1)
  return new Headers(sent[0].init?.headers).get('X-Olivares-Tenant')
}

// A reset asked in the captured tenant is refused once the session is in another one,
// never sent; with the session there, it names it.
it('refuses a TOTP reset for the captured tenant after the active tenant changes', async () => {
  await expect(totpApi.userReset('u1', ORIGIN)).rejects.toBeInstanceOf(
    TenantMovedError,
  )
  expect(requests.filter((r) => r.url.includes('/v1/'))).toEqual([])
  configureApiClient({ getTenant: () => ORIGIN.tenant })
  await totpApi.userReset('u1', ORIGIN)
  expect(tenantOf()).toBe(ORIGIN.tenant)
})
