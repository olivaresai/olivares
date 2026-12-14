// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CLC-R2: Community copy must not assert a currently verified license beside No
// license.
import { readdirSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const DIR = 'src/features/console/i18n'
// The console's languages, as the app ships them (lib/i18n), not a list kept here.
const LOCALES = LANGUAGE_CODES

type LocaleFile = {
  license: {
    helpBody: string
    communityNote: string
    key: { label: string; description: string; submitAndSwitch: string }
  }
}

function load(locale: string): LocaleFile {
  return JSON.parse(readFileSync(`${DIR}/${locale}.json`, 'utf8')) as LocaleFile
}

// prettier-ignore
const portugueseShownLeftover = 'uma licença verificada é mostrada' // language-data: Portuguese leftover wording, rejected

const leftoverShown = [
  /a verified license is shown/i,
  /se muestra una licencia verificada/i,
  // language-data-begin: localized wording of the license notice that the test refuses in every language
  /una licencia verificada se muestra aquí/i,
  /eine verifizierte Lizenz wird angezeigt/i,
  /wird eine verifizierte Lizenz hier angezeigt/i,
  /une licence vérifiée s'affiche/i,
  // language-data-end
  /una licenza verificata viene mostrata/i,
  /検証済みライセンスは表示され/,
  /显示已验证的许可证/,
  /已验证的许可证会显示在此/,
  /проверенная лицензия показывается/,
  /확인된 라이선스가 여기에 표시됩니다/,
  /перевірена ліцензія показується/,
  new RegExp(portugueseShownLeftover),
]

describe('license copy honesty (CLC-R2)', () => {
  it('covers every shipped console language and no other', () => {
    const files = readdirSync(DIR)
      .filter((name) => name.endsWith('.json'))
      .map((name) => name.replace(/\.json$/, ''))
      .sort()
    expect(files).toEqual([...LOCALES].sort())
  })

  for (const locale of LOCALES) {
    it(`${locale}: Community note and apply help are conditional, not a current verified license`, () => {
      const bundle = load(locale)
      // The rule: each language says it in its own words, and none of them
      // asserts a verified license shown beside No license (the patterns below).
      expect(bundle.license.communityNote.trim()).not.toBe('')
      expect(bundle.license.helpBody.trim()).not.toBe('')
      if (locale !== 'en')
        expect(bundle.license.communityNote).not.toBe(
          load('en').license.communityNote,
        )
      for (const leftover of leftoverShown) {
        expect(
          bundle.license.communityNote,
          `${locale} communityNote asserts a shown verified license`,
        ).not.toMatch(leftover)
        expect(
          bundle.license.helpBody,
          `${locale} helpBody asserts a shown verified license`,
        ).not.toMatch(leftover)
      }
    })
  }
})

// The form takes an activation key, and Activate and switch is what changes the build. A buyer
// holds a license file and an activation key; a label that names neither, or a note that says no
// license changes this build beside the button that does, sends them to the wrong one.
describe('activation key copy', () => {
  for (const locale of LOCALES) {
    it(`${locale}: the key field is named as its description names what to paste`, () => {
      const { key } = load(locale).license
      expect(key.description.toLocaleLowerCase(locale)).toContain(
        key.label.toLocaleLowerCase(locale),
      )
    })

    it(`${locale}: the Community note and the apply help name the action that switches the build`, () => {
      const { communityNote, helpBody, key } = load(locale).license
      expect(communityNote).toContain(key.submitAndSwitch)
      expect(helpBody).toContain(key.submitAndSwitch)
    })
  }
})
