// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, describe, expect, it, vi } from 'vitest'
import { __resetRefreshState, apiFetch, configureApiClient } from './client'
import { TenantMovedError } from './tenant-stamp'

/**
 * The tenant is pinned ON ENTRY to the request, not when the headers are composed.
 *
 * The two waits that make this matter are created by this same file: the preventive
 * `await refreshOnce()` and the replay after a 401. The cases below change the
 * tenant DURING those waits and require the request to keep saying the earlier one — because the
 * act was requested while standing there. For a write, the alternative is applying it to the
 * wrong tenant.
 */

/** "Live" tenant: what the store would return at each instant. */
let inquilinoVivo: string | null = 'inquilino-A'
const cabeceras: Array<string | null> = []

function respondeCon(
  secuencia: Array<{ status: number; body?: unknown }>,
): void {
  let i = 0
  globalThis.fetch = vi.fn(async (_url: string, init?: RequestInit) => {
    cabeceras.push(new Headers(init?.headers).get('X-Olivares-Tenant'))
    const paso = secuencia[Math.min(i, secuencia.length - 1)]
    i++
    return new Response(
      paso.body === undefined ? null : JSON.stringify(paso.body),
      {
        status: paso.status,
        headers: new Headers({ 'Content-Type': 'application/json' }),
      },
    )
  }) as never
}

/**
 * A `refreshSession` that SIGNALS when it starts and waits until you release it.
 *
 * ⛔ The `empezado` signal is not decoration: without it the case would have to count microtasks until it
 *    believed the renewal was in progress, and that number depends on how many consume the `fetch` mock and
 *    `Response.text()`. With one too few, the tenant change would happen BEFORE
 *    the renewal and the case would pass while measuring something else.
 */
function renovacionControlada(): {
  fn: () => Promise<boolean>
  empezado: Promise<void>
  abre: () => void
  veces: () => number
} {
  let avisa!: () => void
  let abre!: () => void
  let veces = 0
  const empezado = new Promise<void>((r) => {
    avisa = r
  })
  const puerta = new Promise<boolean>((r) => {
    abre = () => r(true)
  })
  return {
    fn: () => {
      veces++
      avisa()
      return puerta
    },
    empezado,
    abre,
    veces: () => veces,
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
  inquilinoVivo = 'inquilino-A'
  cabeceras.length = 0
})

describe('the tenant is pinned on entry, not on send', () => {
  // A WRITE asked in A that waits through a switch to B is no longer sent
  // to A after the switch either: the client refuses it (lib/api/tenant-stamp.ts). A read keeps
  // the pinning: the A of its entry, never B.
  it('WINDOW 1 · a switch during preventive renewal does NOT change the header', async () => {
    const renov = renovacionControlada()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
      // Expires within the 120 s margin ⇒ `caducaPronto()` is true and the request waits.
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: renov.fn,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    const p = apiFetch('/v1/agents')
    await renov.empezado

    // ⛔ BOUNDS BEFORE THE VERDICT: the renewal started and the request has NOT left yet.
    //    Without this, a mutant that removed the entire preventive renewal would leave the case green
    //    —it would go out with A for arriving before the change— without measuring anything.
    expect(renov.veces()).toBe(1)
    expect(cabeceras).toHaveLength(0)

    inquilinoVivo = 'inquilino-B' // the operator switches WHILE it renews
    renov.abre()
    await p

    expect(cabeceras).toEqual(['inquilino-A'])
  })

  it('WINDOW 1 · a WRITE waiting on renewal during a tenant switch is refused', async () => {
    const renov = renovacionControlada()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
      getExpiresAt: () => new Date(Date.now() + 30_000).toISOString(),
      refreshSession: renov.fn,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    const p = apiFetch('/v1/agents', { method: 'DELETE' })
    await renov.empezado
    expect(renov.veces()).toBe(1)
    expect(cabeceras).toHaveLength(0)

    inquilinoVivo = 'inquilino-B'
    renov.abre()
    await expect(p).rejects.toBeInstanceOf(TenantMovedError)
    // Asked in A, the session now in B: sent to neither.
    expect(cabeceras).toEqual([])
  })

  it('WINDOW 3 · replay after a 401 repeats the ORIGINAL tenant, not the new one', async () => {
    const renov = renovacionControlada()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
      refreshSession: renov.fn,
    })
    respondeCon([
      {
        status: 401,
        body: { error: { code: 'unauthenticated', message: 'no' } },
      },
      { status: 200, body: { ok: true } },
    ])

    const p = apiFetch('/v1/agents/a1')
    // Without counting microtasks: the reactive renewal only starts AFTER the 401.
    await renov.empezado

    // Bounds: the first send already happened and carried A; the second has not yet.
    expect(cabeceras).toEqual(['inquilino-A'])

    inquilinoVivo = 'inquilino-B' // changes while it renews, before the replay
    renov.abre()
    await p

    // There were TWO sends —that is, the replay happened— and both said the same thing.
    expect(cabeceras).toEqual(['inquilino-A', 'inquilino-A'])
  })

  it('WINDOW 3 · replay of a WRITE after a 401, with the tenant switched, is refused', async () => {
    const renov = renovacionControlada()
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
      refreshSession: renov.fn,
    })
    respondeCon([
      {
        status: 401,
        body: { error: { code: 'unauthenticated', message: 'no' } },
      },
      { status: 200, body: { ok: true } },
    ])

    const p = apiFetch('/v1/agents/a1', { method: 'DELETE' })
    await renov.empezado
    expect(cabeceras).toEqual(['inquilino-A'])

    inquilinoVivo = 'inquilino-B'
    renov.abre()
    await expect(p).rejects.toBeInstanceOf(TenantMovedError)
    // The first send (answered 401) and no replay: never to B, and not re-sent once the session left A.
    expect(cabeceras).toEqual(['inquilino-A'])
  })

  it('COUNTERFACTUAL · with no wait in between, the request uses the current tenant', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    inquilinoVivo = 'inquilino-B' // changed BEFORE asking
    await apiFetch('/v1/agents')

    expect(cabeceras).toEqual(['inquilino-B'])
  })

  it('COUNTERFACTUAL · an explicit `tenant` still overrides the pinned one on a read', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    await apiFetch('/v1/tokens', { tenant: 'inquilino-Z' })

    expect(cabeceras).toEqual(['inquilino-Z'])
  })

  // A WRITE that names a tenant other than the session's is refused, never
  // sent to the one it names; it goes only where the session is.
  it('a WRITE that names a tenant other than the session one is refused', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    await expect(
      apiFetch('/v1/tokens', {
        method: 'POST',
        body: {},
        tenant: 'inquilino-Z',
      }),
    ).rejects.toBeInstanceOf(TenantMovedError)

    expect(cabeceras).toEqual([])
  })

  it('COUNTERFACTUAL · `tenant: null` still means "no header", not "use the active one"', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
    })
    respondeCon([{ status: 200, body: { ok: true } }])

    await apiFetch('/v1/agents', { tenant: null })

    expect(cabeceras).toEqual([null])
  })

  it('COUNTERFACTUAL · an anonymous request still has no tenant header', async () => {
    configureApiClient({
      getToken: () => 'olvs_abc',
      getTenant: () => inquilinoVivo,
    })
    respondeCon([{ status: 200, body: { setup_required: false } }])

    await apiFetch('/v1/server-info', { anonymous: true })

    expect(cabeceras).toEqual([null])
  })
})
