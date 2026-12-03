// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ WHAT THIS IS EXACTLY, CORRECTED AFTER THE CROSS-CHECK: **defense in depth over
// READS, not the fix of a live path.** I wrote the opposite and it was false, so the
// first thing is to undo my own claim.
//
// `governance` is the only module that emits `step_up_required`, true — but it emits it on two
// **WRITES**: `POST /breakglass` (`modules/governance/breakglass.go:181-189`) and
// `POST /approvals/{id}/decisions` (`approvals.go:572-580`). And those two were already well
// resolved before touching anything, because their dialogs go through `usePrivilegedMutation`
// (`activate-dialog.tsx:91-99`, `decision-dialog.tsx:72-85`), which identifies the code before
// any 403 and keeps the variables to retry.
//
// The eight branches this session adds hang from **GETs** —lists, detail, trail— that TODAY do not
// emit that code. Put plainly: **there was no live misclassification on these eight
// paths**, and presenting the change as if there were —«the emergency access screen
// accused the operator»— was a claim the engine does not support.
//
// So why does it stay? Because the defect is one of SHAPE and survives the day someone
// puts the gate on one of those reads: `isForbidden` is ONLY the status (errors.ts:59-61) and the
// ceremony is recognized by the CODE (:77-79), so the role arm would swallow it whole.
// It is a guard against a future regression, and that is what it is called here. What WAS a real
// defect, independent of the gate, is further down: the `status === 403` predicate of routines.
//
// And one of the eight could not be found by searching for `isForbidden`:
// `routine-policies-view.tsx` had its OWN `status === 403` predicate, which collapses the two
// responses by construction. I caught it because the helper's NAME matched, not the criterion —
// it is ceiling no. 4 that I declared in the `knowledge` class, demonstrated here with a real case.
import { readFileSync, readdirSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { floorFor } from '@/test/edition-folders'
const AQUI = dirname(fileURLToPath(import.meta.url))
const ROL = 'isForbidden'
const CEREMONIA = 'isStepUpRequired'

// --- the CLASS guard ------------------------------------------------------

const fuentes = () =>
  readdirSync(AQUI)
    .filter((f) => f.endsWith('.tsx') || f.endsWith('.ts'))
    .filter((f) => !f.includes('.test.'))

const sinComentarios = (src: string): string[] => {
  let enBloque = false
  return src.split('\n').map((linea) => {
    let l = linea
    if (enBloque) {
      const fin = l.indexOf('*/')
      if (fin === -1) return ''
      l = l.slice(fin + 2)
      enBloque = false
    }
    const ini = l.indexOf('/*')
    if (ini !== -1) {
      const fin = l.indexOf('*/', ini + 2)
      if (fin === -1) {
        enBloque = true
        l = l.slice(0, ini)
      } else {
        l = l.slice(0, ini) + l.slice(fin + 2)
      }
    }
    const sl = l.indexOf('//')
    if (sl !== -1) l = l.slice(0, sl)
    return l
  })
}

const primerUso = (src: string, aguja: string) => {
  const lineas = sinComentarios(src)
  for (let i = 0; i < lineas.length; i++)
    if (lineas[i].includes(aguja)) return i
  return Number.POSITIVE_INFINITY
}

const apariciones = (src: string, aguja: string) =>
  sinComentarios(src).filter((l) => l.includes(aguja)).length

/**
 * ⛔ CEILINGS OF THIS GUARD, DECLARED — the same five as the `knowledge` class, and here one
 * of them stopped being theoretical:
 *
 *  1. It does not see a SECOND decision in the same file (it compares the first pair). `break-glass.tsx`
 *     has FOUR; that is why there are behavior cells in addition to this guard.
 *  2. A condition on a SINGLE LINE passes in both directions: `primerUso` keeps the line number and the
 *     guard only blames when ceremony `>` role.
 *  3. It does not strip string literals.
 *  4. **It only knows these two names — and in this class that hid a real case.**
 *     `routine-policies-view.tsx` had `function isForbidden(e) { return e.status === 403 }`:
 *     the criterion would never have seen it; I saw it because the NAME matched by chance.
 *     The cell below closes that specific variant for the whole directory.
 *  5. `readdirSync(AQUI)` does not descend into subdirectories.
 */
describe('governance — la negativa de ROL nunca se decide antes que la de ASEGURAMIENTO', () => {
  // ⛔ EMPTY ON PURPOSE, and the cell below is what forced it. `group-members.tsx` was exempt
  //    while `#753` had not landed; on composing the queue, `#753` came in, the file stopped being
  //    guilty and the positive control went red — `expected 96 to be greater than 103` — demanding
  //    that the exemption be deleted instead of letting it outlive its reason. It is the SECOND time that this cell
  //    collects on its promise on the same day: the `knowledge` sibling expired a few hours earlier.
  //
  //    The constant is kept, not the list: whoever needs an exemption again writes here
  //    the file AND its expiry cell. An exemption without a cell does not get in.
  const CUBIERTO_POR_OTRO_PR: string[] = []

  it('el criterio distingue los casos, y no lo satisface un comentario', () => {
    const malo = 'const forbidden = e instanceof ApiError && e.isForbidden'
    expect(primerUso(malo, ROL)).toBeLessThan(primerUso(malo, CEREMONIA))

    const trampaBloque = `/* nota\n   que nombra isStepUpRequired sin asterisco\n   y sigue */\nconst f = e.isForbidden`
    expect(primerUso(trampaBloque, CEREMONIA)).toBe(Number.POSITIVE_INFINITY)

    const bueno = `  const s = e.isStepUpRequired\n  const f = !s && e.isForbidden`
    expect(primerUso(bueno, CEREMONIA)).toBeLessThan(primerUso(bueno, ROL))
  })

  it('and no governance source decides the role without mentioning assurance first', () => {
    const culpables = fuentes()
      .filter((f) => !CUBIERTO_POR_OTRO_PR.includes(f))
      .map((f) => [f, readFileSync(join(AQUI, f), 'utf8')] as const)
      .filter(([, src]) => primerUso(src, ROL) !== Number.POSITIVE_INFINITY)
      .filter(([, src]) => primerUso(src, CEREMONIA) > primerUso(src, ROL))
      .map(([f]) => f)

    expect(culpables).toEqual([])
  })

  it('there is no live exemption, and if someone adds one they will have to give it an expiry', () => {
    // The previous cell EXPIRED and fulfilled its function. What remains is the property, not the case:
    // while the list is empty, there is nothing that can outlive its reason.
    expect(CUBIERTO_POR_OTRO_PR).toEqual([])
  })

  it('⛔ y nadie vuelve a decidir el rol leyendo `status === 403` a pelo', () => {
    // THE VARIANT THAT THE TEXT GUARD DOES NOT SEE BY NAME, closed by its own shape.
    // `routine-policies-view.tsx` had it: a local predicate `error.status === 403` that
    // a `step_up_required` satisfies without ever naming it. A sweep that looks for `isForbidden`
    // can walk the whole directory and not find it.
    //
    // `ApiError.isForbidden` (errors.ts:59-61) IS that comparison, so writing it by hand
    // adds nothing and does reopen the defect. The only legitimate reading of `.status` here would be
    // for ANOTHER status, not for 403.
    const culpables = fuentes()
      .map((f) => [f, readFileSync(join(AQUI, f), 'utf8')] as const)
      .filter(([, src]) =>
        sinComentarios(src).some((l) => /\.status\s*===\s*403/.test(l)),
      )
      .map(([f]) => f)

    expect(culpables).toEqual([])
  })

  it('and the sweep LOOKED at the DECISIONS, not only the files', () => {
    // Counting files lets the loss of one of `break-glass`'s four decisions pass.
    // The denominator excludes what I expressly do not cover: leaning on it controls nothing.
    // The Community export withholds the routine policies (Engineer) and the AgentCore export
    // (Business) of this folder, and one decision each with them: it holds three.
    const decisiones = fuentes()
      .filter((f) => !CUBIERTO_POR_OTRO_PR.includes(f))
      .map((f) => readFileSync(join(AQUI, f), 'utf8'))
      .reduce((n, src) => n + apariciones(src, ROL), 0)
    expect(decisiones).toBeGreaterThanOrEqual(floorFor(4, 3))
  })
})
