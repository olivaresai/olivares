// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// THE ONE NAVIGATION, AS A MODEL: the 0.7 map drawn from the registry. Sessions, Files and
// Tools, then the places under More, one noun each and no group; every page this principal may
// open sits in exactly one place; a place appears only when one of its pages opens.
import i18n from 'i18next'
import { describe, expect, it, vi } from 'vitest'
import '@/lib/i18n'
import { APPROVALS_SECTION } from '@/components/layout/shell-sections'
import { BUSINESS_BUILD } from '@/features/business-build'
import {
  FEATURE_VIEWS,
  ROUTE_ALIASES,
  type FeatureView,
} from '@/features/registry'
import census from '@/features/route-census.json'
import { settingsSearchEntries } from '@/features/settings/sections'
import { HOLDS_EDITION_FOLDERS, isRegistered } from '@/test/edition-tree'
import {
  authorizedEntries,
  isListed,
  permissionGate,
  rankNavMatches,
  type ViewGate,
} from './model'
import {
  PLACES,
  buildNavSearchIndex,
  businessRows,
  currentPlace,
  placeOfView,
  placeOpenedAt,
  placePages,
  settingsPlace,
  sidebarPlaces,
  sidebarSections,
  type PlaceId,
} from './places'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

const everything: ViewGate = () => true

const t = i18n.getFixedT('en', 'nav')

describe('the sidebar follows the 0.7 map', () => {
  // Usage holds pages of higher editions only (features/usage, features/finops): the
  // Community console, built without those folders, has nine places.
  const PLACES_IN_ORDER: [string, string | undefined][] = [
    ['Overview', undefined],
    ['Sessions', 'work'],
    ['Files', 'work'],
    ['Tools', 'work'],
    ['Rules', undefined],
    ...(HOLDS_EDITION_FOLDERS
      ? [['Usage', 'reports'] as [string, string]]
      : []),
    ['Audit', 'reports'],
    ['People', undefined],
    ['Security', undefined],
    ['Operations', undefined],
  ]

  it('lists the ten places in order, one noun each, in their groups, with Settings at the foot', () => {
    expect(sidebarPlaces(everything).map((p) => t(`places.${p.id}`))).toEqual(
      PLACES_IN_ORDER.map(([name]) => name),
    )
    expect(sidebarPlaces(everything).map((p) => p.group)).toEqual(
      PLACES_IN_ORDER.map(([, group]) => group),
    )
    expect(t(`places.${settingsPlace().id}`)).toBe('Settings')
    expect(settingsPlace().path).toBe('/settings')
  })

  it('names every place in every shipped language', () => {
    const ids: PlaceId[] = [...PLACES.map((p) => p.id), 'settings']
    const locales = Object.entries(
      import.meta.glob<{ places: Record<string, string> }>(
        '/src/lib/i18n/locales/*/nav.json',
        { eager: true, import: 'default' },
      ),
    )
    expect(locales).toHaveLength(11)
    for (const [file, nav] of locales) {
      const named = ids.map((id) => nav.places?.[id])
      expect(named.every(Boolean), file).toBe(true)
      expect(new Set(named).size, file).toBe(ids.length)
    }
  })

  it('links each place to a page of its own, and none to a Settings section', () => {
    for (const place of sidebarPlaces(everything)) {
      expect(place.path, place.id).not.toBe('/settings')
      const view = FEATURE_VIEWS.find((v) => v.path === place.path)!
      expect(placeOfView(view), place.id).toBe(place.id)
    }
  })
})

describe('the place you click is the place you land on', () => {
  // A fresh install selects no Security or Health module, so its Security and Operations
  // links open the next page the person may open (Kill switch, Backups): that page is the
  // place's, whoever opens it.
  const withoutModules: ViewGate = (view) =>
    !['security', 'health'].includes(view.id)

  it.each([
    ['a person who may open everything', everything],
    ['a person on a fresh install', withoutModules],
  ])(
    'names the page each sidebar link opens by its place: %s',
    (_who, gate) => {
      const places = sidebarPlaces(gate)
      expect(places.length).toBe(HOLDS_EDITION_FOLDERS ? 10 : 9)
      const wrong = [...places, settingsPlace()]
        .map((p) => ({
          place: p.id,
          named: placeOpenedAt(p.path, p.search ?? {}, gate),
        }))
        .filter((p) => p.named !== p.place)
      expect(wrong).toEqual([])
    },
  )

  it('names no other page of a place by the place', () => {
    // Operations opens its own page, which needs no module; with neither it nor Health to
    // open, the next page of the place (Backups) is the one it opens.
    expect(placeOpenedAt('/operations', {}, withoutModules)).toBe('operations')
    expect(
      placeOpenedAt(
        '/backups',
        {},
        (view) => !['operations', 'health'].includes(view.id),
      ),
    ).toBe('operations')
    expect(placeOpenedAt('/backups', {}, everything)).toBeNull()
    expect(
      placeOpenedAt('/settings', { section: 'signIn' }, everything),
    ).toBeNull()
  })

  it('lists the page each place opens under the place in the palette, and keeps its older name as a search word', () => {
    const index = buildNavSearchIndex(t as never)
    const places = sidebarPlaces(everything)
    const rows = places.map((p) => ({
      place: p.id,
      entry: index.find((e) => e.kind === 'view' && e.path === p.path),
      sidebar: t(`places.${p.id}`),
    }))
    expect(rows.filter((r) => r.entry?.label !== r.sidebar)).toEqual([])
    // Operations used to open "Health & SLA": Health keeps its own entry under that name
    // where the console holds it (features/health, which carries that label).
    for (const id of ['health'].filter(isRegistered)) {
      const health = index.find(
        (e) => e.kind === 'view' && e.path === `/${id}`,
      )!
      expect(health.label).toBe(t(`nav:items.${id}`))
    }
  })
})

describe('every page sits in exactly one place', () => {
  it('lists each page the principal may open once across all places, and nothing else', () => {
    const ids = [...PLACES.map((p) => p.id), 'settings' as const]
    const listed = ids.flatMap((id) =>
      placePages(id, everything).map((p) => p.id),
    )
    expect(new Set(listed).size).toBe(listed.length)
    // Two kinds of page are no registered view: the Settings utility, and the
    // section a place opens on as a page of its own (Rules: Approvals, a tab of
    // /permissions). Each is listed once; every other page is a view.
    const sections = PLACES.flatMap((p) => (p.section ? [p.section.key] : []))
    expect(listed).toContain(APPROVALS_SECTION.key)
    const expected = FEATURE_VIEWS.filter(
      (v) =>
        !v.hideInNav &&
        v.navigation.kind === 'feature' &&
        isListed(v, everything),
    ).map((v) => v.id)
    expect(
      listed.filter((id) => id !== 'settings' && !sections.includes(id)).sort(),
    ).toEqual([...expected].sort())
  })

  it('places an edition page no list names by its registry section', () => {
    const edition = {
      id: 'teamCosts',
      path: '/team-costs',
      navigation: {
        kind: 'feature',
        areaId: 'observation',
        sectionId: 'cost-adoption',
      },
    } as unknown as FeatureView
    expect(placeOfView(edition)).toBe('usage')
  })
})

describe('a place appears only where one of its pages opens', () => {
  it('offers a principal with no grant only the places it may open', () => {
    const none = permissionGate(() => false)
    for (const place of sidebarPlaces(none)) {
      if (place.id === 'now') continue
      expect(placePages(place.id, none).length, place.id).toBeGreaterThan(0)
    }
    const offered = sidebarPlaces(none).map((p) => p.id)
    expect(offered).not.toContain('rules')
    expect(offered).not.toContain('sessions')
    expect(offered).toContain('now')
  })

  it('leads Tools with a door when the room is closed to the principal', () => {
    const roomClosed = permissionGate((p) => p !== 'sessions:account:read')
    const tools = sidebarPlaces(roomClosed).find((p) => p.id === 'tools')
    expect(tools?.path).toBe('/providers')
    // API keys retain a distinct Providers tab beside AI tools.
    expect(placePages('tools', everything).map((p) => p.id)).toContain(
      'providers',
    )
  })

  it('opens Rules on the approval queue only with the queue permission', () => {
    const rules = (gate: ViewGate) =>
      sidebarPlaces(gate).find((p) => p.id === 'rules')
    expect(rules(everything)).toMatchObject({
      path: '/permissions',
      search: APPROVALS_SECTION.search,
    })
    const noQueue = permissionGate((p) => p !== APPROVALS_SECTION.requires)
    expect(rules(noQueue)?.path).toBe('/permissions')
    expect(rules(noQueue)?.search).toBeUndefined()
  })

  it('offers Business places only where the edition registers their pages', () => {
    const ids = FEATURE_VIEWS.map((v) => v.id)
    expect(ids.includes('organization')).toBe(BUSINESS_BUILD)
  })
})

/** An edition page, as the Business extension registers it: only its id and section matter here. */
const editionView = (id: string, areaId: string, sectionId: string) =>
  ({
    id,
    path: `/${id}`,
    navigation: { kind: 'feature', areaId, sectionId },
  }) as unknown as FeatureView

/** The registered subset of a list of ids, in the list's order. */
const registered = (ids: readonly string[]) =>
  ids.filter((id) => FEATURE_VIEWS.some((v) => v.id === id))

// The Community posture page leads the Security place (CONCEPT.md §1.3 and §4.22: Security ›
// Posture). It is called Posture, not the place's own name again, so the tab, the palette and the
// page title say which page it is.
describe('the Community posture page is called Posture', () => {
  it('names securityPosture Posture', () => {
    expect(i18n.t('nav:items.securityPosture', { lng: 'en' })).toBe('Posture')
  })
})

describe('Admin and Settings hold what IA.md names (0.5 fold)', () => {
  it('holds posture, supply chain, compliance, Red team and the kill switch in Security; agent risk, the identity inventory and posture export under More', () => {
    expect(placePages('security', everything).map((p) => p.id)).toEqual(
      registered([
        'security',
        'securityPosture',
        'killswitch',
        'attestation',
        'compliance',
        'redteam',
        'agentRisk',
        'identities',
        'postureExport',
      ]),
    )
    expect(placePages('activity', everything).map((p) => p.id)).not.toContain(
      'attestation',
    )
    expect(
      placeOfView(editionView('redteam', 'security-identity', 'defense')),
    ).toBe('security')
  })

  // Every console carries Attestation (proof of origin of the running binary) and a
  // Posture page at /security: the Engineer security page where the tree holds its folder,
  // the Community posture page (securityPosture, which yields the address to it) where it
  // does not. The navigation offers both in every console.
  it('offers /attestation in every console and /security only where it carries Posture', () => {
    const pages = placePages('security', everything)
    const paths = pages.map((page) => page.path)
    expect(paths).toContain('/attestation')
    expect(pages.find((page) => page.path === '/security')?.id).toBe(
      isRegistered('security') ? 'security' : 'securityPosture',
    )
    expect(
      sidebarPlaces(everything).some((place) => place.id === 'security'),
    ).toBe(true)
  })

  it('holds hosts, health, deployment, backups, system updates, webhooks, alerting, inference proxy, residency and tenants in Operations', () => {
    expect(placePages('operations', everything).map((p) => p.id)).toEqual(
      registered([
        'operations',
        'health',
        'backups',
        'updates',
        'eventing',
        'alerting',
        'inferenceProxy',
        'deploy',
        'fleetNodes',
        'circuitBreaker',
        'residency',
        'tenants',
      ]),
    )
    // System updates: the engine checks system:admin, and so does the page's route.
    expect(FEATURE_VIEWS.find((v) => v.id === 'updates')).toMatchObject({
      path: '/updates',
      permission: 'system:admin',
    })
    const noSystem = permissionGate((p) => p !== 'system:admin')
    expect(placePages('operations', noSystem).map((p) => p.id)).not.toContain(
      'updates',
    )
    // The Business extension files these under sections the other places own.
    expect(
      placeOfView(editionView('residency', 'security-identity', 'policy')),
    ).toBe('operations')
    expect(
      placeOfView(editionView('tenants', 'system', 'administration')),
    ).toBe('operations')
  })

  it('files the Business pages a section would put under People or Audit in the job they serve', () => {
    // Nodes and the circuit breaker serve the installation, posture export
    // serves security; the Business extension registers them under the
    // administration, access and audit sections.
    expect(
      placeOfView(editionView('fleetNodes', 'system', 'administration')),
    ).toBe('operations')
    expect(
      placeOfView(editionView('circuitBreaker', 'security-identity', 'access')),
    ).toBe('operations')
    expect(
      placeOfView(
        editionView('postureExport', 'observation', 'audit-recordings'),
      ),
    ).toBe('security')
  })

  // The Business Reports page (the overlay's `reporting`, filed under the audit section) is
  // a place of its own in Oversight: while it is open the sidebar marks Reports, not Audit,
  // whose row it no longer joins.
  it('gives the Business Reports page its own place in Oversight, so the sidebar marks it and not Audit', () => {
    const reporting = editionView(
      'reporting',
      'observation',
      'audit-recordings',
    )
    expect(placeOfView(reporting)).toBe('reports')
    const ids = PLACES.map((p) => p.id)
    expect(ids.indexOf('reports')).toBe(ids.indexOf('activity') + 1)
    expect(PLACES.find((p) => p.id === 'reports')).toMatchObject({
      group: 'reports',
      views: ['reporting'],
    })
    expect(i18n.t('nav:places.reports', { lng: 'en' })).toBe('Reports')
  })

  // One cockpit per row. Where a licensed build registers the organization's cockpit (the
  // overlay's `sessionCockpit`), it takes the Engineer cockpit's slot beside Sessions and the
  // Engineer page is its door (listed only to a person who cannot open it); a phone opens the
  // row at its start with the cockpit current, never on More.
  it('holds one cockpit: the Engineer page is the door of the organization cockpit, which takes its slot', () => {
    const views = PLACES.find((p) => p.id === 'sessions')!.views
    const at = views.indexOf('sessionsInWork')
    expect(views.slice(at, at + 2)).toEqual([
      'sessionsInWork',
      'sessionCockpit',
    ])
    expect(placeOfView(editionView('sessionCockpit', 'ai', 'sessions'))).toBe(
      'sessions',
    )
    if (isRegistered('sessionsInWork'))
      expect(FEATURE_VIEWS.find((v) => v.id === 'sessionsInWork')?.doorTo).toBe(
        'sessionCockpit',
      )
  })

  it('keeps system updates out of Settings: its pages are personal ones', () => {
    expect(placePages('settings', everything).map((p) => p.id)).toEqual([
      'settings',
      'vault',
      'onboarding',
    ])
  })

  it('offers a Community principal no Business destination in any place', () => {
    if (BUSINESS_BUILD) return
    const ids = [...PLACES.map((p) => p.id), 'settings' as const]
    const paths = ids.flatMap((id) =>
      placePages(id, everything).map((p) => p.path),
    )
    expect(paths.filter((p) => census.business_paths.includes(p))).toEqual([])
  })
})

describe('Rules leads with its approval queue, a page of its own in the row', () => {
  it('lists Approvals first, then Permissions, each opening its own tab of the same page', () => {
    const [approvals, permissions] = placePages('rules', everything)
    expect(approvals).toEqual({
      id: 'approvals',
      path: '/permissions',
      search: { tab: 'approvals' },
      more: false,
    })
    expect(permissions).toEqual({
      id: 'permissions',
      path: '/permissions',
      search: { tab: 'policies' },
      more: false,
    })
  })

  it('offers no Approvals page to a person who may not read the queue, and Permissions opens bare', () => {
    const pages = placePages('rules', (_view, section) => !section)
    expect(pages.map((p) => p.id)).not.toContain('approvals')
    expect(pages.find((p) => p.id === 'permissions')?.search).toBeUndefined()
  })
})

describe('a row shows at most five pages of its place; More holds the rest (DESIGN-0.7 section 4)', () => {
  const rowOf = (id: PlaceId, gate: ViewGate = everything) =>
    placePages(id, gate)
      .filter((p) => !p.more)
      .map((p) => p.id)
  const moreOf = (id: PlaceId) =>
    placePages(id, everything)
      .filter((p) => p.more)
      .map((p) => p.id)

  it('names the row and the More of each place', () => {
    // The cockpit follows Sessions where the edition holds it; this gate
    // opens every view, editions included.
    expect(rowOf('sessions')).toEqual(
      registered(['sessions', 'sessionsInWork', 'work', 'communications']),
    )
    expect(moreOf('sessions')).toEqual(
      registered([
        'gitPublication',
        'sandbox',
        'voice',
        'sourceDiff',
        'sessionSchedules',
      ]),
    )
    expect(rowOf('tools')).toEqual(
      registered([
        'agent-tools',
        'providers',
        'models',
        'capabilities',
        'knowledge',
      ]),
    )
    expect(moreOf('tools')).toEqual(
      registered([
        'modelOps',
        'platforms',
        'rateLimits',
        'protocolBindings',
        'apiPlayground',
        'catalog',
        'agentArtifacts',
      ]),
    )
    expect(moreOf('rules')).toEqual(registered(['agentcoreExport']))
    expect(rowOf('activity')).toEqual(
      registered(['audit', 'accessMap', 'logs', 'evals']),
    )
    expect(moreOf('activity')).toEqual(
      registered(['observability', 'dashboards', 'retention', 'reach']),
    )
    expect(rowOf('operations')).toEqual(
      registered(['operations', 'health', 'backups', 'updates', 'eventing']),
    )
    expect(moreOf('operations')).toEqual(
      registered([
        'alerting',
        'inferenceProxy',
        'deploy',
        'fleetNodes',
        'circuitBreaker',
        'residency',
        'tenants',
      ]),
    )
  })

  it('draws no row of more than five pages, even where a closed room lists its doors', () => {
    const roomClosed = permissionGate((p) => p !== 'sessions:account:read')
    for (const gate of [everything, roomClosed])
      for (const id of [...PLACES.map((p) => p.id), 'settings' as const])
        expect(rowOf(id, gate).length, id).toBeLessThanOrEqual(5)
    // Without the edition folders, Tools holds the room's doors and Providers alone.
    expect(rowOf('tools', roomClosed)).toHaveLength(
      HOLDS_EDITION_FOLDERS ? 5 : 3,
    )
  })

  it('counts a page under More as its place for placeOfView', () => {
    const more = PLACES.flatMap((p) =>
      (p.more ?? []).map((id) => [id, p.id] as const),
    )
    expect(more.map(([id]) => id)).toContain('sourceDiff')
    for (const [id, place] of more) {
      const view = FEATURE_VIEWS.find((v) => v.id === id)
      if (view) expect(placeOfView(view), id).toBe(place)
    }
    // An edition page no list names joins the place of its section.
    expect(
      placeOfView(editionView('automations', 'automation', 'workflows')),
    ).toBe('sessions')
  })
})

describe('the current place', () => {
  it.each([
    ['/now', 'now'],
    ['/providers', 'tools'],
    // Communications is Engineer's (features/communications): no place holds its page in
    // a console without that folder.
    [
      '/communications/inbox',
      isRegistered('communicationsInbox') ? 'sessions' : null,
    ],
    ['/permissions', 'rules'],
    ['/settings', 'settings'],
    ['/updates', 'operations'],
    ['/attestation', 'security'],
    ['/console', 'people'],
    ['/no-such-page', null],
  ] as const)('%s is %s', (path, place) => {
    expect(currentPlace(path)).toBe(place)
  })
})

describe('the retired area directories', () => {
  it('land on a page of the place that holds their pages', () => {
    const areas = ROUTE_ALIASES.filter((a) => a.from.startsWith('/areas/'))
    expect(areas).toHaveLength(9)
    // Where the console does not hold the page (an edition folder the export withholds),
    // the bookmark lands on the line that names its edition (route-census edition_paths).
    const editionPaths = census.edition_paths as Record<string, string>
    for (const a of areas) {
      if (a.to === '/settings') continue
      expect(
        FEATURE_VIEWS.some((v) => v.path === a.to) ||
          (!HOLDS_EDITION_FOLDERS && a.to in editionPaths),
        a.from,
      ).toBe(true)
    }
  })
})

describe('"What do I have?" is answered in one place', () => {
  it('holds the workspace, its configured resources and the discovered ones together', () => {
    const files = placePages('files', everything).map((p) => p.id)
    for (const id of registered(['workspaceDashboard', 'estate', 'inventory']))
      expect(files).toContain(id)
  })

  it('names no page after another place, nor after the concept the home is built on', () => {
    const locales = Object.entries(
      import.meta.glob<{
        places: Record<string, string>
        items: Record<string, string>
      }>('/src/lib/i18n/locales/*/nav.json', {
        eager: true,
        import: 'default',
      }),
    )
    for (const [file, nav] of locales)
      for (const view of FEATURE_VIEWS) {
        const label = nav.items?.[view.id]
        if (!label) continue
        const own = placeOfView(view)
        for (const [place, name] of Object.entries(nav.places))
          if (place !== own) expect(label, `${file} ${view.id}`).not.toBe(name)
      }
    // "Estate" is the home's concept (Now): no page or place carries it as its name.
    const en = locales.find(([file]) => file.includes('/en/'))![1]
    for (const name of [
      ...Object.values(en.items),
      ...Object.values(en.places),
    ])
      expect(name).not.toMatch(/^estate$/i)
  })
})

/** The 0.7 map, page by page (DESIGN-0.7 section 4): every page of the sixteen 0.6 places,
 * Business pages included, and the place that holds it now. */
const PLACE_OF: Readonly<Record<string, PlaceId>> = {
  home: 'now',
  ...Object.fromEntries(
    [
      'sessions',
      // The cockpit, Engineer: a page of Sessions.
      'sessionsInWork',
      'agentops',
      'work',
      'communications',
      'communicationsInbox',
      'communicationsNew',
      'communicationsHandoffs',
      'communicationsAdministration',
      'voice',
      'recordings',
      'sandbox',
      'gitPublication',
      'sourceDiff',
      'sessionSchedules',
      'session-viewer',
    ].map((id) => [id, 'sessions']),
  ),
  ...Object.fromEntries(
    ['workspaceDashboard', 'estate', 'inventory', 'workspace-templates'].map(
      (id) => [id, 'files'],
    ),
  ),
  ...Object.fromEntries(
    [
      'agent-tools',
      'providers',
      'providerProfiles',
      'providerBindings',
      'providerAccounts',
      'models',
      'capabilities',
      'knowledge',
      'modelOps',
      'platforms',
      'rateLimits',
      'protocolBindings',
      'apiPlayground',
      'catalog',
      'agentArtifacts',
    ].map((id) => [id, 'tools']),
  ),
  ...Object.fromEntries(
    ['permissions', 'claudePolicy', 'routinePolicies', 'agentcoreExport'].map(
      (id) => [id, 'rules'],
    ),
  ),
  ...Object.fromEntries(
    ['usage', 'finops', 'storedBudgets', 'adoption'].map((id) => [id, 'usage']),
  ),
  ...Object.fromEntries(
    [
      'audit',
      'accessMap',
      'logs',
      'evals',
      'observability',
      'dashboards',
      'retention',
      'reach',
    ].map((id) => [id, 'activity']),
  ),
  ...Object.fromEntries(
    ['identity', 'organization', 'ldapDirectories', 'console'].map((id) => [
      id,
      'people',
    ]),
  ),
  ...Object.fromEntries(
    [
      'security',
      // The Community posture page, which answers /security where the tree withholds the
      // Engineer security folder.
      'securityPosture',
      'agentRisk',
      'identities',
      'attestation',
      'compliance',
      'redteam',
      'killswitch',
      'postureExport',
    ].map((id) => [id, 'security']),
  ),
  ...Object.fromEntries(
    [
      'operations',
      'health',
      'deploy',
      'backups',
      'updates',
      'eventing',
      'alerting',
      'inferenceProxy',
      'fleetNodes',
      'circuitBreaker',
      'residency',
      'tenants',
    ].map((id) => [id, 'operations']),
  ),
  vault: 'settings',
  onboarding: 'settings',
}

describe('the 0.7 map holds every page of the sixteen 0.6 places', () => {
  it('puts every registered page in its new place', () => {
    const wrong = FEATURE_VIEWS.map((v) => [v.id, placeOfView(v)]).filter(
      ([id, place]) => PLACE_OF[id] !== place,
    )
    expect(wrong).toEqual([])
  })

  it('files a Business page no list names by its section, in the place its section moved to', () => {
    expect(
      placeOfView(editionView('automations', 'automation', 'workflows')),
    ).toBe('sessions')
    expect(
      placeOfView(editionView('webhookRoutes', 'automation', 'events')),
    ).toBe('operations')
    expect(
      placeOfView(editionView('skillPacks', 'data-context', 'capabilities')),
    ).toBe('tools')
  })
})

// «Tabs a small team needs first»: CONCEPT.md §1.3 (Every tab and the route it
// keeps) gives the People place four tabs, in this order: People /identity (C),
// Organization /organization (B), Directories /app/directories and /login/directory (B),
// Administration /console (C). The place lists exactly those, in that order, under the ids
// their pages register with (the Business overlay's organization and ldapDirectories), and
// nothing under More; a page that is no tab of §1.3 is not filed here.
describe('People is the tab set of CONCEPT.md §1.3, in its order', () => {
  const people = PLACES.find((p) => p.id === 'people')!
  it('lists People, Organization, Directories and Administration, and nothing more', () => {
    expect(people.views).toEqual([
      'identity',
      'organization',
      'ldapDirectories',
      'console',
    ])
    expect(people.more ?? []).toEqual([])
  })

  it('files no other registered page in People', () => {
    const tabs = new Set(people.views)
    expect(
      FEATURE_VIEWS.filter(
        (v) => placeOfView(v) === 'people' && !tabs.has(v.id),
      ).map((v) => v.id),
    ).toEqual([])
  })

  it('opens each Community tab at the route §1.3 keeps for it', () => {
    const route = (id: string) => FEATURE_VIEWS.find((v) => v.id === id)?.path
    expect(route('identity')).toBe('/identity')
    expect(route('console')).toBe('/console')
    if (isRegistered('organization'))
      expect(route('organization')).toBe('/organization')
    if (isRegistered('ldapDirectories'))
      expect(route('ldapDirectories')).toBe('/app/directories')
  })

  it('files a Business directory page by its section in People, where §1.3 puts it', () => {
    expect(
      placeOfView(
        editionView('ldapDirectories', 'security-identity', 'access'),
      ),
    ).toBe('people')
  })
})

describe('the palette names the place alone and keeps the former names as search words', () => {
  const index = [
    ...buildNavSearchIndex(t),
    ...settingsSearchEntries(i18n.getFixedT('en'), true, everything),
  ]
  const first = (q: string) =>
    rankNavMatches(authorizedEntries(index, everything), q)[0]?.id

  it('says the place without a group', () => {
    for (const id of ['security', 'killswitch'].filter(isRegistered))
      expect(index.find((e) => e.id === id)?.context, id).toBe('Security')
    if (isRegistered('capabilities'))
      expect(index.find((e) => e.id === 'capabilities')?.context).toBe('Tools')
    if (isRegistered('accessMap'))
      expect(index.find((e) => e.id === 'accessMap')?.context).toBe('Audit')
  })

  // A former name of a page this console does not hold finds nothing of it: the page and
  // its labels are withheld with its edition folder.
  const FORMER_NAMES: [string, string][] = [
    ['MCP & skills', 'capabilities'],
    ['Activity & audit', 'audit'],
    ['License', 'edition'],
    ['Work & communications', 'work'],
    ['Sources', 'knowledge'],
    ['Files & workspaces', 'workspaceDashboard'],
    ['Rules & approvals', 'permissions'],
    ['Usage & cost', 'usage'],
    ['People & groups', 'identity'],
    ['Now', 'home'],
    // The row names that became one noun (0.7).
    ['Communications', 'communications'],
    ['Configured resources', 'estate'],
    ['Discovered resources', 'inventory'],
    ['Workspace templates', 'workspace-templates'],
    ['Audit ledger', 'audit'],
    ['Identity & access', 'identity'],
    ['Health & SLA', 'health'],
    ['Webhooks & events', 'eventing'],
    ['Setup wizard', 'onboarding'],
    ['Model Operations', 'modelOps'],
    ['API Playground', 'apiPlayground'],
    ['Agent Artifacts', 'agentArtifacts'],
    ['Platforms', 'platforms'],
    // The page headings that became one noun (DESIGN-0.7 section 10 rule 2).
    ['Backup & Restore', 'backups'],
    ['Claude Code governance', 'claudePolicy'],
    ['Webhooks & event subscriptions', 'eventing'],
    ['Data, knowledge & context', 'knowledge'],
    ['Platforms & lifecycle', 'platforms'],
    ['Security & forensics', 'security'],
    ['Claude Code Adoption', 'adoption'],
    ['Log Viewer', 'logs'],
    ['Approvals and permissions', 'permissions'],
    ['Usage and cost, by account', 'usage'],
    ['Get started', 'onboarding'],
    ['Sign-in and security', 'signIn'],
  ]
  it.each(FORMER_NAMES.filter(([, id]) => index.some((e) => e.id === id)))(
    'finds %s first at the page it opened',
    (former, id) => {
      expect(first(former)).toBe(id)
    },
  )
})

describe('the closed rows of a higher edition', () => {
  const rowsByView = (rows: (id: string) => readonly unknown[]) =>
    Object.fromEntries(
      FEATURE_VIEWS.flatMap((v) =>
        rows(v.id).length ? [[v.id, rows(v.id)]] : [],
      ),
    )
  const businessRow = (id: string) => ({ id, minEdition: 'business' })
  // The rows a page holds sit on that page: in a console without its edition folder
  // (features/work, features/usage) the page and its rows are both absent.
  const ROWS_ON_EVERY_PAGE = {
    work: [businessRow('sessions')],
    'agent-tools': [
      businessRow('providerAssignment'),
      businessRow('limitAssignment'),
    ],
    identity: [businessRow('people')],
    permissions: [businessRow('rules')],
    usage: [businessRow('usage'), businessRow('usageBudgets')],
    security: [
      businessRow('securityCompliance'),
      businessRow('securityRedTeam'),
    ],
    operations: [
      businessRow('operationsDeploy'),
      businessRow('operationsResidency'),
    ],
    // The export of the signed record is Business; the page that holds the
    // record is every edition's, so this row is there in the Community console too.
    audit: [businessRow('auditExport')],
    retention: [businessRow('retentionSchedules')],
  }
  const ROWS = Object.fromEntries(
    Object.entries(ROWS_ON_EVERY_PAGE).filter(([id]) => isRegistered(id)),
  )

  // A registered view placed above Community brings its own row, at its address (`path`):
  // the enterprise overlay's views do, so the table below is the pages' own rows.
  const own = (rows: typeof businessRows) => (id: string) =>
    rows(id).filter((row) => row.path === undefined)

  it('sit on the page of their capability, each with its minimum edition, and nowhere else', () => {
    expect(rowsByView(own(businessRows))).toEqual(ROWS)
  })

  // Nothing places the cockpit above Community yet: its row would be false.
  it('no closed row names the session cockpit', () => {
    const ids = FEATURE_VIEWS.flatMap((v) =>
      own(businessRows)(v.id).map((r) => r.id),
    )
    expect(ids.filter((id) => /cockpit/i.test(id))).toEqual([])
  })

  // Which of them shows is the licensed edition's question (editionCovers, in the shell),
  // never the build's: a Business build lists the same rows.
  it('a Business build lists the same rows', async () => {
    vi.resetModules()
    vi.doMock('@/features/business-build', async (original) => ({
      ...(await original<typeof import('@/features/business-build')>()),
      BUSINESS_BUILD: true,
    }))
    try {
      const business = await import('./places')
      expect(rowsByView(own(business.businessRows))).toEqual(ROWS)
    } finally {
      vi.doUnmock('@/features/business-build')
      vi.resetModules()
    }
  })

  // In a Community export, edition-views.tsx folders are withheld from FEATURE_VIEWS.
  // businessRows must still offer closed Engineer rows for Sessions (cockpit), Files
  // (inventory), Tools (models/knowledge), Rules (managed policy), Audit (access map/usage),
  // and Operations (health/webhooks).
  it('still offers closed Engineer rows when edition views are withheld from FEATURE_VIEWS', async () => {
    vi.resetModules()
    vi.doMock('./model', async (original) => {
      const real = await original<typeof import('./model')>()
      const withheld = new Set([
        'sessionsInWork',
        'work',
        'sandbox',
        'voice',
        'inventory',
        'models',
        'capabilities',
        'knowledge',
        'modelOps',
        'platforms',
        'rateLimits',
        'agentArtifacts',
        'catalog',
        'claudePolicy',
        'usage',
        'adoption',
        'accessMap',
        'evals',
        'observability',
        'retention',
        'reach',
        'health',
        'eventing',
        'alerting',
        'inferenceProxy',
      ])
      const isWithheld = (id: string) =>
        withheld.has(id) || real.viewById(id)?.minEdition !== undefined
      return {
        ...real,
        viewById: (id: string) =>
          isWithheld(id) ? undefined : real.viewById(id),
        navViewById: (id: string) =>
          isWithheld(id) ? undefined : real.navViewById(id),
        navViews: () => real.navViews().filter((v) => !isWithheld(v.id)),
      }
    })
    try {
      const communityPlaces = await import('./places')
      const engineerRow = (viewId: string) =>
        communityPlaces
          .businessRows(viewId)
          .find((r) => r.minEdition === 'engineer')
      expect(engineerRow('sessions')).toMatchObject({
        path: '/sessions/cockpit',
        views: [
          'sessionsInWork',
          'work',
          'communications',
          'communicationsInbox',
          'communicationsNew',
          'communicationsHandoffs',
          'communicationsAdministration',
          'sandbox',
          'voice',
          'sourceDiff',
          'sessionSchedules',
        ],
      })
      expect(engineerRow('workspaceDashboard')).toMatchObject({
        path: '/inventory',
        views: ['inventory', 'workspace-templates'],
      })
      expect(engineerRow('agent-tools')).toMatchObject({
        path: '/models',
        views: expect.arrayContaining(['models', 'knowledge']),
      })
      expect(engineerRow('permissions')).toMatchObject({
        path: '/claude-policy',
        views: ['claudePolicy', 'routinePolicies'],
      })
      expect(engineerRow('audit')).toMatchObject({
        path: '/access-map',
        views: expect.arrayContaining(['accessMap', 'evals', 'usage']),
      })
      expect(engineerRow('operations')).toMatchObject({
        path: '/health',
        views: expect.arrayContaining(['health', 'eventing']),
      })
    } finally {
      vi.doUnmock('./model')
      vi.resetModules()
    }
  })
})

// ROW 2.1 (enterprise): the sidebar shows 6 to 8 top sections, each a noun the admin
// uses, and an admin reaches each of the jobs below in at most two clicks: the place (one),
// then a page of its row (two). A page under a row's More takes three. Routes never move:
// only the grouping does.
describe('the sidebar groups the places into 6 to 8 sections (area A2, row 2.1)', () => {
  const sections = () => sidebarSections(sidebarPlaces(everything))

  it('draws a headed section for a group and a bare one for each place that has none', () => {
    const drawn = sections().map((s) => [
      s.group,
      s.places.map((p) => t(`places.${p.id}`)),
    ])
    expect(drawn).toEqual([
      [undefined, ['Overview']],
      ['work', ['Sessions', 'Files', 'Tools']],
      [undefined, ['Rules']],
      ['reports', HOLDS_EDITION_FOLDERS ? ['Usage', 'Audit'] : ['Audit']],
      [undefined, ['People']],
      [undefined, ['Security']],
      [undefined, ['Operations']],
    ])
  })

  it('has 6 to 8 top sections with Settings at the foot, and keeps every place in exactly one', () => {
    const top = sections().length + 1
    expect(top).toBeGreaterThanOrEqual(6)
    expect(top).toBeLessThanOrEqual(8)
    expect(sections().flatMap((s) => s.places)).toEqual(
      sidebarPlaces(everything),
    )
  })

  it('names each group in every shipped language, one noun, and no retired group', () => {
    const locales = Object.entries(
      import.meta.glob<{
        groups: Record<string, string>
        places: Record<string, string>
      }>('/src/lib/i18n/locales/*/nav.json', {
        eager: true,
        import: 'default',
      }),
    )
    expect(locales).toHaveLength(11)
    for (const [file, nav] of locales) {
      expect(Object.keys(nav.groups).sort(), file).toEqual(['reports', 'work'])
      expect(Object.values(nav.groups).every(Boolean), file).toBe(true)
      // The group heading above Usage, Audit and Reports never repeats the child Reports label.
      expect(nav.groups.reports, file).not.toBe(nav.places.reports)
    }
    const en = i18n.getFixedT('en')
    expect(en('nav:groups.work')).toBe('Work')
    expect(en('nav:groups.reports')).toBe('Oversight')
  })
})

describe('an admin reaches each job in at most two clicks (area A2, row 2.1)', () => {
  // The jobs the area names (issue rows 2.1-2.6 and the findings they cite), each with the
  // page that does it. Clicks: 1 = the place's own link, 2 = a page in its row, 3 = under More.
  const JOBS: [string, string, PlaceId][] = [
    ['see what needs me now, the license and the people', 'home', 'now'],
    ['add and find people', 'identity', 'people'],
    ['manage groups and departments', 'organization', 'people'],
    ['decide on a request for approval', 'permissions', 'rules'],
    ['write a rule for the AI tools', 'permissions', 'rules'],
    ['see what the AI costs', 'usage', 'usage'],
    ['read the audit trail', 'audit', 'activity'],
    ['see the security posture', 'security', 'security'],
    ['stop agents at once with the kill switch', 'killswitch', 'security'],
    ['see the health of the installation', 'health', 'operations'],
    ['choose the AI tools and models', 'agent-tools', 'tools'],
  ]

  function clicks(viewId: string): number | null {
    const place = sidebarPlaces(everything).find((p) => {
      const lead = FEATURE_VIEWS.find((v) => v.path === p.path)
      return lead?.id === viewId
    })
    if (place || viewId === 'home') return 1
    const owner = placeOfView(FEATURE_VIEWS.find((v) => v.id === viewId)!)
    const page = placePages(owner, everything).find((p) => p.id === viewId)
    return page ? (page.more ? 3 : 2) : null
  }

  it.each(JOBS.filter(([, id]) => isRegistered(id)))(
    'job: %s',
    (_job, id, place) => {
      const view = FEATURE_VIEWS.find((v) => v.id === id)!
      expect(placeOfView(view)).toBe(place)
      const n = clicks(id)
      expect(n).not.toBeNull()
      expect(n!).toBeLessThanOrEqual(2)
    },
  )

  it('reaches the license from Settings in two clicks, the place and its section', () => {
    expect(settingsPlace().path).toBe('/settings')
    expect(
      settingsSearchEntries(i18n.getFixedT('en'), true, everything).some(
        (e) => e.id === 'edition',
      ),
    ).toBe(true)
  })
})
