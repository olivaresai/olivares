// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Exercise the central factories through QueryClient's actual invalidation and
// lookup behavior. Fixed legacy keys test compatibility; tenant and sibling-family
// controls test isolation. These tests cover cache matching, not a backend or UI.
import { describe, expect, it } from 'vitest'
import type { QueryClient } from '@tanstack/react-query'
import { createQueryClient, queryKeys } from './query'

type Clave = readonly unknown[]

const T = 'inquilino-A'
const OTRO = 'inquilino-B'
const P1 = { limit: 25 }
const P2 = { limit: 50, q: 'admin' }

interface Familia {
  nombre: string
  /** The builder WITHOUT params: it must yield the stable prefix of family + tenant. */
  prefijo: (tenant: string | null) => Clave
  /** The same builder WITH params: a concrete key. */
  concreta: (tenant: string | null, params: unknown) => Clave
  /** Another family of the SAME tenant, which the prefix invalidation must not touch. */
  hermana: (tenant: string | null) => Clave
  hermanaNombre: string
  /** Logical bytes of `concreta(T, P1)` in the preimage. Pinned, not derived. */
  bytesConcreta: Clave
  /** Logical bytes of `concreta(T, null)` in the preimage. Pinned, not derived. */
  bytesNulaExplicita: Clave
}

const FAMILIAS: Familia[] = [
  {
    nombre: 'users',
    prefijo: (t) => queryKeys.users(t),
    concreta: (t, p) => queryKeys.users(t, p),
    // `users` has no sibling under its own root: its prefix is ALREADY family + tenant. The
    // boundary checked here is the one of a distinct root.
    hermana: (t) => queryKeys.agents.list(t, P1),
    hermanaNombre: 'agents.list',
    bytesConcreta: ['users', T, P1],
    bytesNulaExplicita: ['users', T, null],
  },
  {
    nombre: 'agents.list',
    prefijo: (t) => queryKeys.agents.list(t),
    concreta: (t, p) => queryKeys.agents.list(t, p),
    hermana: (t) => queryKeys.agents.detail(t, 'a-1'),
    hermanaNombre: 'agents.detail',
    bytesConcreta: ['agents', T, 'list', P1],
    bytesNulaExplicita: ['agents', T, 'list', null],
  },
  {
    nombre: 'accessGraph.edges',
    prefijo: (t) => queryKeys.accessGraph.edges(t),
    concreta: (t, p) => queryKeys.accessGraph.edges(t, p),
    hermana: (t) => queryKeys.accessGraph.drift(t, P1),
    hermanaNombre: 'accessGraph.drift',
    bytesConcreta: ['access-graph', T, 'edges', P1],
    bytesNulaExplicita: ['access-graph', T, 'edges', null],
  },
  {
    nombre: 'accessGraph.drift',
    prefijo: (t) => queryKeys.accessGraph.drift(t),
    concreta: (t, p) => queryKeys.accessGraph.drift(t, p),
    hermana: (t) => queryKeys.accessGraph.edges(t, P1),
    hermanaNombre: 'accessGraph.edges',
    bytesConcreta: ['access-graph', T, 'drift', P1],
    bytesNulaExplicita: ['access-graph', T, 'drift', null],
  },
  {
    nombre: 'audit.list',
    prefijo: (t) => queryKeys.audit.list(t),
    concreta: (t, p) => queryKeys.audit.list(t, p),
    hermana: (t) => queryKeys.audit.systemList(t, P1),
    hermanaNombre: 'audit.systemList',
    bytesConcreta: ['audit', T, 'list', P1],
    bytesNulaExplicita: ['audit', T, 'list', null],
  },
  {
    nombre: 'audit.systemList',
    prefijo: (t) => queryKeys.audit.systemList(t),
    concreta: (t, p) => queryKeys.audit.systemList(t, p),
    hermana: (t) => queryKeys.audit.list(t, P1),
    hermanaNombre: 'audit.list',
    bytesConcreta: ['audit', T, 'system-list', P1],
    bytesNulaExplicita: ['audit', T, 'system-list', null],
  },
]

/** Seeds a query under `clave` and returns the key, for chaining. */
function instalar(qc: QueryClient, clave: Clave, valor: unknown): Clave {
  qc.setQueryData(clave, valor)
  return clave
}

/**
 * Was the query that lives EXACTLY under `clave` invalidated?
 *
 * It blows up if there is none: a query that is not found would return `false` and read as
 * «preserved», which is the false green this bench exists not to give.
 */
function invalidada(qc: QueryClient, clave: Clave): boolean {
  const estado = qc.getQueryState(clave)
  if (!estado)
    throw new Error(
      `no query installed under ${JSON.stringify(clave)}: the probe is measuring something else`,
    )
  return estado.isInvalidated
}

describe('the six central query-key builders', () => {
  for (const f of FAMILIAS) {
    describe(f.nombre, () => {
      it('omitting params invalidates both filters of that tenant and preserves the other tenant and the sibling family', async () => {
        const qc = createQueryClient()
        const filtroA = instalar(qc, f.concreta(T, P1), 'A')
        const filtroB = instalar(qc, f.concreta(T, P2), 'B')
        const otroInquilino = instalar(qc, f.concreta(OTRO, P1), 'C')
        const hermana = instalar(qc, f.hermana(T), 'D')

        await qc.invalidateQueries({ queryKey: f.prefijo(T) })

        expect(invalidada(qc, filtroA)).toBe(true)
        expect(invalidada(qc, filtroB)).toBe(true)
        expect(invalidada(qc, otroInquilino)).toBe(false)
        expect(invalidada(qc, hermana)).toBe(false)
      })

      it('a concrete key does not invalidate another filter of the same family', async () => {
        const qc = createQueryClient()
        const filtroA = instalar(qc, f.concreta(T, P1), 'A')
        const filtroB = instalar(qc, f.concreta(T, P2), 'B')

        await qc.invalidateQueries({ queryKey: f.concreta(T, P1) })

        expect(invalidada(qc, filtroA)).toBe(true)
        expect(invalidada(qc, filtroB)).toBe(false)
      })

      it('EXPLICIT `null` is a concrete filter, distinct from absence, and the prefix reaches it', async () => {
        const qc = createQueryClient()
        const nulaExplicita = instalar(qc, f.concreta(T, null), 'N')
        const filtroA = instalar(qc, f.concreta(T, P1), 'A')

        // Invalidating WITH an explicit `null` invalidates that filter, not the family.
        await qc.invalidateQueries({ queryKey: f.concreta(T, null) })
        expect(invalidada(qc, nulaExplicita)).toBe(true)
        expect(invalidada(qc, filtroA)).toBe(false)

        // And the prefix —the absence— does cover both, explicit `null` included.
        const qc2 = createQueryClient()
        const nula2 = instalar(qc2, f.concreta(T, null), 'N')
        const a2 = instalar(qc2, f.concreta(T, P1), 'A')
        await qc2.invalidateQueries({ queryKey: f.prefijo(T) })
        expect(invalidada(qc2, nula2)).toBe(true)
        expect(invalidada(qc2, a2)).toBe(true)
      })

      it('a `null` tenant remains a tenant dimension with a boundary in both directions', async () => {
        const qc = createQueryClient()
        const sinInquilino = instalar(qc, f.concreta(null, P1), 'S')
        const conInquilino = instalar(qc, f.concreta(T, P1), 'A')

        await qc.invalidateQueries({ queryKey: f.prefijo(null) })
        expect(invalidada(qc, sinInquilino)).toBe(true)
        expect(invalidada(qc, conInquilino)).toBe(false)

        const qc2 = createQueryClient()
        const sin2 = instalar(qc2, f.concreta(null, P1), 'S')
        const con2 = instalar(qc2, f.concreta(T, P1), 'A')
        await qc2.invalidateQueries({ queryKey: f.prefijo(T) })
        expect(invalidada(qc2, con2)).toBe(true)
        expect(invalidada(qc2, sin2)).toBe(false)
      })

      // Preservation, not repair: with explicit params the key has to remain the SAME
      // one the preimage produced. It is checked through the cache —seeded under the pinned
      // literal and read with the builder—, so what decides is the same hash that
      // react-query uses, not an array comparison.
      it('with explicit params preserves its logical bytes, and explicit `null` as well', () => {
        const qc = createQueryClient()
        qc.setQueryData(f.bytesConcreta, 'concreta')
        qc.setQueryData(f.bytesNulaExplicita, 'nula')

        expect(qc.getQueryData(f.concreta(T, P1))).toBe('concreta')
        expect(qc.getQueryData(f.concreta(T, null))).toBe('nula')
      })
    })
  }

  // The only real consumer of the six in `web/src` is `audit-view.tsx:173-174`, which passes
  // explicit `listParams`. Its key does not move, and its family's prefix reaches it — which is
  // exactly what did not happen before.
  it('the real audit-view call preserves its key and falls under its family prefix', async () => {
    const listParams = { limit: 100, actor: 'root' }
    for (const [nombre, clave] of [
      ['audit.list', queryKeys.audit.list(T, listParams)],
      ['audit.systemList', queryKeys.audit.systemList(T, listParams)],
    ] as const) {
      const qc = createQueryClient()
      instalar(qc, clave, nombre)
      const prefijo =
        nombre === 'audit.list'
          ? queryKeys.audit.list(T)
          : queryKeys.audit.systemList(T)

      await qc.invalidateQueries({ queryKey: prefijo })
      expect(invalidada(qc, clave)).toBe(true)
      // And it keeps falling under `audit.all`, which is the prefix the contract already documented.
      expect(
        qc.getQueryCache().findAll({ queryKey: queryKeys.audit.all(T) }).length,
      ).toBe(1)
    }
  })
})
