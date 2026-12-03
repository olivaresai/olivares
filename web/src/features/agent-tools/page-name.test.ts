// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { FEATURE_VIEWS } from '@/features/registry'
import de from '@/lib/i18n/locales/de/nav.json'
import en from '@/lib/i18n/locales/en/nav.json'
import es from '@/lib/i18n/locales/es/nav.json'
import fr from '@/lib/i18n/locales/fr/nav.json'
import it_ from '@/lib/i18n/locales/it/nav.json'
import ja from '@/lib/i18n/locales/ja/nav.json'
import ko from '@/lib/i18n/locales/ko/nav.json'
import ru from '@/lib/i18n/locales/ru/nav.json'
import zh from '@/lib/i18n/locales/zh/nav.json'

// One name per thing: a place of the left navigation whose first page already has a name is
// called by that name (Overview, Sessions, Security), so the sidebar, the page title, the
// palette and the row above a page read the same word in every language.
const SAME_NAME: Readonly<Record<string, string>> = {
  now: 'home',
  sessions: 'sessions',
  security: 'security',
  settings: 'settings',
}

const REGISTERED = new Set([
  ...FEATURE_VIEWS.map((view) => view.id),
  'settings',
])
const EDITION_NAV = import.meta.glob<{ items?: object }>(
  '../*/i18n/*/nav.json',
  { eager: true, import: 'default' },
)
const CATALOGS = { de, en, es, fr, it: it_, ja, ko, ru, zh }
function editionItems(nav: object): Record<string, string> {
  const lng = Object.entries(CATALOGS).find(([, c]) => c === nav)?.[0] ?? 'en'
  return Object.assign(
    {},
    ...Object.entries(EDITION_NAV)
      .filter(([file]) => file.split('/').at(-2) === lng)
      .map(([, labels]) => labels.items ?? {}),
  ) as Record<string, string>
}

describe('a place and its first page share one name', () => {
  it.each(Object.entries(CATALOGS))('in %s', (_, nav) => {
    for (const [place, page] of Object.entries(SAME_NAME)) {
      // A first page placed above Community (Security, Engineer) keeps its label with
      // its folder (features/<dir>/edition-nav.json); a tree without it has no page.
      if (!REGISTERED.has(page)) continue
      const items = {
        ...(nav.items as Record<string, string>),
        ...editionItems(nav),
      }
      const places = nav.places as Record<string, string>
      expect(items[page], page).toBeTruthy()
      expect(places[place], place).toBe(items[page])
    }
  })
})
