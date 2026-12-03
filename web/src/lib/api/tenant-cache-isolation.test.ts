// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { ApiError } from './errors'
import { QueryObserver } from '@tanstack/react-query'
import { createQueryClient } from './query'
import { isolateCacheOnTenantChange } from './tenant-cache-isolation'
import { useTenantStore } from '@/stores/tenant'

/**
 * Witness of cache poisoning between tenants.
 *
 * The shape of each case reproduces the REAL split of responsibilities: the KEY carries the
 * tenant that was active at render time (the ratchet demands it) and the RESPONSE carries the one
 * the client reads at send time (`client.ts:213`, from a getter on the store). Nothing else is needed for
 * the defect to appear — and that is why the first case does NOT install the fix: it is the positive
 * control that proves the guard holds something up.
 */

interface Aplazada<T> {
  promise: Promise<T>
  resolve: (v: T) => void
}
function aplazada<T>(): Aplazada<T> {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

/** Yields the turn to the event loop as many times as needed for TanStack to advance. */
async function turnos(n = 4): Promise<void> {
  for (let i = 0; i < n; i++) await Promise.resolve()
}

const CLAVE_A = ['probe', 'inquilino-A', 'items'] as const

let desuscribir: (() => void) | undefined

beforeEach(() => {
  useTenantStore.setState({ activeTenant: 'inquilino-A' })
})
afterEach(() => {
  desuscribir?.()
  desuscribir = undefined
  useTenantStore.setState({ activeTenant: null })
})

describe('cache isolation on tenant change', () => {
  it('POSITIVE CONTROL — without the guard, the new tenant response is stored under the old tenant key', async () => {
    const qc = createQueryClient()
    const puerta = aplazada<void>()
    let leidoAlEnviar: string | null = null

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_A,
        queryFn: async () => {
          // The real client reads the tenant HERE, after a possible wait
          // (`await refreshOnce()` in client.ts:206). The gate represents that wait.
          await puerta.promise
          leidoAlEnviar = useTenantStore.getState().activeTenant
          return { deInquilino: leidoAlEnviar }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' }) // operator switches
    puerta.resolve()
    await p

    // Bounds: they show the case EXERCISED the path, before the verdict.
    expect(leidoAlEnviar).toBe('inquilino-B')
    expect(qc.getQueryState(CLAVE_A)?.dataUpdatedAt).toBeGreaterThan(0)
    // And the verdict: B's data under A's key. That is the defect.
    expect(qc.getQueryData(CLAVE_A)).toEqual({ deInquilino: 'inquilino-B' })
  })

  it('with the guard, that same response does NOT reach the cache', async () => {
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    const puerta = aplazada<void>()
    let leidoAlEnviar: string | null = null

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_A,
        queryFn: async () => {
          await puerta.promise
          leidoAlEnviar = useTenantStore.getState().activeTenant
          return { deInquilino: leidoAlEnviar }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' })
    puerta.resolve()
    await p
    await turnos()

    // Bound: the same path was exercised (the request DID get to read the new tenant)…
    expect(leidoAlEnviar).toBe('inquilino-B')
    // …and still did not write.
    expect(qc.getQueryData(CLAVE_A)).toBeUndefined()
  })

  it('a retry after the switch does not write either — and the production client DOES retry', async () => {
    // Bound first: if the real client did not retry, this window would not exist and the case
    // would be measuring an impossible situation.
    const reintentar = createQueryClient().getDefaultOptions().queries?.retry
    expect(typeof reintentar).toBe('function')
    const decide = reintentar as (n: number, e: Error) => boolean
    expect(decide(0, new ApiError(503, 'unavailable', 'boom'))).toBe(true)
    expect(decide(0, new ApiError(403, 'forbidden', 'no'))).toBe(false)

    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    let intentos = 0

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_A,
        // retryDelay 0 only SHORTENS the window; in production the delay widens it.
        retry: 1,
        retryDelay: 0,
        queryFn: async () => {
          intentos++
          if (intentos === 1) {
            // Between the failure and the retry, the operator switches tenant.
            useTenantStore.setState({ activeTenant: 'inquilino-B' })
            throw new ApiError(503, 'unavailable', 'boom')
          }
          return { deInquilino: useTenantStore.getState().activeTenant }
        },
      })
      .catch(() => undefined)

    await p
    await turnos()

    expect(intentos).toBeGreaterThanOrEqual(1)
    expect(qc.getQueryData(CLAVE_A)).toBeUndefined()
  })

  it('COUNTERFACTUAL IN THE OTHER DIRECTION — without a tenant change the guard does not interfere', async () => {
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)

    await qc.fetchQuery({
      queryKey: CLAVE_A,
      queryFn: async () => ({ deInquilino: 'inquilino-A' }),
    })

    expect(qc.getQueryData(CLAVE_A)).toEqual({ deInquilino: 'inquilino-A' })
  })

  it('writing the SAME tenant cancels nothing (a redundant set is not a change)', async () => {
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    const puerta = aplazada<void>()

    const p = qc.fetchQuery({
      queryKey: CLAVE_A,
      queryFn: async () => {
        await puerta.promise
        return { deInquilino: 'inquilino-A' }
      },
    })

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-A' }) // same value
    puerta.resolve()
    await p

    expect(qc.getQueryData(CLAVE_A)).toEqual({ deInquilino: 'inquilino-A' })
  })

  it('after a real change, a redundant set of the NEW tenant no longer cancels', async () => {
    // ⛔ THIS CASE EXISTS BECAUSE OF A MUTANT THAT ESCAPED: if `previo` is not updated, the guard
    //    keeps comparing against the initial tenant and cancels on EVERY later write,
    //    even with no change. It loses no data —it over-cancels, never under-cancels—, but it kills
    //    good queries of the tenant the operator is already working in, and no
    //    other case noticed.
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    useTenantStore.setState({ activeTenant: 'inquilino-B' }) // real change
    const CLAVE_B = ['probe', 'inquilino-B', 'items'] as const
    const puerta = aplazada<void>()

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_B,
        queryFn: async () => {
          await puerta.promise
          return { deInquilino: useTenantStore.getState().activeTenant }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' }) // redundant: it is not a change
    puerta.resolve()
    await p
    await turnos()

    expect(qc.getQueryData(CLAVE_B)).toEqual({ deInquilino: 'inquilino-B' })
  })

  /** Subscribes an observer so the query is ACTIVE, as React's are. */
  function observa(
    qc: ReturnType<typeof createQueryClient>,
    opciones: {
      queryKey: readonly unknown[]
      queryFn: () => Promise<unknown>
    },
  ): () => void {
    const obs = new QueryObserver(qc, {
      queryKey: opciones.queryKey as unknown[],
      queryFn: opciones.queryFn,
      retry: false,
    })
    return obs.subscribe(() => {})
  }

  it('POSITIVE CONTROL (OBSERVED) — without the guard, a query observed by React is also poisoned', async () => {
    const qc = createQueryClient()
    const puerta = aplazada<void>()
    const baja = observa(qc, {
      queryKey: CLAVE_A,
      queryFn: async () => {
        await puerta.promise
        return { deInquilino: useTenantStore.getState().activeTenant }
      },
    })

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' })
    puerta.resolve()
    await turnos(12)
    baja()

    expect(qc.getQueryData(CLAVE_A)).toEqual({ deInquilino: 'inquilino-B' })
  })

  it('with the guard, an OBSERVED query does not write either', async () => {
    // ⛔ THIS CASE EXISTS BECAUSE OF THE CROSS-CHECK. All the others use `fetchQuery`, that is, INACTIVE
    //    queries, and a `cancelQueries({ type: 'inactive' })` mutant left them all green
    //    while leaving poisoned exactly the class of query the console uses: the observed one.
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    const puerta = aplazada<void>()
    const baja = observa(qc, {
      queryKey: CLAVE_A,
      queryFn: async () => {
        await puerta.promise
        return { deInquilino: useTenantStore.getState().activeTenant }
      },
    })

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' })
    puerta.resolve()
    await turnos(12)
    baja()

    expect(qc.getQueryData(CLAVE_A)).toBeUndefined()
  })

  it('a GLOBAL query in flight is NOT canceled — the first version left it blank', async () => {
    // ⛔ REGRESSION MEASURED BY THE CROSS-CHECK on the first version (`cancelQueries()` with no filter):
    //    a global query canceled in flight ends up in {pending, idle} and is NOT retried on its own.
    //    `isLoading` is false there, so `AsyncSection` renders `null` and the section stays
    //    empty as long as the view remains mounted. Curing the poisoning cannot cost that.
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    const CLAVE_GLOBAL = ['tenants', 'list'] as const // no tenant: it is global
    const puerta = aplazada<void>()

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_GLOBAL,
        queryFn: async () => {
          await puerta.promise
          return { global: true }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' })
    puerta.resolve()
    await p
    await turnos()

    expect(qc.getQueryState(CLAVE_GLOBAL)?.fetchStatus).not.toBe('fetching')
    expect(qc.getQueryData(CLAVE_GLOBAL)).toEqual({ global: true })
  })

  it('the SECOND switch also protects — A→B, and on switching to C what belongs to B is canceled', async () => {
    // ⛔ THIS CASE EXISTS BECAUSE OF A MUTANT THAT ESCAPED TWO ROUNDS: if `previo` is not updated, the
    //    guard keeps canceling the keys of the INITIAL tenant forever. The first switch
    //    goes well and all the others are left unprotected — and no case that only switches once
    //    notices. The real console switches tenant many times per session.
    const qc = createQueryClient()
    desuscribir = isolateCacheOnTenantChange(qc)
    useTenantStore.setState({ activeTenant: 'inquilino-B' }) // first switch: A → B

    const CLAVE_B = ['probe', 'inquilino-B', 'items'] as const
    const puerta = aplazada<void>()
    const p = qc
      .fetchQuery({
        queryKey: CLAVE_B,
        queryFn: async () => {
          await puerta.promise
          return { deInquilino: useTenantStore.getState().activeTenant }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-C' }) // second change: B → C
    puerta.resolve()
    await p
    await turnos()

    expect(qc.getQueryData(CLAVE_B)).toBeUndefined()
  })

  it('the returned unsubscribe stops canceling (no live subscription remains after unmount)', async () => {
    const qc = createQueryClient()
    const baja = isolateCacheOnTenantChange(qc)
    baja()
    const puerta = aplazada<void>()

    const p = qc
      .fetchQuery({
        queryKey: CLAVE_A,
        queryFn: async () => {
          await puerta.promise
          return { deInquilino: useTenantStore.getState().activeTenant }
        },
      })
      .catch(() => undefined)

    await turnos()
    useTenantStore.setState({ activeTenant: 'inquilino-B' })
    puerta.resolve()
    await p

    // It poisons again: proves the cancellation came from the subscription and not from anything else.
    expect(qc.getQueryData(CLAVE_A)).toEqual({ deInquilino: 'inquilino-B' })
  })
})

/**
 * ⛔ AND THE HALF I HAVE FORGOTTEN MOST OFTEN: that PRODUCTION calls it.
 *
 * A correct guard with its witness green and no caller protects nobody. `Providers` is
 * the only place where the application's `QueryClient` lives, so it is the only place where
 * this subscription can be hooked up — the module-level subscription that was already there does not
 * reach the client because it is born inside the component.
 */
describe('the guard is WIRED in production', () => {
  it('Providers mounts the subscription with the application client', async () => {
    const { readFileSync, existsSync } = await import('node:fs')
    const { resolve } = await import('node:path')
    // Two possible roots depending on where vitest is launched from. If NEITHER exists this FAILS:
    // a `skip` here would be a silent pass, which is exactly what this case guards against.
    const candidatas = [
      resolve(process.cwd(), 'src/app/providers.tsx'),
      resolve(process.cwd(), 'web/src/app/providers.tsx'),
    ]
    const ruta = candidatas.find((c) => existsSync(c))
    expect(
      ruta,
      `cannot find providers.tsx in ${candidatas.join(' or ')}`,
    ).toBeTruthy()
    const bruto = readFileSync(ruta as string, 'utf8')

    // Comments out: an identifier quoted in prose is not a call.
    const src = bruto
      .replace(/\/\*[\s\S]*?\*\//g, '')
      .replace(/(^|[^:])\/\/[^\n]*/g, '$1')

    // Bounds: they show the file was really read and that code remained after cleaning.
    expect(bruto.length).toBeGreaterThan(2000)
    expect(src).toContain('QueryClientProvider')

    const llamadas = src
      .split('\n')
      .filter((l) => /isolateCacheOnTenantChange\s*\(/.test(l))
    expect(llamadas).toHaveLength(1)
    // And with THE app's client, not with a freshly built one.
    expect(llamadas[0]).toContain('queryClient')
    // ⛔ AND THE CALL IS THE BODY OF THE EFFECT, NOT ITS CLEANUP. The cross-check pointed out that
    //    `useEffect(() => () => { isolateCacheOnTenantChange(qc) }, [qc])` satisfies a line
    //    count and in production installs the subscription ON UNMOUNT, that is, never.
    expect(src).toMatch(
      /useEffect\(\s*\(\)\s*=>\s*isolateCacheOnTenantChange\(/,
    )
  })
})
