// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// EVERY GOVERNANCE WRITE GOES TO THE TENANT IT WAS ASKED FOR, whatever tenant is active when it
// leaves. A write paused offline and resumed after a tenant switch must
// still land in the tenant that pressed the button, so each write takes the tenant as an
// argument and sends it as the request's tenant header. Here the client's active tenant is
// another one; the header must still name the tenant the call was given. The last case is
// the control: a call without a tenant goes out under the active one, so the test tells the
// two apart.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { configureApiClient } from '@/lib/api/client'
import { TenantMovedError } from '@/lib/api/tenant-stamp'
import { governanceApi } from './api'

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

const WRITES: [string, () => Promise<unknown>][] = [
  [
    'unbindAgentIdentity',
    () => governanceApi.unbindAgentIdentity('a1', ORIGIN),
  ],
  ['createPolicy', () => governanceApi.createPolicy({} as never, ORIGIN)],
  ['updatePolicy', () => governanceApi.updatePolicy('p1', {} as never, ORIGIN)],
  ['deletePolicy', () => governanceApi.deletePolicy('p1', ORIGIN)],
  ['createApproval', () => governanceApi.createApproval({} as never, ORIGIN)],
  ['decide', () => governanceApi.decide('ap1', {} as never, ORIGIN)],
  ['cancelApproval', () => governanceApi.cancelApproval('ap1', ORIGIN)],
  ['sweepApprovals', () => governanceApi.sweepApprovals(ORIGIN)],
  [
    'classifyAgentRisk',
    () => governanceApi.classifyAgentRisk({} as never, ORIGIN),
  ],
  [
    'setAgentRiskTier',
    () => governanceApi.setAgentRiskTier('r1', {} as never, ORIGIN),
  ],
  ['reviewAgentRisk', () => governanceApi.reviewAgentRisk('r1', ORIGIN)],
]

describe('a governance write is sent under the tenant it was given', () => {
  it.each(WRITES)('%s', async (_name, write) => {
    // Asked in t-origin with the session in t-active: refused, never sent. A wrapper
    // that dropped its tenant would go out under the session's and fail here.
    await expect(write()).rejects.toBeInstanceOf(TenantMovedError)
    expect(requests.filter((r) => r.url.includes('/v1/m/'))).toEqual([])
    // With the session in t-origin, the request names it.
    configureApiClient({ getTenant: () => 't-origin' })
    await write().catch(() => undefined)
    expect(tenantOf()).toBe('t-origin')
  })
})
