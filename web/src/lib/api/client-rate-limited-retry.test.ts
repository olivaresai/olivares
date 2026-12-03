// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { afterEach, describe, expect, it, vi } from 'vitest'
import { __resetRefreshState, apiFetch, configureApiClient } from './client'
import { ApiError } from './errors'

const limited = () =>
  new Response(
    JSON.stringify({
      error: { code: 'rate_limited', message: 'Too many requests' },
    }),
    {
      status: 429,
      headers: { 'Content-Type': 'application/json', 'Retry-After': '1' },
    },
  )
const created = () =>
  new Response(JSON.stringify({ ok: true }), {
    status: 201,
    headers: { 'Content-Type': 'application/json' },
  })

afterEach(() => {
  vi.useRealTimers()
  configureApiClient({
    getToken: () => null,
    getTenant: () => null,
    onUnauthorized: () => {},
  })
  __resetRefreshState()
})

// The engine's limiter answers before any handler runs, so a write it refuses was not
// applied: a person's keystroke, input or decision refused with 429 rate_limited is sent
// again after Retry-After instead of being lost, and the person hears of it only when it
// still cannot be sent.
describe('a write the rate limiter refused', () => {
  it('is sent again after Retry-After, in the same form, and resolves', async () => {
    vi.useFakeTimers()
    configureApiClient({ getToken: () => 'olvs_abc', getTenant: () => 't1' })
    const answers = [limited(), limited(), created()]
    const bodies: unknown[] = []
    globalThis.fetch = vi.fn(async (_url: string, init?: RequestInit) => {
      bodies.push(init?.body)
      return answers.shift() as Response
    }) as never
    const done = apiFetch<{ ok: boolean }>('/v1/x/input', {
      method: 'POST',
      body: { data: 'a' },
    })
    await vi.advanceTimersByTimeAsync(5000)
    await expect(done).resolves.toEqual({ ok: true })
    expect(bodies).toEqual(['{"data":"a"}', '{"data":"a"}', '{"data":"a"}'])
  })

  it('reaches the person only once it still cannot be sent', async () => {
    vi.useFakeTimers()
    configureApiClient({ getToken: () => 'olvs_abc', getTenant: () => 't1' })
    globalThis.fetch = vi.fn(async () => limited()) as never
    const done = apiFetch('/v1/x/input', {
      method: 'POST',
      body: { data: 'a' },
    })
    const outcome = done.catch((e: unknown) => e)
    await vi.advanceTimersByTimeAsync(120_000)
    const err = await outcome
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(429)
    expect(vi.mocked(globalThis.fetch).mock.calls.length).toBeGreaterThan(2)
  })
})
