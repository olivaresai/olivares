// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'

// Area 4954, C19 and row 2 (/identity). The words and the classes are read as text, so a label
// added later is held by the same rules as the ones here, in every language the area has.
const locales = import.meta.glob<unknown>(
  ['./i18n/*.json', '../console/i18n/*.json'],
  { eager: true, import: 'default' },
)
const sources = import.meta.glob<string>(
  [
    './*.tsx',
    '!./*.test.tsx',
    '../console/people-tab.tsx',
    '../console/sso-tab.tsx',
  ],
  { eager: true, query: '?raw', import: 'default' },
)

function strings(node: unknown, path = ''): [string, string][] {
  if (typeof node === 'string') return [[path, node]]
  if (node && typeof node === 'object')
    return Object.entries(node).flatMap(([key, value]) =>
      strings(value, `${path}.${key}`),
    )
  return []
}

/**
 * The acronyms the console writes in capitals as the protocols do. «ACS» is the SAML
 * assertion consumer service, kept in capitals in every language: «ACS-URL» in German,
 * «URL ACS» in Spanish, French, Italian and Ukrainian.
 */
const ACRONYMS = new Set([
  'PKCE',
  'PATCH',
  'PKCE S256',
  'ACS URL',
  'ACS-URL',
  'URL ACS',
])

describe('/identity copy (C19)', () => {
  const all = Object.entries(locales).flatMap(([file, mod]) =>
    strings(mod).map(([key, text]) => ({ file, key, text })),
  )

  it('has strings to read in every locale of both features', () => {
    expect(new Set(all.map((s) => s.file)).size).toBe(22)
  })

  it('writes no label in capitals: a group is told apart by space, not an eyebrow', () => {
    const shouted = all.filter(
      ({ text }) => /^[A-Z][A-Z0-9 /-]{3,}$/.test(text) && !ACRONYMS.has(text),
    )
    expect(shouted.map((s) => `${s.file}${s.key}: ${s.text}`)).toEqual([])
  })

  it('does not set a capitals class on a heading or label', () => {
    for (const [file, source] of Object.entries(sources)) {
      expect(source, file).not.toMatch(
        /\buppercase\b|tracking-wider|tracking-widest/,
      )
    }
  })

  it('names the single sign-on setting once: no «SSO / IdP» beside «Single sign-on»', () => {
    const doubled = all.filter(({ text }) => /\bSSO ?\/ ?IdP\b/i.test(text))
    expect(doubled.map((s) => `${s.file}${s.key}: ${s.text}`)).toEqual([])
  })

  it('holds the members table in its own scroller, so it fits its pane at 1280', () => {
    const people = sources['../console/people-tab.tsx']!
    expect(people.indexOf('<XScroll')).toBeGreaterThan(-1)
    expect(people.indexOf('<XScroll')).toBeLessThan(
      people.indexOf('<StaticTable'),
    )
  })
})

/**
 * The place is People, and so is its first tab and the page that tab opens (CONCEPT 1.3:
 * Personas › Personas). The tab and the page said «Identity» in six languages and a third
 * word in two, under a sidebar entry that said People: three names for one door.
 */
describe('People: the tab and its page carry the place’s name in every language', () => {
  const nav = import.meta.glob<{
    places: Record<string, string>
    items: Record<string, string>
  }>('../../lib/i18n/locales/*/nav.json', { eager: true, import: 'default' })
  const page = import.meta.glob<{ title: string }>('./i18n/*.json', {
    eager: true,
    import: 'default',
  })
  const languages = Object.keys(nav).map((p) => p.split('/').at(-2)!)

  it('covers every language of the console', () => {
    expect(languages).toHaveLength(11)
  })

  it.each(languages)('%s', (lang) => {
    const words = nav[`../../lib/i18n/locales/${lang}/nav.json`]!
    const people = words.places.people
    expect(words.items.identity).toBe(people)
    expect(page[`./i18n/${lang}.json`]!.title).toBe(people)
  })
})
