// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { __resetRefreshState, apiFetch, configureApiClient } from './client'

/**
 * The renewal does not renew itself.
 *
 * ⛔ THE POINT OF THESE CASES IS THE REAL WIRING. The witnesses that already existed replace
 *    `refreshSession` with a function that resolves a boolean and never re-enters the client
 *    — which is why the defect lived here unseen. In production the renewal is another
 *    `apiFetch('/v1/auth/refresh')` (`app/providers.tsx`), so the test's shape has to be
 *    that one or it is not measuring the system.
 */

let envios: string[] = []

function respondeSiempre200(): void {
  globalThis.fetch = vi.fn(async (url: string) => {
    envios.push(String(url))
    return new Response(
      JSON.stringify({
        token: 'olvs_nuevo',
        session_id: 's1',
        expires_at: new Date(Date.now() + 30_000).toISOString(),
      }),
      {
        status: 200,
        headers: new Headers({ 'Content-Type': 'application/json' }),
      },
    )
  }) as never
}

/** The wiring of `app/providers.tsx`: the renewal is ANOTHER request of the same client. */
function cableadoReal(veces: { n: number }): () => Promise<boolean> {
  return async () => {
    veces.n++
    await apiFetch('/v1/auth/refresh', { method: 'POST' })
    return true
  }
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
  envios = []
})

describe('renewal does not renew itself', () => {
  it('with the REAL wiring, one request triggers ONE renewal and TWO sends', async () => {
    const veces = { n: 0 }
    respondeSiempre200()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      // Always inside the margin: it is the state in which the renewal fires, and it was the one that
      // turned each renewal into the next one.
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: cableadoReal(veces),
    })

    await apiFetch('/v1/agents')

    // Bounds: the renewal HAPPENED (otherwise the case does not measure the re-entry) …
    expect(veces.n).toBe(1)
    // … and exactly two requests went out: the refresh and the real one.
    expect(envios).toEqual(['/v1/auth/refresh', '/v1/agents'])
  })

  it('the refresh request itself does not trigger a prior renewal', async () => {
    const veces = { n: 0 }
    respondeSiempre200()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: cableadoReal(veces),
    })

    await apiFetch('/v1/auth/refresh', { method: 'POST' })

    expect(veces.n).toBe(0)
    expect(envios).toEqual(['/v1/auth/refresh'])
  })

  it('COUNTERFACTUAL · another auth route DOES renew first (the predicate discriminates)', async () => {
    const veces = { n: 0 }
    respondeSiempre200()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: cableadoReal(veces),
    })

    // ⛔ A neighbor of the refresh route but a different one. The predicate compares the EXACT path —the
    //    parameters travel separately via `opts.query`—, so a sibling such as
    //    `/v1/auth/refresh-policy` would indeed renew. Measured in the engine: the only route REGISTERED under
    //    that prefix is `POST /auth/refresh` (`core/api/server.go`); the literal also appears in
    //    OpenAPI, generated SDKs and tests, which are not routes.
    await apiFetch('/v1/auth/login', { method: 'POST', body: {} })

    expect(veces.n).toBe(1)
  })

  it('if REFRESH answers 401 inside another request, everything finishes — it does not hang', async () => {
    // ⛔ THE ADVERSARIAL CROSS-CHECK POINTED THIS CASE OUT, and the failure it guards is NOT seen by counting
    //    sends: it is seen because the promise **never resolves**. A one-condition mutant
    //    (`esLaRutaDeRenovacion(path) && !refreshInFlight`) lets exactly this path through
    //    —the exclusion does not apply because a flight already exists— and then the refresh's own 401 asks for
    //    `refreshOnce()`, which hands it back the flight it is part of: a circular wait. The previous 41
    //    cases stayed green with that mutant in place.
    const veces = { n: 0 }
    globalThis.fetch = vi.fn(async (url: string) => {
      envios.push(String(url))
      return new Response(
        JSON.stringify({ error: { code: 'unauthenticated', message: 'no' } }),
        {
          status: 401,
          headers: new Headers({ 'Content-Type': 'application/json' }),
        },
      )
    }) as never
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      onUnauthorized: () => {},
      refreshSession: cableadoReal(veces),
    })

    const carrera = await Promise.race([
      apiFetch('/v1/agents').then(
        () => 'resuelta',
        () => 'rechazada',
      ),
      new Promise<string>((r) => setTimeout(() => r('COLGADA'), 300)),
    ])

    // Bounds: the renewal was attempted (that is, the path was exercised) and there were sends.
    expect(veces.n).toBe(1)
    expect(envios.length).toBeGreaterThanOrEqual(2)
    // And the verdict: it finishes. A 401 is an ending; staying pending is not.
    expect(carrera).toBe('rechazada')
  })

  it('five concurrent requests share ONE single renewal', async () => {
    const veces = { n: 0 }
    respondeSiempre200()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: cableadoReal(veces),
    })

    await Promise.all([
      apiFetch('/v1/a'),
      apiFetch('/v1/b'),
      apiFetch('/v1/c'),
      apiFetch('/v1/d'),
      apiFetch('/v1/e'),
    ])

    expect(veces.n).toBe(1)
    expect(envios).toHaveLength(6) // the refresh + the five
  })

  it('a `refreshSession` that requests ANOTHER route does not start a second renewal', async () => {
    // ⛔ THIS ONE GUARDS THE SYNCHRONOUS WINDOW, which the route guard does NOT cover. A renewal that
    //    takes the chance to re-read something —`/v1/whoami`, say— calls `apiFetch` from its own
    //    synchronous prefix, and that route is not excluded: without the phase flag,
    //    `refreshInFlight` is still `null` in there and starts another renewal, and another.
    //    Measured without the flag: 50 renewals and 49 sends before giving up.
    const veces = { n: 0 }
    respondeSiempre200()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => 'org-A',
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: async () => {
        veces.n++
        await apiFetch('/v1/whoami')
        return true
      },
    })

    await apiFetch('/v1/agents')

    // Bounds: it renewed ONCE and the number of sends is that of the three real requests.
    expect(veces.n).toBe(1)
    expect(envios).toEqual(['/v1/whoami', '/v1/agents'])
  })

  it('an ANONYMOUS request cannot smuggle Authorization or the tenant through `headers`', async () => {
    respondeSiempre200()
    configureApiClient({ getToken: () => 'olvs_abc', getTenant: () => 'org-A' })
    let vistas: Headers | undefined
    globalThis.fetch = vi.fn(async (url: string, init?: RequestInit) => {
      envios.push(String(url))
      vistas = new Headers(init?.headers)
      return new Response('{}', {
        status: 200,
        headers: new Headers({ 'Content-Type': 'application/json' }),
      })
    }) as never

    await apiFetch('/v1/server-info', {
      anonymous: true,
      headers: {
        Authorization: 'Bearer robado',
        'X-Olivares-Tenant': 'org-de-otro',
        'X-Algo-Legitimo': 'yes',
      },
    })

    // Bound: the request went out and its other headers are still there (nothing was swept too far).
    expect(envios).toHaveLength(1)
    expect(vistas?.get('X-Algo-Legitimo')).toBe('yes')
    expect(vistas?.get('Authorization')).toBeNull()
    expect(vistas?.get('X-Olivares-Tenant')).toBeNull()
  })
})
