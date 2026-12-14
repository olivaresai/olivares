// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import i18n, { LANGUAGE_CODES } from '@/lib/i18n'
import { editionName, isCommunityEdition } from './edition'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

describe('isCommunityEdition', () => {
  it('is true only for a build that says it is Community', () => {
    expect(isCommunityEdition('community')).toBe(true)
  })

  it.each(['enterprise', 'business', '', undefined])(
    'is false for %j: an unnamed edition is unknown, never Community',
    (edition) => {
      expect(isCommunityEdition(edition)).toBe(false)
    },
  )
})

describe('editionName', () => {
  const t = i18n.t.bind(i18n)

  it.each([
    ['community', undefined, 'Olivares AI Community'],
    ['community', 'engineer', 'Olivares AI Community'],
    ['enterprise', undefined, 'Olivares AI Business'],
    ['enterprise', 'community', 'Olivares AI Community'],
    ['enterprise', 'platinum', 'Olivares AI Business'],
    ['enterprise', 'engineer', 'Olivares AI Engineer'],
    ['enterprise', 'business', 'Olivares AI Business'],
    [
      'enterprise',
      'enterprise',
      'Olivares AI Business (Olivares AI Enterprise contract)',
    ],
  ])(
    'names build %j with licensed edition %j as %j: what the license grants on the licensed build, else the build',
    (build, licensed, name) => {
      expect(editionName(build, t, licensed)).toBe(name)
    },
  )

  it('names nothing for a build it does not know', () => {
    expect(editionName(undefined, t, 'engineer')).toBeUndefined()
    expect(editionName('other', t)).toBeUndefined()
  })
})

// An Engineer license read «Business» because no catalog named Engineer. Settings
// names an edition from edition.editions, the license panel from license.editions; both are
// the products' names, kept in Latin script in every language.
type Names = Record<string, string>
const SETTINGS = import.meta.glob<{ edition: { editions: Names } }>(
  '@/lib/i18n/locales/*/settings.json',
  { eager: true, import: 'default' },
)
const CONSOLE = import.meta.glob<{ license: { editions: Names } }>(
  '@/features/console/i18n/*.json',
  { eager: true, import: 'default' },
)

describe('every language names three editions and the additional contractual scope', () => {
  const editions = {
    community: 'Olivares AI Community',
    engineer: 'Olivares AI Engineer',
    business: 'Olivares AI Business',
  }
  const catalog = <T>(files: Record<string, T>, suffix: string) =>
    Object.entries(files).find(([path]) => path.endsWith(suffix))?.[1]

  it.each(LANGUAGE_CODES)('%s', (lng) => {
    const settings = catalog(SETTINGS, `/locales/${lng}/settings.json`)
    const consoleCatalog = catalog(CONSOLE, `/console/i18n/${lng}.json`)
    const labels = settings!.edition.editions
    expect(Object.keys(labels).sort(), `${lng} settings keys`).toEqual([
      'business',
      'community',
      'engineer',
      'enterprise',
    ])
    expect(labels).toMatchObject(editions)
    expect(labels.enterprise).toContain('Olivares AI Business')
    expect(labels.enterprise).toContain('Olivares AI Enterprise')
    expect(consoleCatalog?.license.editions, `${lng} console`).toEqual(labels)
  })
})
