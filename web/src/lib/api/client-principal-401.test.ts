// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A 401 that belongs to a principal who is gone by now never signs out the one who
// is signed in. Between the 401's arrival and the sign-out there are two awaits (the error
// body and the credential refresh); another person may sign in during either.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { ApiError } from './errors'
import { __resetRefreshState, apiFetch, configureApiClient } from './client'

let epoch: number
let onUnauthorized: ReturnType<typeof vi.fn>
let refresh: { resolve: (ok: boolean) => void } | null

const unauthenticated = (body?: ReadableStream<Uint8Array>) =>
  new Response(
    body ??
      JSON.stringify({ error: { code: 'unauthenticated', message: 'no' } }),
    { status: 401, headers: { 'Content-Type': 'application/json' } },
  )

beforeEach(() => {
  __resetRefreshState()
  epoch = 1
  refresh = null
  onUnauthorized = vi.fn()
  configureApiClient({
    getToken: () => null,
    getCSRFToken: () => 'csrf',
    getTenant: () => null,
    getExpiresAt: () => null,
    getPrincipalEpoch: () => epoch,
    onUnauthorized: onUnauthorized as () => void,
    refreshSession: () =>
      new Promise<boolean>((resolve) => {
        refresh = { resolve }
      }),
  })
})

afterEach(() => {
  configureApiClient({
    getPrincipalEpoch: undefined,
    refreshSession: undefined,
    onUnauthorized: () => {},
  })
  vi.unstubAllGlobals()
})

it('a 401 whose refresh ends after another person signed in does not sign that person out', async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => unauthenticated()),
  )
  const request = apiFetch('/v1/m/rows')
  await vi.waitFor(() => expect(refresh).not.toBeNull())
  epoch = 2 // B signs in while A's refresh is out
  refresh!.resolve(false)
  await expect(request).rejects.toBeInstanceOf(ApiError)
  expect(onUnauthorized).not.toHaveBeenCalled()
})

it('a 401 whose body is read after another person signed in does not sign that person out', async () => {
  let push!: (chunk: string) => void
  let end!: () => void
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      push = (chunk) => controller.enqueue(new TextEncoder().encode(chunk))
      end = () => controller.close()
    },
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => unauthenticated(body)),
  )
  configureApiClient({ refreshSession: undefined })
  const request = apiFetch('/v1/m/rows')
  push('{"error":{"code":"unauthenticated",')
  await new Promise((r) => setTimeout(r, 0))
  epoch = 2 // B signs in while A's error body is still arriving
  push('"message":"no"}}')
  end()
  await expect(request).rejects.toBeInstanceOf(ApiError)
  expect(onUnauthorized).not.toHaveBeenCalled()
})

it("the current principal's own 401 still signs out", async () => {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => unauthenticated()),
  )
  const request = apiFetch('/v1/m/rows')
  await vi.waitFor(() => expect(refresh).not.toBeNull())
  refresh!.resolve(false)
  await expect(request).rejects.toMatchObject({ status: 401 })
  expect(onUnauthorized).toHaveBeenCalledTimes(1)
})
