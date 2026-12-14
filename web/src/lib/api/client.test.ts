// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  __resetRefreshState,
  apiFetch,
  apiFetchRaw,
  configureApiClient,
  http,
} from './client'
import { ApiError, NetworkError } from './errors'
import { TenantMovedError } from './tenant-stamp'

let lastUrl: string | undefined
let lastInit: RequestInit | undefined

function mock(
  status: number,
  body?: unknown,
  headers: Record<string, string> = {},
) {
  globalThis.fetch = vi.fn(async (url: string, init?: RequestInit) => {
    lastUrl = String(url)
    lastInit = init
    const h = new Headers({ 'Content-Type': 'application/json', ...headers })
    return new Response(
      body === undefined || status === 204 ? null : JSON.stringify(body),
      {
        status,
        headers: h,
      },
    )
  }) as never
}

function header(name: string): string | null {
  return new Headers(lastInit?.headers).get(name)
}

afterEach(() => {
  configureApiClient({
    getToken: () => null,
    getTenant: () => null,
    onUnauthorized: () => {},
    refreshSession: undefined,
    getExpiresAt: undefined,
  })
  __resetRefreshState()
  lastUrl = undefined
  lastInit = undefined
})

describe('apiFetch', () => {
  it('attaches the bearer token and tenant header for authenticated requests', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    mock(200, { ok: true })
    await apiFetch('/v1/agents')
    expect(header('Authorization')).toBe('Bearer olvs_abc')
    expect(header('X-Olivares-Tenant')).toBe('tenant-1')
  })

  it('does not attach auth headers for anonymous requests', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    mock(200, { setup_required: false })
    await apiFetch('/v1/server-info', { anonymous: true })
    expect(header('Authorization')).toBeNull()
    expect(header('X-Olivares-Tenant')).toBeNull()
  })

  it('honors an explicit per-request tenant override on a read', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    mock(200, {})
    await apiFetch('/v1/tokens', { tenant: 'tenant-2' })
    expect(header('X-Olivares-Tenant')).toBe('tenant-2')
  })

  // A write goes only to the session's tenant; naming another is refused.
  it('refuses a write that names a tenant other than the session one', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    mock(201, {})
    await expect(
      apiFetch('/v1/tokens', { method: 'POST', body: {}, tenant: 'tenant-2' }),
    ).rejects.toBeInstanceOf(TenantMovedError)
  })

  it('appends defined query params and omits undefined', async () => {
    mock(200, { items: [] })
    await http.get('/v1/agents', { query: { limit: 50, cursor: undefined } })
    expect(lastUrl).toBe('/v1/agents?limit=50')
  })

  // A REPEATABLE engine filter (e.g. /v1/audit's exclude_action) is only repeatable
  // if the client emits it that way. The regression this forbids is silent and only
  // hits the second entry onwards: `String(['a','b'])` is the single value "a,b",
  // which the engine reads as one prefix and matches nothing — a filter that appears
  // to work with one value and quietly stops with two.
  it('repeats an array query param instead of comma-joining it', async () => {
    mock(200, { items: [] })
    await http.get('/v1/audit', {
      query: { limit: 10, exclude_action: ['audit.read', 'noise.'] },
    })
    expect(lastUrl).toBe(
      '/v1/audit?limit=10&exclude_action=audit.read&exclude_action=noise.',
    )
  })

  it('omits an EMPTY array rather than sending a blank occurrence', async () => {
    mock(200, { items: [] })
    await http.get('/v1/audit', { query: { limit: 10, exclude_action: [] } })
    expect(lastUrl).toBe('/v1/audit?limit=10')
  })

  it('returns the parsed body on success', async () => {
    mock(200, { version: 'dev' })
    const out = await http.get<{ version: string }>('/v1/server-info', {
      anonymous: true,
    })
    expect(out.version).toBe('dev')
  })

  it('resolves to undefined for a 204 response', async () => {
    mock(204)
    const out = await http.delete('/v1/tokens/abc')
    expect(out).toBeUndefined()
  })

  it('maps the error envelope to an ApiError with code, status and request id', async () => {
    mock(
      404,
      { error: { code: 'not_found', message: 'missing' } },
      { 'X-Request-ID': 'req-9' },
    )
    await expect(http.get('/v1/agents/x')).rejects.toMatchObject({
      status: 404,
      code: 'not_found',
      requestId: 'req-9',
    })
  })

  it('copies Retry-After from the failing response and leaves it unset otherwise', async () => {
    mock(
      503,
      { error: { code: 'rate_limited', message: 'slow' } },
      { 'Retry-After': '30' },
    )
    await expect(http.get('/v1/console/sources/diff')).rejects.toMatchObject({
      status: 503,
      code: 'rate_limited',
      retryAfter: '30',
    })
    mock(502, { error: { code: 'upstream', message: 'down' } })
    const missed = await http.get('/v1/console/sources/diff').then(
      () => null,
      (error: unknown) => error,
    )
    expect(missed).toBeInstanceOf(ApiError)
    expect((missed as ApiError).retryAfter).toBeUndefined()
  })

  // A session start the tool refused was answered 502 in the engine's envelope, and the
  // console sent it eight times more, each one starting the tool again (nine POST
  // /v1/m/sessions/runs in a minute). The engine's own 502 is its answer, not a proxy's.
  it("does not send an idempotent request again after the engine's own 502", async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    mock(502, {
      error: {
        code: 'module_error',
        message: 'the provider refused session/new for this launch',
      },
    })
    await expect(
      http.post(
        '/v1/m/sessions/runs',
        { tool: 'qwen-code' },
        { idempotent: true, headers: { 'Idempotency-Key': 'run-1' } },
      ),
    ).rejects.toMatchObject({ status: 502, code: 'module_error' })
    expect(globalThis.fetch).toHaveBeenCalledTimes(1)
  })

  it('still sends an idempotent request again after a 502 from a proxy in front', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    let calls = 0
    globalThis.fetch = vi.fn(async () => {
      calls++
      return calls === 1
        ? new Response('<html>502 Bad Gateway</html>', {
            status: 502,
            headers: { 'Content-Type': 'text/html' },
          })
        : new Response(JSON.stringify({ ok: true }), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          })
    }) as never
    await expect(
      http.post(
        '/v1/m/sessions/runs',
        { tool: 'qwen-code' },
        { idempotent: true, headers: { 'Idempotency-Key': 'run-2' } },
      ),
    ).resolves.toEqual({ ok: true })
    expect(calls).toBe(2)
  })

  it('calls onUnauthorized on an authenticated 401', async () => {
    const onUnauthorized = vi.fn()
    configureApiClient({ getToken: () => 'olvs_x', onUnauthorized })
    mock(401, { error: { code: 'unauthenticated', message: 'no' } })
    await expect(http.get('/v1/auth/whoami')).rejects.toBeInstanceOf(ApiError)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  // ── credential refresh on a 401 ────────────────────────────────────────────────
  //
  // ⛔ Until today an authenticated 401 went straight to onUnauthorized: session deleted, /login,
  //    and the operator's half-finished work lost. An EXPIRED session and a REVOKED one are
  //    distinct facts and only one should cost work.

  it('rotates the credential and REPLAYS the request on a recoverable 401', async () => {
    const onUnauthorized = vi.fn()
    let n = 0
    globalThis.fetch = vi.fn(async () => {
      n += 1
      if (n === 1)
        return new Response(
          JSON.stringify({
            error: { code: 'unauthenticated', message: 'expired' },
          }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        )
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }) as never
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession,
    })

    await expect(http.get('/v1/auth/whoami')).resolves.toEqual({ ok: true })
    expect(refreshSession).toHaveBeenCalledTimes(1)
    expect(n).toBe(2)
    // And the direction that must NOT fire: a recovered 401 does not close the session.
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it('closes the session when refresh CANNOT renew (revoked)', async () => {
    const onUnauthorized = vi.fn()
    const refreshSession = vi.fn(async () => false)
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession,
    })
    mock(401, { error: { code: 'unauthenticated', message: 'revoked' } })

    await expect(http.get('/v1/auth/whoami')).rejects.toBeInstanceOf(ApiError)
    expect(refreshSession).toHaveBeenCalledTimes(1)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it('retries ONCE only: a persistent 401 does not loop', async () => {
    // ⛔ THE CAP IS DETECTED QUICKLY ON PURPOSE. Without `yaReintentado` the recursion has no
    //    brake at all, and a cell that only asserts the count gets STUCK until
    //    the runner kills it: red, yes, but unreadable and slow. The mock cuts off at the fourth
    //    call, so the regression comes out with a message that says what happened.
    const onUnauthorized = vi.fn()
    const refreshSession = vi.fn(async () => true)
    let llamadas = 0
    globalThis.fetch = vi.fn(async () => {
      llamadas += 1
      if (llamadas > 3)
        throw new Error(
          `the client retried ${llamadas} times: the ONE-retry cap is missing`,
        )
      return new Response(
        JSON.stringify({
          error: { code: 'unauthenticated', message: 'still no' },
        }),
        { status: 401, headers: { 'Content-Type': 'application/json' } },
      )
    }) as never
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession,
    })

    await expect(http.get('/v1/auth/whoami')).rejects.toBeInstanceOf(ApiError)
    expect(llamadas).toBe(2) // the original + ONE retry, never more
    expect(refreshSession).toHaveBeenCalledTimes(1)
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it('does NOT refresh on a 401 from /v1/auth/refresh itself', async () => {
    const onUnauthorized = vi.fn()
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession,
    })
    mock(401, { error: { code: 'unauthenticated', message: 'session over' } })

    await expect(
      apiFetch('/v1/auth/refresh', { method: 'POST' }),
    ).rejects.toBeInstanceOf(ApiError)
    expect(refreshSession).not.toHaveBeenCalled()
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it('⭐ A SINGLE refresh serves FIVE concurrent 401 responses', async () => {
    // This is the cell that keeps the fix from being worse than the defect. The engine ROTATES the
    // credential: the old one dies as soon as the new one is issued (core/api/api_test.go:316).
    // Five independent refreshes would rotate five times, the first four credentials
    // would die on the spot and the operator would end up out anyway, having burned five
    // rotations.
    const onUnauthorized = vi.fn()
    const vistos = new Set<string>()
    let primeraTanda = true
    globalThis.fetch = vi.fn(async (url: string) => {
      const u = String(url)
      if (primeraTanda && !vistos.has(u)) {
        vistos.add(u)
        return new Response(
          JSON.stringify({
            error: { code: 'unauthenticated', message: 'expired' },
          }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        )
      }
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }) as never
    let refrescos = 0
    const refreshSession = vi.fn(async () => {
      refrescos += 1
      await new Promise((r) => setTimeout(r, 5))
      primeraTanda = false
      return true
    })
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession,
    })

    const rutas = ['/a', '/b', '/c', '/d', '/e']
    const res = await Promise.all(rutas.map((r) => http.get(r)))
    expect(res).toEqual(rutas.map(() => ({ ok: true })))
    expect(refrescos).toBe(1)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  // ── renewal BEFORE expiring ─────────────────────────────────────────────────
  //
  // ⛔ THESE ARE THE CELLS OF THE REAL FIX, and they exist because the retry on 401
  //    does NOT solve the case that C07-02 names. Measured in the engine: the authenticator rejects
  //    an expired session (core/auth/authenticator.go:140) and `RefreshSession` explicitly
  //    refuses to resurrect it (`:572`, «refresh extends a live session, it never
  //    resurrects a dead one»). When a request gets a 401 BECAUSE the token expired, the
  //    refresh with that same token also gets a 401. Only renewing BEFORE helps.

  it('renews before the request when the session is about to expire', async () => {
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => 'olvs_x',
      refreshSession,
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
    })
    mock(200, { ok: true })
    await expect(http.get('/v1/auth/whoami')).resolves.toEqual({ ok: true })
    expect(refreshSession).toHaveBeenCalledTimes(1)
  })

  it('does NOT renew when plenty of margin remains', async () => {
    // The control that keeps this from renewing on every request: if it always fires, it rotates the
    // credential constantly and is worse than not renewing.
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => 'olvs_x',
      refreshSession,
      getExpiresAt: () => new Date(Date.now() + 3_600_000).toISOString(),
    })
    mock(200, { ok: true })
    await expect(http.get('/v1/auth/whoami')).resolves.toEqual({ ok: true })
    expect(refreshSession).not.toHaveBeenCalled()
  })

  it('does NOT renew without an expiry date or with an unreadable one', async () => {
    const refreshSession = vi.fn(async () => true)
    for (const exp of [null, 'no-es-una-fecha']) {
      configureApiClient({
        getToken: () => 'olvs_x',
        refreshSession,
        getExpiresAt: () => exp,
      })
      mock(200, { ok: true })
      await expect(http.get('/v1/x')).resolves.toEqual({ ok: true })
    }
    expect(refreshSession).not.toHaveBeenCalled()
  })

  it('does NOT renew on an anonymous request', async () => {
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => null,
      refreshSession,
      getExpiresAt: () => new Date(Date.now() + 1_000).toISOString(),
    })
    mock(200, { ok: true })
    await expect(
      apiFetch('/v1/auth/login', { method: 'POST', body: {}, anonymous: true }),
    ).resolves.toEqual({ ok: true })
    expect(refreshSession).not.toHaveBeenCalled()
  })

  it('five requests about to expire renew ONCE', async () => {
    let refrescos = 0
    const refreshSession = vi.fn(async () => {
      refrescos += 1
      await new Promise((r) => setTimeout(r, 5))
      return true
    })
    let exp = new Date(Date.now() + 30_000).toISOString()
    configureApiClient({
      getToken: () => 'olvs_x',
      refreshSession,
      getExpiresAt: () => exp,
    })
    globalThis.fetch = vi.fn(async () => {
      exp = new Date(Date.now() + 3_600_000).toISOString()
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }) as never
    await Promise.all(['/a', '/b', '/c', '/d', '/e'].map((r) => http.get(r)))
    expect(refrescos).toBe(1)
  })

  it('does NOT call onUnauthorized for an anonymous 401 (e.g. a bad login)', async () => {
    const onUnauthorized = vi.fn()
    configureApiClient({ onUnauthorized })
    mock(401, { error: { code: 'unauthenticated', message: 'bad creds' } })
    await expect(
      apiFetch('/v1/auth/login', { method: 'POST', body: {}, anonymous: true }),
    ).rejects.toBeInstanceOf(ApiError)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it('exposes isForbidden on a 403', async () => {
    mock(403, { error: { code: 'forbidden', message: 'nope' } })
    await expect(http.get('/v1/access-edges')).rejects.toSatisfy(
      (e: unknown) => e instanceof ApiError && e.isForbidden,
    )
  })

  // A handler may attach EXTRA structured fields to the error envelope beyond
  // code/message — the workflow graph validator's `step_ref` anchors a
  // validation failure to one node of the DAG. They must survive to
  // ApiError.details, so a caller reads the machine-readable anchor instead of
  // re-parsing the human message (which is prose and may be reworded).
  it('carries extra structured error fields through to ApiError.details', async () => {
    mock(400, {
      error: {
        code: 'invalid_request',
        message: 'step deploy: depends_on references unknown step ghost',
        step_ref: 'deploy',
      },
    })
    await expect(http.get('/v1/m/orchestration/workflows/x')).rejects.toSatisfy(
      (e: unknown) =>
        e instanceof ApiError &&
        e.detailString('step_ref') === 'deploy' &&
        e.details.step_ref === 'deploy',
    )
  })

  it('leaves details empty (never code/message) when the envelope has no extras', async () => {
    mock(400, { error: { code: 'invalid_request', message: 'bad' } })
    await expect(http.get('/v1/access-edges')).rejects.toSatisfy(
      (e: unknown) =>
        e instanceof ApiError &&
        Object.keys(e.details).length === 0 &&
        e.detailString('step_ref') === undefined,
    )
  })

  it('reports a non-string or empty structured detail as absent', async () => {
    mock(400, {
      error: { code: 'invalid_request', message: 'bad', step_ref: 42 },
    })
    await expect(http.get('/v1/access-edges')).rejects.toSatisfy(
      (e: unknown) =>
        e instanceof ApiError && e.detailString('step_ref') === undefined,
    )
  })

  it('throws a NetworkError when the request never returns', async () => {
    globalThis.fetch = vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }) as never
    await expect(
      http.get('/v1/server-info', { anonymous: true }),
    ).rejects.toBeInstanceOf(NetworkError)
  })

  // The engine cannot serve `items: null` any more (core/api/listresponse.go plus
  // its static and clean-install gates). These pin the console's half of the same
  // contract: a violating response is REPORTED, never rendered as "empty".
  it('rejects a 200 whose list envelope carries items:null instead of crashing the view', async () => {
    mock(200, { items: null, has_more: false })
    await expect(http.get('/v1/m/compliance/evidence')).rejects.toSatisfy(
      (e: unknown) =>
        e instanceof ApiError &&
        e.code === 'invalid_response' &&
        e.status === 200 &&
        e.message.includes('/v1/m/compliance/evidence') &&
        e.detailString('path') === '/v1/m/compliance/evidence',
    )
  })

  it('does not substitute an empty list for the invalid response', async () => {
    // Masking would make "the server answered wrongly" and "you have no legal
    // holds" the same screen. In a compliance console that is the worse failure.
    mock(200, { items: null, has_more: false })
    await expect(http.get('/v1/m/compliance/holds')).rejects.toBeInstanceOf(
      ApiError,
    )
  })

  it('rejects every non-array items shape, not only null', async () => {
    // The original check named `null` because that was the shape the engine could
    // once produce. Any other wrong shape breaks the same promise, and a consumer
    // writing `data?.items ?? []` renders all of them as "you have no rows" — the
    // precise confusion this guard exists to prevent.
    for (const items of [{}, 'nope', 42, true] as unknown[]) {
      mock(200, { items, has_more: false })
      await expect(http.get('/v1/m/compliance/evidence')).rejects.toSatisfy(
        (e: unknown) => e instanceof ApiError && e.code === 'invalid_response',
      )
    }
  })

  it('passes a well-formed empty page through untouched', async () => {
    mock(200, { items: [], has_more: false })
    await expect(http.get('/v1/m/compliance/evidence')).resolves.toEqual({
      items: [],
      has_more: false,
    })
  })

  it('leaves a non-list response with an unrelated null field alone', async () => {
    // `acceptance_rate` is a declared value-or-nothing number; only the `items`
    // envelope key is a promise of an array.
    mock(200, { totals: { acceptance_rate: null }, items: [] })
    await expect(http.get('/v1/m/adoption/summary')).resolves.toEqual({
      totals: { acceptance_rate: null },
      items: [],
    })
  })
})

it('cookie transport pins CSRF and rejects caller-supplied bearer authority', async () => {
  configureApiClient({
    getToken: () => null,
    getCSRFToken: () => 'csrf_fixture',
    getTenant: () => null,
  })
  mock(200, {})
  try {
    await apiFetch('/v1/auth/whoami', {
      sessionEffects: 'none',
      headers: { Authorization: 'Bearer forged', 'X-CSRF-Token': 'forged' },
    })
    const headers = new Headers(
      vi.mocked(fetch).mock.calls.at(-1)?.[1]?.headers,
    )
    expect(headers.has('Authorization')).toBe(false)
    expect(headers.get('X-CSRF-Token')).toBe('csrf_fixture')
  } finally {
    configureApiClient({ getCSRFToken: undefined })
  }
})

describe('apiFetchRaw', () => {
  it('returns the response unread so a download keeps the exact bytes', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'tenant-1',
    })
    globalThis.fetch = vi.fn(async (url: string, init?: RequestInit) => {
      lastUrl = String(url)
      lastInit = init
      return new Response('a,b\n1,2\n', {
        status: 200,
        headers: { 'Content-Type': 'text/csv' },
      })
    }) as never
    const res = await apiFetchRaw('/v1/m/finops/spend/export', {
      query: { format: 'focus' },
      headers: { Accept: 'text/csv' },
    })
    expect(await res.text()).toBe('a,b\n1,2\n')
    expect(lastUrl).toBe('/v1/m/finops/spend/export?format=focus')
    expect(header('Accept')).toBe('text/csv')
    expect(header('Authorization')).toBe('Bearer olvs_abc')
    expect(header('X-Olivares-Tenant')).toBe('tenant-1')
  })

  it('renews a session about to expire before the download goes out', async () => {
    const refreshSession = vi.fn(async () => true)
    configureApiClient({
      getToken: () => 'olvs_x',
      refreshSession,
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
    })
    mock(200, {})
    await apiFetchRaw('/v1/audit/export')
    expect(refreshSession).toHaveBeenCalledTimes(1)
  })

  it('maps the error envelope to an ApiError like every other request', async () => {
    mock(
      403,
      { error: { code: 'step_up_required', message: 'step up' } },
      { 'X-Request-ID': 'req-9' },
    )
    const err = await apiFetchRaw('/v1/console/support-bundle', {
      method: 'POST',
    }).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({
      status: 403,
      code: 'step_up_required',
      requestId: 'req-9',
    })
  })

  it('rotates the credential and replays a download on a recoverable 401', async () => {
    const onUnauthorized = vi.fn()
    let n = 0
    globalThis.fetch = vi.fn(async () => {
      n += 1
      if (n === 1)
        return new Response(
          JSON.stringify({ error: { code: 'unauthenticated', message: 'x' } }),
          { status: 401, headers: { 'Content-Type': 'application/json' } },
        )
      return new Response('bytes', { status: 200 })
    }) as never
    configureApiClient({
      getToken: () => 'olvs_x',
      onUnauthorized,
      refreshSession: vi.fn(async () => true),
    })
    const res = await apiFetchRaw('/v1/audit/export')
    expect(await res.text()).toBe('bytes')
    expect(n).toBe(2)
    expect(onUnauthorized).not.toHaveBeenCalled()
  })

  it('signs out on a 401 the refresh cannot recover', async () => {
    const onUnauthorized = vi.fn()
    configureApiClient({ getToken: () => 'olvs_x', onUnauthorized })
    mock(401, { error: { code: 'unauthenticated', message: 'revoked' } })
    await expect(apiFetchRaw('/v1/audit/export')).rejects.toBeInstanceOf(
      ApiError,
    )
    expect(onUnauthorized).toHaveBeenCalledTimes(1)
  })

  it('throws a NetworkError when the download never returns', async () => {
    globalThis.fetch = vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }) as never
    await expect(apiFetchRaw('/v1/audit/export')).rejects.toBeInstanceOf(
      NetworkError,
    )
  })
})
