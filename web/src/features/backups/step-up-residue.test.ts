// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// Close the remaining step-up handling gaps, accounting for all four emitter families.
//
// The earlier inventory incorrectly named two families. Review confirmed four:
//   - 21 `requireAAL3` calls in `core/api`, converging at `middleware.go:298-300`;
//   - two writes in `modules/governance` (`breakglass.go:187`, `approvals.go:579`);
//   - `modules/deploy`'s own `requireStepUp` (`helpers.go:73-76`), reached by `handleApply`
//     and `handleRetire`;
//   - returns in `core/auth/webauthn.go` (`:234`, `:307`, `:473`), outside `requireAAL3`.
//
// None of this test's six routes currently belongs to those families. This is defense in
// depth, not evidence of a live failure; two earlier reviews rejected that incorrect claim.
//
// The handling pattern still needs protection: `isForbidden` checks only HTTP 403
// (`lib/api/errors.ts:59-61`), while step-up is recognized by code (`:71-79`). The role-denial
// branch would swallow the step-up request if a gate reached any of these routes.
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { floorFor, HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'

const AQUI = dirname(fileURLToPath(import.meta.url))
const FEATURES = join(AQUI, '..')

/** Source without comments, keeping the line breaks so that positions hold. */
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

// The three remaining subjects; RegOps and NIS 2 panels ship with Business. The managed
// policy files (claude-policy) and the inference proxy are Engineer: the Community export
// withholds both folders, so the exported tree holds the restore dialog alone. Extend the
// list while fixing subjects, not afterward: a check that covers only the initial subjects
// can silently pass without inspecting later ones.
const SUJETOS = [
  'backups/restore-dialog.tsx',
  ...(HOLDS_EDITION_FOLDERS
    ? [
        'claude-policy/cedar-opa-view.tsx',
        'inference-proxy/inference-proxy-view.tsx',
      ]
    : []),
]

// A role decision reads `isForbidden` (any 403) or `isRoleRefusal` (the 403 that refuses the
// role, by its code: lib/api/errors.ts); either swallows a step-up request it reaches first.
const ROL = '(?:isForbidden|isRoleRefusal)'

const leer = (rel: string) =>
  sinComentarios(readFileSync(join(FEATURES, rel), 'utf8'))
/**
 * ⛔ BY IDENTIFIER, NOT BY SUBSTRING. It searched with `includes` and a mutant survived:
 * renaming `isStepUpRequired` to `isStepUpRequiredX` —which does not exist at runtime and leaves the
 * ceremony dead— kept matching, because the new name CONTAINS the old one. A literal is
 * satisfied by a stranger if it is not bounded, and here the stranger was the broken name itself.
 */
const primera = (l: string[], a: string) => {
  const re = new RegExp(`\\b${a}\\b`)
  const i = l.findIndex((x) => re.test(x))
  return i === -1 ? Number.POSITIVE_INFINITY : i
}

/**
 * ALL the lines with a real use of the identifier, not only the first.
 *
 * ⛔ And NEGATED uses do not count as a role decision: `!error.isForbidden` accuses no one,
 * it excludes. In an exclusion the ORDER means nothing —both 403s are discarded in the same
 * expression— so demanding a ceremony «ahead of it» asks for something that makes no sense.
 * `recording-config-panel:244` uncovered it, where the ceremony is on the next line because
 * that is where it goes.
 */
const todas = (l: string[], a: string, incluirNegados = true) => {
  const re = new RegExp(`\\b${a}\\b`)
  return l
    .map((x, i) => {
      if (!re.test(x)) return -1
      if (!incluirNegados) {
        const sinNegados = x.replace(new RegExp(`![\\s\\w.]*${a}\\b`, 'g'), '')
        if (!re.test(sinNegados)) return -1
      }
      return i
    })
    .filter((i) => i >= 0)
}

describe('the ceremony residue: the accusation never goes without the way out in front of it', () => {
  it('EVERY role decision has its ceremony in front of it, not only the first one', () => {
    // ⛔ THIS COMPARED THE FIRST WITH THE FIRST, and a mutant survived because a file
    //    can have TWO independent decisions: `session-viewer` decides the summary notice
    //    and, separately, the unified query's error. Changing only the SECOND to `isNotFound`
    //    —so that a `step_up_required` ends up in `ForbiddenState`— left the cell green,
    //    because the first occurrence kept satisfying the criterion. Reproduced against the
    //    tree before touching anything.
    //
    //    Now EACH role is paired with the ceremony of ITS block: the nearest one above,
    //    within a window. It is not a scope —a text does not see a scope— but it tells «this
    //    decision has a way out» from «someone, somewhere in the file, has one».
    const ALCANCE = 15
    for (const rel of SUJETOS) {
      const l = leer(rel)
      const roles = todas(l, ROL, false)
      const ceremonias = todas(l, 'isStepUpRequired')
      expect(
        roles.length,
        `${rel} no longer decides the role — is it still a subject?`,
      ).toBeGreaterThan(0)

      // ⛔ DISTANCE IS MEASURED IN LINES WITH CONTENT. Stripping comments leaves gaps,
      //    and a well-documented chain separated its ceremony from its role by 16 lines of
      //    which TEN were prose: the cell failed because of the documentation, not the code. It is the
      //    same mistake I already made in the proximity window, two guards back.
      const conContenido = (a: number, b: number) =>
        l.slice(a, b).filter((x) => x.trim().length > 0).length

      for (const r of roles) {
        const withExit = ceremonias.some(
          (c) => c < r && conContenido(c, r) <= ALCANCE,
        )
        expect(
          withExit,
          `${rel}:${r + 1} decides the role with no ceremony in its block`,
        ).toBe(true)
      }
    }
  })

  it('and every branch DOES something with it: delegates or draws it', () => {
    // ⛔ Without this, «mentions isStepUpRequired» is satisfied by an empty branch. And it is checked
    //    by NEIGHBORHOOD, not by file: `restore-dialog` has five components and one OTHER
    //    delegating says nothing about this one — it is the defect of counting files that I already
    //    corrected two times in this campaign.
    const VENTANA = 4
    for (const rel of SUJETOS) {
      const l = leer(rel)
      const i = primera(l, 'isStepUpRequired')
      // ⛔ The window counts lines WITH CONTENT. Stripping comments leaves gaps, and a
      //    documented branch pushed its own JSX out of the window: the guard failed because of the
      //    documentation, not the code. Measuring over what remains is what it meant to say.
      const cerca = l
        .slice(i)
        .filter((x) => x.trim().length > 0)
        .slice(0, 1 + VENTANA)
        .join('\n')
      // ⛔ THREE legitimate responses, and the third appeared when measuring, not when designing:
      //   · DELEGATE to the common policy (`report(`), which opens the panel;
      //   · RENDER the panel (`<StepUpRequiredState`);
      //   · give the step-up's own COPY when the branch decides not a screen but a
      //     message — it is the case of the summary notice in `session-viewer`, which chooses between
      //     «not configured», «disabled» and «the session needs to be elevated». Delegating
      //     does not apply there: there is no action to resume, there is a text to get right.
      //
      // What NONE of the three allows is recognizing the ceremony and carrying on as if nothing happened,
      // which is what this cell exists to prevent.
      const HACE_ALGO = /report\(|<StepUpRequiredState|privileged\.stepUp/
      if (!HACE_ALGO.test(cerca)) {
        // ⛔ FOURTH FORM, and it also came from measuring: a DERIVED BOOLEAN
        //    (`const necesitaCeremonia = …`) whose response is rendered further down, where the
        //    name is used. No line window can see it, so the NAME is followed. It is the
        //    same fix I already made in the detail-sheet guard; it was missing here, and
        //    the failure of `workflows-tab` when widening the list to the nine shows it.
        // The declaration can be SEVERAL lines above: a predicate with three
        // conjunctions takes four lines, and looking only at the previous one does not find it —
        // it failed exactly like that in `workflows-tab`. It is searched backwards within the same block.
        let nombre: string | undefined
        for (let k = i; k >= Math.max(0, i - 6); k--) {
          const m =
            l[k]?.match(/const\s+(\w+)\s*=\s*$/) ??
            l[k]?.match(/const\s+(\w+)\s*=/)
          if (m) {
            nombre = m[1]
            break
          }
        }
        const usadoConRespuesta =
          nombre !== undefined &&
          l.some(
            (x, j) =>
              j > i &&
              x.includes(nombre) &&
              HACE_ALGO.test(
                l
                  .slice(j)
                  .filter((y) => y.trim().length > 0)
                  .slice(0, 1 + VENTANA)
                  .join('\n'),
              ),
          )
        expect(
          usadoConRespuesta,
          `${rel}:${i + 1} recognizes the ceremony and does nothing with it`,
        ).toBe(true)
      }
      // And if it delegates, it EXITS: reporting and carrying on lets control fall into the accusation below.
      if (/report\(/.test(cerca)) {
        expect(
          /\breturn\b/.test(cerca),
          `${rel}:${i + 1} delegates and does NOT exit — control falls into the accusation`,
        ).toBe(true)
      }
    }
  })

  it('⛔ and none decides a 403 by reading a bare `status === 403`', () => {
    // This pattern escapes an `isForbidden` search and existed in this tree:
    // `routine-policies-view` used it before.
    const culpables = SUJETOS.filter((rel) =>
      leer(rel).some((l) => /\.status\s*===\s*403/.test(l)),
    )
    expect(culpables).toEqual([])
  })

  it('checks every subject in this edition with one decision each', () => {
    // A zero over zero files is not a zero.
    expect(SUJETOS.length).toBe(floorFor(3, 1))
    for (const rel of SUJETOS) {
      const l = leer(rel)
      expect(l.length, `${rel} empty`).toBeGreaterThan(50)
      expect(primera(l, ROL), `${rel} no decide el rol`).not.toBe(
        Number.POSITIVE_INFINITY,
      )
    }
  })
})
