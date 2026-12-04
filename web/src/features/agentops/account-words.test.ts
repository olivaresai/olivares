// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE PRODUCT'S WORD IS «ACCOUNT». The launch dialog's field says it (create.profile); what the
// dialog says around that field says it too, in every locale: everything it can show, which is
// the whole `create` namespace (run-create-dialog.tsx) and the whole `readiness` namespace
// (the Start reasons of the dialog and the requirements panel under Advanced options,
// launch-readiness-panel.tsx), and the session's Details row that holds the same reference.
// «Profile» is the engine's name for the record, not the person's.
import { describe, expect, it } from 'vitest'
import de from './i18n/de.json'
import en from './i18n/en.json'
import es from './i18n/es.json'
import fr from './i18n/fr.json'
import it_ from './i18n/it.json'
import ja from './i18n/ja.json'
import ko from './i18n/ko.json'
import pt from './i18n/pt.json'
import ru from './i18n/ru.json'
import uk from './i18n/uk.json'
import zh from './i18n/zh.json'

// What each locale used for the record before: none of these stems may be left in the
// dialog's own sentences.
const LOCALES = {
  de: [de, ['profil']],
  en: [en, ['profile']],
  es: [es, ['perfil']],
  fr: [fr, ['profil']],
  it: [it_, ['profil']],
  ja: [ja, ['プロファイル']],
  ko: [ko, ['프로필']],
  pt: [pt, ['perfil']],
  ru: [ru, ['профил']],
  uk: [uk, ['профіл']],
  zh: [zh, ['配置文件', '配置档案']],
} as const

/** The only sentences of the dialog's reach that keep «profile»: another concept, not the
 * person's account. Each says why. */
const OTHER_CONCEPTS: Readonly<Record<string, string>> = {
  // An orchestration profile is a kind of agent identity, not a provider account.
  'create.identity.required': 'orchestration profile',
}

type Dict = {
  create: Record<string, unknown> & { profile: string }
  readiness: Record<string, unknown> & { check: { profile: string } }
  info: { providerProfile: string }
}

/** Every string of a namespace, by its dotted key. */
function walk(node: unknown, prefix: string): [string, string][] {
  if (typeof node === 'string') return [[prefix, node]]
  if (node === null || typeof node !== 'object') return []
  return Object.entries(node).flatMap(([key, value]) =>
    walk(value, prefix ? `${prefix}.${key}` : key),
  )
}

/** All the text the launch dialog can put in front of a person, and its Details row. */
function reachable(d: Dict): [string, string][] {
  return [
    ...walk(d.create, 'create'),
    ...walk(d.readiness, 'readiness'),
    ['info.providerProfile', d.info.providerProfile],
  ]
}

describe('the launch dialog says Account, not Provider profile', () => {
  it.each(Object.entries(LOCALES))(
    '%s: nothing the dialog can show keeps a «profile» word',
    (_, [dict, stems]) => {
      const texts = reachable(dict as unknown as Dict)
      expect(texts.length).toBeGreaterThan(100)
      for (const [key, text] of texts) {
        if (key in OTHER_CONCEPTS) continue
        for (const stem of stems)
          expect(text.toLowerCase(), key).not.toContain(stem)
      }
    },
  )

  it.each(Object.entries(LOCALES))(
    '%s: the Details row and the requirement row are labelled as the dialog field is',
    (_, [dict]) => {
      const d = dict as unknown as Dict
      expect(d.info.providerProfile).toBe(d.create.profile)
      expect(d.readiness.check.profile).toBe(d.create.profile)
    },
  )

  it('keeps the list of other concepts honest: each is still a sentence that says profile', () => {
    const english = new Map(reachable(en as unknown as Dict))
    for (const [key, word] of Object.entries(OTHER_CONCEPTS))
      expect(english.get(key)?.toLowerCase(), key).toContain(word)
  })
})
