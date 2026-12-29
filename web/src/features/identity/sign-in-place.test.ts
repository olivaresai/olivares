// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A person without a passkey is sent to the page that registers one, by the names the console
// shows in their own language: Settings › Sign-in. People held it once and the texts stayed
// behind, naming a tab that is gone.
import { describe, expect, it } from 'vitest'

type Words = { [key: string]: string | Words }
const at = (words: Words, key: string) =>
  key
    .split('.')
    .reduce<string | Words | undefined>(
      (o, k) => (typeof o === 'object' ? o[k] : undefined),
      words,
    )

const identity = import.meta.glob<Words>('./i18n/*.json', {
  eager: true,
  import: 'default',
})
const shared = import.meta.glob<Words>(
  '../../lib/i18n/locales/*/{nav,settings}.json',
  { eager: true, import: 'default' },
)

describe('where a passkey is registered', () => {
  it.each(Object.entries(identity))('%s names the page', (file, words) => {
    const lang = /(\w+)\.json$/.exec(file)![1]!
    const of = (ns: string) =>
      shared[`../../lib/i18n/locales/${lang}/${ns}.json`]!
    const place = `${at(of('nav'), 'items.settings')} › ${at(of('settings'), 'nav.signIn')}`
    expect(at(words, 'assurance.unenrolled')).toContain(place)
    expect(at(words, 'stepUpPolicy.refused.passkey_not_enrolled')).toContain(
      place,
    )
  })
})
