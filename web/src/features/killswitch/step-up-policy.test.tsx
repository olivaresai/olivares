// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// ⛔ THE CLASS, NOT THE FILE. Three `killswitch` writes branched on `isForbidden`
// —which is ONLY the 403 status (lib/api/errors.ts:59)— without knowing that a `step_up_required`
// satisfies it too, so they accused the operator of lacking a permission they DO have, and
// right on the screen that stops the fleet. A behavior cell pins ONE of the three;
// the guard below pins the three and any that come.
//
// And here the invariant CANNOT be «nobody renders the accusation», as in `model-ops`:
// `reenable-dialog` keeps it on purpose because its own carries `description: err.message`
// —the engine's message explaining the way out— and `report` only puts the bare warning.
// Losing that text would swap an exact message for a generic one. The right invariant
// is the ORDER: the accusation never appears without the ceremony in front.
import { readFileSync, readdirSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

const AQUI = dirname(fileURLToPath(import.meta.url))
const ACUSACION = ['privileged', 'notAuthorizedToast'].join('.')
const CEREMONIA = 'isStepUpRequired'
// `report(` covers the case where the ceremony is delegated entirely to the common policy
// (lib/hooks/use-privileged-mutation.ts:37-46), which is where `isStepUpRequired` really lives.
const DELEGA = /\breport\(/

const fuentes = () =>
  readdirSync(AQUI)
    .filter((f) => f.endsWith('.tsx') || f.endsWith('.ts'))
    .filter((f) => !f.includes('.test.'))

/** Where it first appears, or Infinity if it does not appear. */
const primeraVez = (src: string, aguja: string) => {
  const i = src.indexOf(aguja)
  return i === -1 ? Number.POSITIVE_INFINITY : i
}

describe('killswitch — the role accusation never goes without the ceremony in front of it', () => {
  it('el criterio distingue los dos casos (control POSITIVO y NEGATIVO)', () => {
    // Without this, a criterion that matches NOTHING would give green over a tree full of defects.
    const malo = `
      onError: (err) => {
        if (err instanceof ApiError && err.isForbidden) {
          toast.warning(t('common:${ACUSACION}'))
          return
        }
      }`
    expect(malo.includes(ACUSACION)).toBe(true)
    expect(primeraVez(malo, CEREMONIA)).toBe(Number.POSITIVE_INFINITY)
    expect(DELEGA.test(malo)).toBe(false)

    const bueno = `
      onError: (err) => {
        if (err instanceof ApiError && err.isStepUpRequired) { report(err); return }
        if (err instanceof ApiError && err.isForbidden) {
          toast.warning(t('common:${ACUSACION}'), { description: err.message })
          return
        }
      }`
    expect(primeraVez(bueno, CEREMONIA)).toBeLessThan(
      primeraVez(bueno, ACUSACION),
    )
  })

  it('and no killswitch source shows it without the ceremony before', () => {
    const culpables = fuentes()
      .map((f) => [f, readFileSync(join(AQUI, f), 'utf8')] as const)
      .filter(([, src]) => src.includes(ACUSACION))
      .filter(
        ([, src]) => primeraVez(src, CEREMONIA) > primeraVez(src, ACUSACION),
      )
      .map(([f]) => f)

    expect(culpables).toEqual([])
    // And the sweep LOOKED at something: a zero over zero files is not a zero.
    expect(fuentes().length).toBeGreaterThan(5)
  })

  it('y las que delegan del todo no vuelven a ramificar por su cuenta', () => {
    // The other half: `engage-card` and `killswitch-view` keep no copy of their own, so their
    // whole branch lives in the common policy. If one writes the accusation by hand again,
    // the cell above already catches it; this one pins that the delegation EXISTS, so that removing it
    // silently —leaving the error unreported— does not go unnoticed either.
    for (const f of ['engage-card.tsx', 'killswitch-view.tsx']) {
      const src = readFileSync(join(AQUI, f), 'utf8')
      expect(DELEGA.test(src)).toBe(true)
      expect(src.includes(ACUSACION)).toBe(false)
    }
  })
})
