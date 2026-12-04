// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE WORD FOR THE ACCOUNT. The session card and the context pane label the row that holds the
// account's reference with the product's word, as the launch dialog does (agentops
// account-words.test.ts), in every locale: the same word as the pane's own «Account» fact.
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

const LOCALES = { de, en, es, fr, it: it_, ja, ko, pt, ru, uk, zh }

type Dict = {
  card: { profile: string }
  context: { profile: string; facts: { account: string } }
}

describe('the session card and the context pane label the account reference «Account»', () => {
  it.each(Object.entries(LOCALES))('%s', (_, dict) => {
    const d = dict as unknown as Dict
    expect(d.card.profile).toBe(d.context.facts.account)
    expect(d.context.profile).toBe(d.context.facts.account)
  })

  it('says it in English', () => {
    expect((en as unknown as Dict).card.profile).toBe('Account')
  })
})
