// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ⛔ WHY IT EXISTS. The screenshot review of 2026-08-31 reported «1 open incidents»
// and «1 agents». They were not stray strings: when the form for the relevant
// category is missing, i18next falls back to `_other`, so the defect is one of CLASS and silent.
//
// ⛔⛔ AND WHY IT IS WRITTEN THIS WAY, which is the correction: my FIRST version demanded
// only `_one` and walked a single level of directories. The `sol max` cross-check
// (F-01, HIGH) took it apart with two measurements:
//
//   · demanding `_one` is NOT the invariant. The cardinal categories are the ones CLDR
//     gives each locale: en/de {one,other}; es/fr {one,many,other}; ru
//     {one,few,many,other}; ja/zh {other}. With the old rule, Russian could
//     —and in fact did— render `few` and `many` wrongly with the test GREEN.
//   · the sweep saw `features/<x>/i18n/<loc>.json` and NOTHING ELSE, so
//     `features/automations/workflows/i18n/` stayed out. That is where the broken
//     family was.
//
// Now the category list is given by `Intl.PluralRules` —the same source the
// browser uses— instead of a hand-written list that ages with CLDR, and the sweep
// is RECURSIVE. A hand-written rule ends up describing what its author
// remembered, not what the language requires.
import { describe, expect, it } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

import { LANGUAGE_CODES as LOCALES } from '@/lib/i18n'

/** Every `<something>/i18n/<loc>.json` under `src`, at any depth. */
function recursos(loc: string): string[] {
  const out: string[] = []
  const anda = (dir: string) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
      const p = path.join(dir, e.name)
      if (e.isDirectory()) anda(p)
      else if (e.name === `${loc}.json` && path.basename(dir) === 'i18n')
        out.push(p)
    }
  }
  anda('src')
  return out
}

function hojas(o: unknown, p = ''): string[] {
  if (typeof o === 'string') return [p]
  if (o && typeof o === 'object')
    return Object.entries(o as Record<string, unknown>).flatMap(([k, v]) =>
      hojas(v, p ? `${p}.${k}` : k),
    )
  return []
}

describe('P11 — un contador tiene TODAS las formas que su idioma pide', () => {
  for (const loc of LOCALES) {
    it(`${loc}: no plural family leaves a CLDR category uncovered`, () => {
      const categorias = new Intl.PluralRules(loc, {
        type: 'cardinal',
      }).resolvedOptions().pluralCategories
      const files = recursos(loc)
      // Not vacuous, in BOTH directions: if the sweep stops finding files, or
      // stops finding plural families, the case would pass comparing nothing,
      // which is exactly how the earlier version went green.
      const englishFiles = recursos('en')
      expect(englishFiles.length).toBeGreaterThan(0)
      expect(files.length).toBe(englishFiles.length)

      let familias = 0
      const incompletas: string[] = []
      for (const f of files) {
        const claves = new Set(hojas(JSON.parse(fs.readFileSync(f, 'utf8'))))
        const bases = new Set(
          [...claves]
            .filter((k) => k.endsWith('_other'))
            .map((k) => k.slice(0, -'_other'.length)),
        )
        for (const base of bases) {
          familias++
          const missing = categorias.filter((c) => !claves.has(`${base}_${c}`))
          if (missing.length)
            incompletas.push(`${f}:${base} — missing ${missing.join(', ')}`)
        }
      }
      expect(familias, 'the sweep found no plural families').toBeGreaterThan(5)
      expect(
        incompletas,
        `these families will fall back to «other» in the missing category:\n  ${incompletas.join('\n  ')}`,
      ).toEqual([])
    })
  }
})
