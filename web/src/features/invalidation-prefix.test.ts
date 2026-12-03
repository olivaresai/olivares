// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A key builder with `params?` has to return a PREFIX when none are passed.
//
// ⛔ THE DEFECT, VERIFIED END TO END. `invalidateQueries({ queryKey })` matches by PREFIX.
// A builder that resolves the absent argument to `null` produces a CONCRETE key —
// `[…,'workspaces', null]`— that is **not** a prefix of the one the list uses, `[…,'workspaces',{limit}]`.
// The invalidation matches nothing.
//
// Measured in `agentops`: registering a workspace returned **201** from the engine, the dialog
// closed without error —it only closes in `onDone`, that is, on success— and the screen kept saying
// «No workspaces registered». No toast, no console error. It came out while trying to CAPTURE the
// file browser for the launch copy: the harness did not arrive, and it was not the harness's fault.
//
// ⛔⛔ AND THE RULE OF THIS GUARD'S FIRST VERSION WAS FALSE. It flagged any builder with
// `params?` used with a single argument, and that accused `console` —whose builders **already**
// returned the prefix with `params === undefined`— of a defect it did not have. It classified by the
// SIGNATURE instead of by what the builder RETURNS, which is the only thing that decides whether react-query
// matches. Four entries of the declared debt were false.
//
// ⇒ Now the check is on the BODY: `params === undefined ? prefix : concrete`. With that
// rule, 73 unsafe builders came out in 25 features and 31 broken invalidations, and they were all
// converted to the idiom that `console/api.ts` already used — one change per builder leaves
// every present and future call correct, instead of patching 31 callers.
import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const RAIZ = resolve(__dirname)

/** Builders that still resolve an absent `params` to `null`. IT CAN ONLY SHRINK. */
const DEBT = new Set<string>([])

function files(dir: string, out: string[] = []): string[] {
  for (const n of readdirSync(dir)) {
    const p = join(dir, n)
    if (statSync(p).isDirectory()) files(p, out)
    else if (/\.tsx?$/.test(n) && !n.includes('.test.')) out.push(p)
  }
  return out
}

// `\Z` is not an anchor in JavaScript: without the `u` flag it matches the LETTER `Z`, and with `u` it does not compile. With
// `(?=^ {2}\w+:|\Z)` the «end of file» alternative was never satisfied, so the LAST
// builder of an `api.ts` was invisible and any body line that began with `Z`
// truncated the body before the `params ?? null`.
//
// End of input is `(?![\s\S])`. `$` does NOT work: with the `m` flag it also matches before each `\n`.
const CONSTRUCTOR =
  /^ {2}(\w+): \([^)]*params\?[^)]*\) =>\n((?:.*\n){0,5}?)(?=^ {2}\w+:|(?![\s\S]))/gm

/**
 * Builders with `params?` from ONE source that do NOT return a prefix. It is the SAME function that
 * the tree sweep consumes; the cases of the second `describe` exercise it with snippets.
 *
 * It does not examine, and therefore does not cover: signatures that do not fit on a line `  name: (…params?…) =>`,
 * indentations other than two spaces, a `)` inside the parameter list, bodies of more
 * than five lines (limit tested below) and other unsafe forms (`params || null`,
 * `params ?? undefined`, `params ? x : null`). The measured census is in the session report.
 */
function constructoresInseguros(fuente: string): string[] {
  // The anchor alone is not enough: the body is consumed with `(?:.*\n){0,5}?` and a last line with no `\n`
  // is consumed by nobody, so the terminal would escape. Normalized, it looks the same with and without it.
  const src = fuente.endsWith('\n') ? fuente : `${fuente}\n`
  const nombres: string[] = []
  for (const b of src.matchAll(CONSTRUCTOR)) {
    if (b[2].includes('params === undefined')) continue
    if (!b[2].includes('params ?? null')) continue
    nombres.push(b[1])
  }
  return nombres
}

/** Builders with `params?` that do NOT return a prefix, by feature. */
function inseguros(): Map<string, Set<string>> {
  const m = new Map<string, Set<string>>()
  for (const f of files(RAIZ).filter((p) => p.endsWith('/api.ts'))) {
    const feature = f.slice(RAIZ.length + 1).split('/')[0]
    for (const n of constructoresInseguros(readFileSync(f, 'utf8'))) {
      const set = m.get(feature) ?? new Set<string>()
      set.add(n)
      m.set(feature, set)
    }
  }
  return m
}

describe('invalidation keys', () => {
  it('no builder with `params?` resolves the absent argument to null', () => {
    const malos: string[] = []
    for (const [feature, nombres] of inseguros())
      for (const n of nombres) malos.push(`${feature} → ${n}`)
    const nuevos = malos.filter((x) => !DEBT.has(x)).sort()
    expect(
      nuevos,
      'These builders produce a CONCRETE key when their params are omitted, so they cannot ' +
        'be used to invalidate: the mutation succeeds and the screen never finds out.\n  ' +
        nuevos.join('\n  ') +
        '\nUsa el idioma de console/api.ts: `params === undefined ? prefijo : concreta`.',
    ).toEqual([])
  })

  it('no invalidation uses an unsafe builder', () => {
    const mapa = inseguros()
    const hallados: string[] = []
    for (const f of files(RAIZ)) {
      const rel = f.slice(RAIZ.length + 1)
      const nombres = mapa.get(rel.split('/')[0])
      if (!nombres?.size) continue
      const src = readFileSync(f, 'utf8')
      for (const bloque of src.matchAll(
        /invalidateKeys[^\n]*(?:\n[^\n]*){0,12}?\]/g,
      ))
        for (const n of nombres)
          if (
            new RegExp(
              `\\b\\w*Keys\\.${n}\\(\\s*[A-Za-z_$][\\w$.]*\\s*\\)`,
            ).test(bloque[0])
          )
            hallados.push(`${rel} → ${n}`)
    }
    expect([...new Set(hallados)].sort()).toEqual([])
  })

  // CONTROL THAT MUST NOT FIRE: the check looks at the builder's BODY, so the correct idiom
  // has to pass. If this cell went red, the rule would have gone back to judging by the
  // signature — which is exactly the error the first version made with `console`.
  it('the correct idiom of console is NOT flagged', () => {
    const m = inseguros()
    expect(m.get('console') ?? new Set()).toEqual(new Set())
  })
})

// The sweep above measures the TREE —«today there are none»— and with `\Z` it also came out green. These
// cases exercise `constructoresInseguros`, the same function, over controlled sources: it is what
// separates «there are none» from «I am not looking».

/** A builder with the signature the guard recognizes and whatever body is passed, with a trailing `\n`. */
const bloque = (nombre: string, ...cuerpo: string[]) =>
  [`  ${nombre}: (params?: P) =>`, ...cuerpo, ''].join('\n')

const CUERPO_INSEGURO = ["    [BASE, 'x', params ?? null] as const,"]
const CUERPO_SEGURO = [
  '    params === undefined',
  "      ? ([BASE, 'x'] as const)",
  "      : ([BASE, 'x', params] as const),",
]

describe('the builder scanner', () => {
  it('sees a TERMINAL unsafe builder with a trailing newline', () => {
    expect(
      constructoresInseguros(bloque('listar', ...CUERPO_INSEGURO)),
    ).toEqual(['listar'])
  })

  it('sees a TERMINAL unsafe builder without a trailing newline', () => {
    const sinSalto = bloque('listar', ...CUERPO_INSEGURO).replace(/\n$/, '')
    expect(sinSalto.endsWith('\n')).toBe(false)
    expect(constructoresInseguros(sinSalto)).toEqual(['listar'])
  })

  it('does not flag the safe builder, whether or not it is at the end of the source', () => {
    const seguro = bloque('listar', ...CUERPO_SEGURO)
    expect(constructoresInseguros(seguro)).toEqual([])
    expect(constructoresInseguros(seguro.replace(/\n$/, ''))).toEqual([])
  })

  // Each neighbor's body is cut at the next one's signature: none inherits the other's idiom.
  // The second order also covers the terminal case.
  it('juzga a dos vecinos por SU cuerpo, en cualquier orden', () => {
    const inseguroPrimero =
      bloque('listar', ...CUERPO_INSEGURO) + bloque('detalle', ...CUERPO_SEGURO)
    const seguroPrimero =
      bloque('detalle', ...CUERPO_SEGURO) + bloque('listar', ...CUERPO_INSEGURO)
    expect(
      constructoresInseguros(inseguroPrimero),
      'unsafe first, safe behind',
    ).toEqual(['listar'])
    expect(
      constructoresInseguros(seguroPrimero),
      'safe first, TERMINAL unsafe behind',
    ).toEqual(['listar'])
  })

  // Causal control of the defect: a line that begins with `Z` —here the continuation of a template
  // literal— satisfied the old `\Z` and cut the body. With `\Z` this case returns `[]`.
  it('does not take a letter Z of the body for an end of file', () => {
    const conZ = [
      '  auditar: (params?: P) =>',
      '    [BASE, `Z',
      'Zona`, params ?? null] as const,',
      '',
    ].join('\n')
    expect(constructoresInseguros(conZ)).toEqual(['auditar'])
  })

  it('sees the body within the real support: from one to five lines', () => {
    for (let n = 1; n <= 5; n++) {
      const relleno = Array.from(
        { length: n - 1 },
        (_, i) => `    // line ${i + 1}`,
      )
      expect(
        constructoresInseguros(
          bloque('listar', ...relleno, ...CUERPO_INSEGURO),
        ),
        `body of ${n} line(s)`,
      ).toEqual(['listar'])
    }
  })

  // Measured limit, not accepted: the body window is `{0,5}`, so at the sixth line the
  // builder is not looked at. It is tested to leave the blind spot written down and detect whether it changes.
  it('LIMIT: a body of six lines falls outside the window of the scanner', () => {
    const relleno = Array.from({ length: 5 }, (_, i) => `    // line ${i + 1}`)
    expect(
      constructoresInseguros(bloque('listar', ...relleno, ...CUERPO_INSEGURO)),
    ).toEqual([])
  })
})
