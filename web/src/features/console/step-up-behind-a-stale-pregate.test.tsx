// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repo root.
//
// A pre-gate does not fully cover step-up handling; this invariant protects that distinction.
//
// `RequireAssurance` reads cached `principal.aal` (`features/identity/assurance.tsx:49-78`).
// `whoami` has a 60-second `staleTime` and no `refetchInterval` (`lib/auth/context.tsx:68-78`).
// The engine downgrades AAL3 to AAL1 after 15 minutes and recalculates effective AAL on each
// authentication (`core/auth/assurance.go:31-54`). The client handles 401 globally but passes
// 403 to the mutation (`lib/api/client.ts:167-184`).
//
// The cache can say AAL3 while the engine says AAL1. The pre-gate allows the write, the engine
// returns `step_up_required`, and a manual mutation previously displayed a red error without
// offering step-up.
//
// Verify paths by route, not method name (the inventory mistake in):
//   connector test: POST /v1/console/connectors/test, server.go:721 -> handleTestConnector
//   SSO test: POST /v1/console/sso/**/test, server.go:672 -> handleTestSSOConfig
//   license install: POST /v1/console/license, server.go:732 -> handleInstallLicense
//   license remove: DELETE /v1/console/license, server.go:733 -> handleUninstallLicense
//   activation: POST /v1/console/activation/apply, server.go:742 -> handleActivationApply
//
// All five handlers call `s.requireAAL3(...)`. The engine's route comments document AAL3
// step-up for install/uninstall writes and the apply write.
//
// Individual tab suites exercise the screens. This local AST test protects their shared
// handling pattern, which can regress when another manual mutation is added behind a pre-gate.
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { floorFor, HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import {
  formatInspection,
  inspectCeremonySource,
} from './step-up-ceremony-guard'

const AQUI = dirname(fileURLToPath(import.meta.url))
const SALUD = join(AQUI, '..', 'health')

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

const leer = (ruta: string) => sinComentarios(readFileSync(ruta, 'utf8'))

// The SSO test is the provider form's (sso-form.tsx, Business, I4), the system health tab is
// the health folder's (Engineer, V11) and the Business families of the license page are the
// LicenseActivation slot's (license-tab.tsx, Business, V15). The Community export withholds all
// three: the exported tree holds the connectors tab and the license page, whose install asks
// for the ceremony itself.
const SUJETOS: Array<[string, string]> = [
  ['connectors-tab.tsx', join(AQUI, 'connectors-tab.tsx')],
  ['license-page.tsx', join(AQUI, 'license-page.tsx')],
  ...(HOLDS_EDITION_FOLDERS
    ? ([
        ['license-tab.tsx', join(AQUI, 'license-tab.tsx')],
        ['sso-form.tsx', join(AQUI, 'sso-form.tsx')],
        ['system-health-tab.tsx', join(SALUD, 'system-health-tab.tsx')],
      ] as Array<[string, string]>)
    : []),
]

describe('las escrituras gateadas por AAL3 ofrecen la ceremonia, no un rojo', () => {
  it('each subject knows the ceremony by its CODE', () => {
    for (const [nombre, ruta] of SUJETOS) {
      const lineas = leer(ruta)
      expect(
        lineas.some((l) => l.includes('isStepUpRequired')),
        `${nombre} no menciona isStepUpRequired`,
      ).toBe(true)
    }
  })

  it('⛔ and none decides a 403 by reading a bare `status === 403`', () => {
    // `system-health-tab` did it: `mutation.error.status === 403` treated a ROLE refusal and a ceremony
    // the same. `ApiError.isForbidden` (errors.ts:59-61) IS that comparison, so
    // writing it by hand adds nothing and does reopen the defect — and, worse, makes it invisible to a
    // sweep that looks for `isForbidden`.
    const culpables = SUJETOS.filter(([, ruta]) =>
      leer(ruta).some((l) => /\.status\s*===\s*403/.test(l)),
    ).map(([n]) => n)
    expect(culpables).toEqual([])
  })

  it('and the sweep LOOKED at something: the subjects exist and decide on 403', () => {
    // ⛔ A zero over zero files is not a zero. If a `join` broke or a file were
    //    renamed, the two cells above would pass without having read anything.
    expect(SUJETOS.length).toBe(floorFor(5, 2))
    for (const [nombre, ruta] of SUJETOS) {
      const lineas = leer(ruta)
      expect(lineas.length, `${nombre} empty`).toBeGreaterThan(100)
      expect(
        lineas.some(
          (l) => l.includes('isForbidden') || l.includes('isStepUpRequired'),
        ),
        `${nombre} decides on no 403`,
      ).toBe(true)
    }
  })

  it('and EVERY ceremony branch delegates or draws: it does not count that another one of the same file does it', () => {
    // Positive isStepUpRequired accesses are classified by AST: an imperative
    // catch/onError must call report and return in that branch; a mutation.error
    // predicate must mount StepUpRequiredState on its true arm; a pure classifier
    // must bind each call and paint StepUpRequiredState when the result is stepUp.
    for (const [nombre, ruta] of SUJETOS) {
      const insp = inspectCeremonySource(nombre, readFileSync(ruta, 'utf8'))
      expect(
        insp.references.length,
        `${nombre} has no positive isStepUpRequired access`,
      ).toBeGreaterThan(0)
      expect(insp.failures, formatInspection(insp)).toEqual([])
    }
  })
})

// Preserve the G3 controls against both live readers using the shared AST guard.
describe('read-classification discovery controls', () => {
  const source = readFileSync(join(AQUI, 'connectors-tab.tsx'), 'utf8')
  const inspectClassifier = (text: string) =>
    inspectCeremonySource('connectors-tab.tsx', text).references.filter(
      (reference) => reference.kind === 'classifier',
    )

  it('follows the live classifier to both independently rendered readers', () => {
    const references = inspectClassifier(source)
    expect(references).toHaveLength(1)
    expect(references[0]?.ok).toBe(true)
  })

  it.each(['catalogAdmission', 'rosterAdmission'])(
    'rejects a dropped %s ceremony arm',
    (reader) => {
      const changed = source.replace(
        `${reader} === 'stepUp'`,
        `${reader} === 'forbidden'`,
      )
      expect(changed).not.toBe(source)
      const references = inspectClassifier(changed)
      expect(references).toHaveLength(1)
      expect(references[0]?.ok).toBe(false)
    },
  )

  it('does not accept an unused classifier return as handling', () => {
    const changed = source.replaceAll(
      '= readAdmission(',
      '= ignoredClassification(',
    )
    expect(changed).not.toBe(source)
    const references = inspectClassifier(changed)
    expect(references).toHaveLength(1)
    expect(references[0]?.ok).toBe(false)
  })
})
