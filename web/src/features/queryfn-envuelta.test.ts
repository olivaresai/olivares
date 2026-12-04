// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ A `queryFn` PASSED BY REFERENCE BECOMES A DEFECT THE DAY ITS METHOD GAINS A
// PARAMETER, and not before: that is why nobody looks at it.
//
// react-query calls the `queryFn` with its CONTEXT as the first argument —`{ client, queryKey,
// signal, meta, … }`—. As long as the client method accepts nothing, it is harmless. As soon as it
// accepts a `query`, that context **travels as the query string**.
//
// It is not theoretical: on 2026-08-22 I added `limit?` to `consoleApi.listWorkspaces` and the workspace
// switcher passed it by reference. **The compiler caught it by chance** —the types
// did not match—, but with a looser signature (`opts?: Record<string, unknown>`) it would have compiled and the
// whole context would have ended up in the URL. The distance between «harmless» and «defect» is
// a signature that someone else changes months later, in another file.
//
// The rule is cheap: wrapping costs five characters and removes the whole class.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const RAIZ = resolve(__dirname, '..')

function files(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) files(p, out)
    else if (/\.tsx?$/.test(n) && !n.includes('.test.')) out.push(p)
  }
  return out
}

/**
 * A `queryFn` that is NOT a function written right there. Three forms, and all three escaped the
 * first version —which demanded the whole property on one line with exactly one space—:
 *
 *   queryFn:\n  api.x,                        split across two lines
 *   queryFn: api.x as QueryFunction,            with a type assertion
 *   const queryFn = api.x; useQuery({ queryFn }) shorthand form
 *
 * None exists today in the tree; the first version of this guard would not have seen them
 * tomorrow either. The external cross-check named them with the mutant written out.
 */
export function referenciasPeladas(src: string): string[] {
  // Comments are emptied before looking: `queryFn: /* careful */ api.x` is the same reference.
  const limpio = src
    .replace(/\/\*[\s\S]*?\*\//g, ' ')
    .replace(/\/\/[^\n]*/g, ' ')
  const fuera: string[] = []
  // 1 · `queryFn:` + identifier, on the same line or the next, with or without `as`.
  for (const m of limpio.matchAll(
    /queryFn\s*:\s*([A-Za-z_][\w.]*)\s*(?:as\s+[\w<>[\]|.\s]+?)?\s*(?=[,}\n]|$)/g,
  )) {
    const resto = limpio.slice((m.index ?? 0) + m[0].length).trimStart()
    // A call (`api.x()`) or an arrow function are not bare references.
    if (resto.startsWith('(') || resto.startsWith('=>')) continue
    fuera.push(m[1])
  }
  // 2 · the shorthand form `{ …, queryFn, … }`, which carries no colon.
  for (const _m of limpio.matchAll(/[{,]\s*queryFn\s*(?=[,}])/g)) {
    fuera.push('queryFn (forma abreviada)')
  }
  return fuera
}

describe('toda queryFn va envuelta', () => {
  it('none is passed by reference', () => {
    const infractores: string[] = []
    let visitados = 0
    let vistas = 0
    for (const f of files(RAIZ)) {
      visitados++
      const src = readFileSync(f, 'utf8')
      vistas += [...src.matchAll(/queryFn:/g)].length
      for (const ref of referenciasPeladas(src)) {
        infractores.push(`${f.slice(RAIZ.length + 1)}  queryFn: ${ref}`)
      }
    }
    // The bounds go INSIDE the verdict's cell: a guard that does not prove that it LOOKED
    // does not fail, it certifies.
    expect(visitados).toBeGreaterThan(300)
    expect(vistas).toBeGreaterThan(200)

    expect(infractores).toEqual([])
  })

  /** ⛔ The self-test, in both directions: without it, a `matchAll` that matches nothing always comes out green. */
  it('la guarda caza el caso malo y deja pasar el bueno', () => {
    expect(
      referenciasPeladas('    queryFn: consoleApi.listWorkspaces,'),
    ).toEqual(['consoleApi.listWorkspaces'])
    expect(referenciasPeladas('    queryFn: listOrgs')).toEqual(['listOrgs'])
    // GOOD: wrapped, with and without arguments.
    expect(
      referenciasPeladas('    queryFn: () => consoleApi.listWorkspaces(),'),
    ).toEqual([])
    expect(
      referenciasPeladas('    queryFn: () => api.x({ limit: 1000 }),'),
    ).toEqual([])
    // GOOD: the form with context declared on purpose.
    expect(
      referenciasPeladas('    queryFn: ({ signal }) => api.x(signal),'),
    ).toEqual([])

    // ⛔ THE LEAKS THAT THE CROSS-CHECK WROTE, and that the first version let pass.
    expect(referenciasPeladas('  queryFn:\n    api.x,')).toEqual(['api.x'])
    expect(referenciasPeladas('  queryFn: api.x as QueryFunction,')).toEqual([
      'api.x',
    ])
    expect(referenciasPeladas('  queryFn: /* on purpose */ api.x,')).toEqual([
      'api.x',
    ])
    expect(referenciasPeladas('useQuery({ queryFn })')).toEqual([
      'queryFn (forma abreviada)',
    ])
    // And the good case split across two lines is NOT caught.
    expect(referenciasPeladas('  queryFn: () =>\n    api.x(),')).toEqual([])
  })
})
