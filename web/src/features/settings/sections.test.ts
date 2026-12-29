// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { createRouter } from '@tanstack/react-router'
import i18n from 'i18next'
import { beforeAll, describe, expect, it } from 'vitest'
import { routeTree } from '@/app/routes'
import { BUSINESS_ONLY_VIEW_IDS, FEATURE_VIEWS } from '@/features/registry'
import census from '@/features/route-census.json'
import {
  findSections,
  MOVED_SECTIONS,
  SETTINGS_SECTIONS,
  settingsSearchEntries,
  settingsSections,
} from './sections'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { withEveryLanguage } from '@/test/languages'
// The words of the settings other folders hold, which the page registers with their parts.
import '@/features/console/i18n'
import '@/features/identity/i18n'
import '@/features/server-trust/i18n'

withEveryLanguage()

// The sections that host another page of the console, and the page each hosts.
const HOSTED = [['setup', 'onboarding']] as const

const SECTION_NAMES = import.meta.glob<{ nav: Record<string, string> }>(
  '@/lib/i18n/locales/*/settings.json',
  { eager: true, import: 'default' },
)
const PAGE_NAMES = import.meta.glob<{ items: Record<string, string> }>(
  '@/lib/i18n/locales/*/nav.json',
  { eager: true, import: 'default' },
)

describe('settings sections that host a page', () => {
  beforeAll(async () => {
    await i18n.changeLanguage('en')
  })

  // One page, one name: the Settings list, the palette and the page agree.
  it.each(HOSTED)('names %s as the page %s, in every language', (id, view) => {
    expect(Object.keys(SECTION_NAMES).length).toBeGreaterThanOrEqual(11)
    for (const [file, bundle] of Object.entries(SECTION_NAMES)) {
      const page = PAGE_NAMES[file.replace(/settings\.json$/, 'nav.json')]
      expect(bundle.nav[id], file).toBe(page?.items[view])
    }
  })

  it.each(HOSTED)(
    'offers %s to a person who may open %s, in the list and in the palette',
    (id) => {
      const gate = () => true
      expect(settingsSections(false, gate).map((s) => s.id)).toContain(id)
      const entry = settingsSearchEntries(i18n.t, false, gate).find(
        (e) => e.sectionId === id,
      )
      // The palette opens the section inside Settings, never the page it hosts.
      expect(entry?.path).toBe(`/settings?section=${id}`)
    },
  )

  it.each(HOSTED)(
    'withholds %s from the list and the palette when %s is not navigable',
    (id, view) => {
      const gate = (v: { id: string }) => v.id !== view
      expect(settingsSections(true, gate).map((s) => s.id)).not.toContain(id)
      expect(
        settingsSearchEntries(i18n.t, true, gate).map((e) => e.sectionId),
      ).not.toContain(id)
    },
  )

  // Settings gates a hosted page by navigable() alone, which treats an unknown capability
  // answer as open; the route gate (RequirePermission) is stricter. A page that declares a
  // capability question or a continuity boundary must keep its route gate, so it may not be hosted.
  it('hosts only pages that declare no capability question and no continuity boundary', () => {
    const entries: readonly { id: string; view?: string }[] = SETTINGS_SECTIONS
    const hosted = entries.filter((s) => s.view)
    expect(hosted.map((s) => s.id)).toEqual(['setup'])
    for (const { id, view } of hosted) {
      // Deployment is a Business page: a Community registry does not hold it.
      const page = FEATURE_VIEWS.find((v) => v.id === view)
      expect(
        page !== undefined || BUSINESS_ONLY_VIEW_IDS.includes(view!),
        `${id}: ${view} is neither registered nor a Business-only page`,
      ).toBe(true)
      expect(page?.capability, id).toBeUndefined()
      expect(page?.continuity, id).toBeUndefined()
    }
  })

  it('keeps the plain sections whatever the gate answers', () => {
    const none = () => false
    expect(settingsSections(false, none).map((s) => s.id)).toEqual([
      'general',
      'newSessions',
      'notifications',
      'keyboard',
      'dictation',
      'permissions',
      'edition',
      'signIn',
      'about',
    ])
  })
})

// 0.5 one navigation: a section that repeated a place of the sidebar (AI tools, Files &
// workspaces, Operations) left Settings; its old address lands on that place's page.
const MOVED = [
  ['aiTools', '/providers'],
  ['workspaces', '/workspace'],
  ['deploy', '/deploy'],
  ['updates', '/updates'],
] as const

describe('the search of the page', () => {
  const everyone = settingsSections(true, () => true)

  it.each(LANGUAGE_CODES)(
    'finds every section by the name of each of its settings in %s',
    async (lng) => {
      await i18n.changeLanguage(lng)
      for (const section of everyone)
        for (const key of [
          `settings:nav.${section.id}`,
          ...(section.names ?? []),
        ]) {
          const name = i18n.t(key, { defaultValue: '' })
          // A module this console has no words for is named by its id, on its own page only.
          if (!name && key.startsWith('settings:modules.names.')) continue
          expect(name, `${lng}: ${key}`).not.toBe('')
          expect(
            findSections(i18n.t, everyone, name).map((f) => f.section.id),
            `${lng}: ${name}`,
          ).toContain(section.id)
        }
      await i18n.changeLanguage('en')
    },
  )

  it('names the settings that matched, and finds nothing for an empty search', () => {
    expect(findSections(i18n.t, everyone, '  ')).toEqual([])
    const tracing = findSections(i18n.t, everyone, 'collector')
    expect(tracing.map((f) => [f.section.id, f.settings])).toEqual([
      ['tracing', ['Collector endpoint']],
    ])
  })
})

describe('sections another place holds', () => {
  it.each(MOVED)('offers no %s section, in the list or the palette', (id) => {
    const gate = () => true
    expect(SETTINGS_SECTIONS.map((s) => s.id)).not.toContain(id)
    expect(settingsSections(true, gate).map((s) => s.id)).not.toContain(id)
    expect(
      settingsSearchEntries(i18n.t, true, gate).map((e) => e.sectionId),
    ).not.toContain(id)
  })

  it('names exactly these moves, each to a page the console serves or answers for Business', () => {
    expect(Object.entries(MOVED_SECTIONS)).toEqual(MOVED)
    for (const [, path] of MOVED)
      expect(
        FEATURE_VIEWS.some((v) => v.path === path) ||
          census.business_paths.includes(path),
        path,
      ).toBe(true)
  })

  it.each(MOVED)(
    'redirects /settings?section=%s to %s, keeping the rest of the query and the hash',
    (section, to) => {
      const router = createRouter({ routeTree })
      const route = router.routesById['/app/settings']
      const beforeLoad = route.options.beforeLoad as (ctx: {
        search: Record<string, unknown>
      }) => void
      try {
        beforeLoad({
          search: { section, add: 'anthropic', returnTo: '/onboarding' },
        })
        throw new Error(`section=${section} did not redirect`)
      } catch (redirect) {
        expect(redirect).toMatchObject({
          options: {
            to,
            search: { add: 'anthropic', returnTo: '/onboarding' },
            hash: true,
            replace: true,
          },
        })
      }
    },
  )

  it('leaves every other section in Settings', () => {
    const router = createRouter({ routeTree })
    const beforeLoad = router.routesById['/app/settings'].options
      .beforeLoad as (ctx: { search: Record<string, unknown> }) => void
    for (const { id } of SETTINGS_SECTIONS)
      expect(() => beforeLoad({ search: { section: id } })).not.toThrow()
    expect(() => beforeLoad({ search: {} })).not.toThrow()
  })
})

describe('the Archive section', () => {
  // The archive is the Sessions page's own sessions: offered where that page opens.
  it('is offered only where the Sessions page opens', () => {
    const only = (id: string) => (view: { id: string }) => view.id === id
    expect(
      settingsSections(false, only('sessions')).map((s) => s.id),
    ).toContain('archive')
    expect(
      settingsSections(false, only('onboarding')).map((s) => s.id),
    ).not.toContain('archive')
  })

  it('is found by the palette under its name', () => {
    expect(
      settingsSearchEntries(i18n.t, false, () => true).find(
        (entry) => entry.id === 'archive',
      )?.path,
    ).toBe('/settings?section=archive')
  })
})

describe('the palette after setup', () => {
  // Setup leaves the Settings list once it is done (settings-section-navigation.tsx), but
  // stays a section: the palette and its address still open it.
  it('still finds Setup, where its page opens', () => {
    expect(
      settingsSearchEntries(i18n.t, true, () => true).map((e) => e.sectionId),
    ).toContain('setup')
  })
})

describe('the palette finds Appearance', () => {
  beforeAll(async () => {
    await i18n.changeLanguage('en')
  })

  // Font size and contrast are rows of General › Appearance: the palette's entry for
  // General answers to their names, as the page's own search does.
  it.each(['appearance', 'font size', 'contrast'])(
    'opens General for «%s»',
    (word) => {
      const general = settingsSearchEntries(i18n.t, true, () => true).find(
        (entry) => entry.id === 'general',
      )
      expect(general?.haystack.aliases.some((a) => a.includes(word))).toBe(true)
    },
  )
})

// My accounts, a person's own provider accounts and vendor keys, is a section for whoever may
// keep either (sessions:own-account:write, sessions:own-vendor-key:write), a member included, and
// for nobody else. The gate is the production one, asked with that permission.
describe('My accounts', () => {
  const gateOf =
    (held: string[]) => (_view: unknown, section?: { requires: string }) =>
      !section || held.includes(section.requires)

  // A person confined to one department keeps keys of their own and no account.
  it.each(['sessions:own-account:write', 'sessions:own-vendor-key:write'])(
    'is offered to whoever holds %s, in the list and the palette',
    (held) => {
      const gate = gateOf([held])
      expect(settingsSections(false, gate).map((s) => s.id)).toContain(
        'accounts',
      )
      expect(
        settingsSearchEntries(i18n.t, false, gate).find(
          (e) => e.sectionId === 'accounts',
        )?.path,
      ).toBe('/settings?section=accounts')
    },
  )

  it('is offered to nobody who may not', () => {
    const gate = gateOf([])
    expect(settingsSections(true, gate).map((s) => s.id)).not.toContain(
      'accounts',
    )
  })

  it('is named in every language', () => {
    for (const [file, bundle] of Object.entries(SECTION_NAMES))
      expect(bundle.nav.accounts, file).toBeTruthy()
  })
})

describe('Dictation', () => {
  it('is offered in Settings and the palette from Community upward', () => {
    const none = () => false
    expect(settingsSections(false, none).map((s) => s.id)).toContain(
      'dictation',
    )
    expect(
      settingsSearchEntries(i18n.t, false, none).find(
        (e) => e.sectionId === 'dictation',
      )?.path,
    ).toBe('/settings?section=dictation')
  })

  it('is named in every language', () => {
    for (const [file, bundle] of Object.entries(SECTION_NAMES))
      expect(bundle.nav.dictation, file).toBeTruthy()
  })
})
