// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A request sent with an agent's exchanged credential (`delegatedBearer`) carries that credential
// and nothing of the person's session: no CSRF token of theirs, no renewal, no replay and no
// sign-out when the agent's credential is refused; and it follows no redirect.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { ApiError } from './errors'
import { InvariantError } from './invariant-error'
import { __resetRefreshState, apiFetch, configureApiClient } from './client'

const fetcher = vi.fn()
const refresh = vi.fn(async () => true)
const onUnauthorized = vi.fn()

beforeEach(() => {
  __resetRefreshState()
  vi.clearAllMocks()
  vi.stubGlobal('fetch', fetcher)
  configureApiClient({
    getToken: () => 'person-token',
    getCSRFToken: () => 'person-csrf',
    getTenant: () => 'acme',
    // The person's session is about to expire: an ordinary request would renew it first.
    getExpiresAt: () => new Date(Date.now() + 1000).toISOString(),
    onUnauthorized,
    refreshSession: refresh,
  })
})

afterEach(() => {
  configureApiClient({ refreshSession: undefined, onUnauthorized: () => {} })
  vi.unstubAllGlobals()
})

it("sends the agent's credential, not the person's, and follows no redirect", async () => {
  fetcher.mockResolvedValueOnce(
    new Response(JSON.stringify({ ok: true }), {
      status: 201,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
  await apiFetch('/v1/m/rows', {
    method: 'POST',
    body: {},
    tenant: 'acme',
    delegatedBearer: 'agent-token',
  })
  const [, init] = fetcher.mock.calls[0]
  expect(init.headers.get('Authorization')).toBe('Bearer agent-token')
  expect(init.headers.get('X-CSRF-Token')).toBeNull()
  expect(init.headers.get('X-Olivares-Tenant')).toBe('acme')
  expect(init.redirect).toBe('error')
  expect(refresh).not.toHaveBeenCalled()
})

it("a refusal of the agent's credential neither renews nor signs out the person", async () => {
  fetcher.mockResolvedValue(
    new Response(
      JSON.stringify({ error: { code: 'unauthenticated', message: 'no' } }),
      { status: 401, headers: { 'Content-Type': 'application/json' } },
    ),
  )
  await expect(
    apiFetch('/v1/m/rows', {
      method: 'POST',
      body: {},
      tenant: 'acme',
      delegatedBearer: 'agent-token',
    }),
  ).rejects.toBeInstanceOf(ApiError)
  expect(fetcher).toHaveBeenCalledOnce()
  expect(refresh).not.toHaveBeenCalled()
  expect(onUnauthorized).not.toHaveBeenCalled()
})

it("an empty agent credential sends nothing, never the person's cookie alone", async () => {
  await expect(
    apiFetch('/v1/m/rows', {
      method: 'POST',
      body: {},
      tenant: 'acme',
      delegatedBearer: '',
    }),
  ).rejects.toBeInstanceOf(InvariantError)
  expect(fetcher).not.toHaveBeenCalled()
})

it('an ordinary request still carries the session and its CSRF token (control)', async () => {
  fetcher.mockResolvedValueOnce(
    new Response(JSON.stringify({ ok: true }), {
      status: 200,
      headers: { 'Content-Type': 'application/json' },
    }),
  )
  await apiFetch('/v1/m/rows', { method: 'POST', body: {}, tenant: 'acme' })
  const [, init] = fetcher.mock.calls.at(-1)!
  expect(init.headers.get('Authorization')).toBe('Bearer person-token')
  expect(init.headers.get('X-CSRF-Token')).toBe('person-csrf')
  expect(init.redirect).toBeUndefined()
})
