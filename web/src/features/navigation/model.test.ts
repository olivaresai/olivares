// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// THE ROUTE MAP PIN AND THE MODEL'S CONTRACT (N1).
//
// The table below pins one placement per route so the registry cannot drift
// from it silently: moving a view to another area, renaming a section or forgetting a new
// entry's place turns this file red with the id in the message. Structural facts the shell
// relies on — every leaf placed, every area non-empty, one detail per parent, the utility's
// place — and the navigation behaviours (union visibility,
// ranking, the fold) are pinned beside it.
import i18n from 'i18next'
import { describe, expect, it } from 'vitest'
import { LANGUAGE_CODES } from '@/lib/i18n'
import { FEATURE_EXTENSIONS } from '@/features/extensions'
import {
  FEATURE_VIEWS,
  NAV_AREAS,
  YIELDED_VIEW_IDS,
  viewsByArea,
  type AreaId,
} from '@/features/registry'
import {
  navViews,
  SETTINGS_UTILITY,
  activeAreaId,
  authorizedEntries,
  authorizedSections,
  fold,
  isAreaVisible,
  permissionGate,
  rankNavMatches,
  resolveLocation,
  visibleAreas,
} from './model'
import { buildNavSearchIndex } from './places'
import { HOLDS_EDITION_FOLDERS, isRegistered } from '@/test/edition-tree'
import { OVERLAY_VIEW_IDS } from '@/test/edition-folders'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

/** The ids of a list this console registers, in the list's order. */
const held = (ids: readonly string[]) => ids.filter((id) => isRegistered(id))

/** Ratified route placements, as `id: [area, section]` (`root` for `/`). */
const RATIFIED: Record<string, [AreaId, string] | 'root'> = {
  home: 'root',
  storedBudgets: ['observation', 'cost-adoption'],
  usage: ['observation', 'cost-adoption'],
  operations: ['observation', 'operations'],
  workspaceDashboard: ['infrastructure', 'estate'],
  inventory: ['infrastructure', 'estate'],
  estate: ['infrastructure', 'estate'],
  sessions: ['ai', 'sessions'],
  agentops: ['ai', 'sessions'],
  providers: ['ai', 'environments'],
  providerProfiles: ['ai', 'environments'],
  providerBindings: ['ai', 'environments'],
  providerAccounts: ['ai', 'environments'],
  'agent-tools': ['ai', 'environments'],
  'workspace-templates': ['ai', 'environments'],
  models: ['ai', 'models'],
  modelOps: ['ai', 'models'],
  voice: ['ai', 'execution'],
  sandbox: ['ai', 'execution'],
  platforms: ['ai', 'provider-reference'],
  rateLimits: ['ai', 'provider-reference'],
  capabilities: ['data-context', 'capabilities'],
  catalog: ['data-context', 'capabilities'],
  knowledge: ['data-context', 'knowledge'],
  agentArtifacts: ['data-context', 'knowledge'],
  work: ['work-communications', 'work'],
  // The cockpit: a page of the Sessions place beside work items and channels, not a second
  // entry of the Sessions section.
  sessionsInWork: ['work-communications', 'work'],
  // Recurring session schedules: a page of the Sessions place, under More.
  sessionSchedules: ['work-communications', 'work'],
  protocolBindings: ['work-communications', 'work'],
  communications: ['work-communications', 'work'],
  communicationsInbox: ['work-communications', 'work'],
  communicationsNew: ['work-communications', 'work'],
  communicationsAdministration: ['work-communications', 'work'],
  communicationsHandoffs: ['work-communications', 'work'],
  eventing: ['automation', 'events'],
  alerting: ['automation', 'events'],
  accessMap: ['security-identity', 'access'],
  permissions: ['security-identity', 'access'],
  identity: ['security-identity', 'access'],
  identities: ['security-identity', 'access'],
  agentRisk: ['security-identity', 'access'],
  // A person's own vault: a page of Settings > You, under the Settings utility's section.
  vault: ['system', 'preferences'],
  claudePolicy: ['security-identity', 'policy'],
  routinePolicies: ['security-identity', 'policy'],
  inferenceProxy: ['security-identity', 'policy'],
  security: ['security-identity', 'defense'],
  // The Community posture page: it answers /security where the tree withholds the Engineer
  // security folder, and yields that address to the Engineer page where the tree holds it.
  securityPosture: ['security-identity', 'defense'],
  killswitch: ['security-identity', 'defense'],
  agentcoreExport: ['security-identity', 'policy'],
  gitPublication: ['deployment', 'deployments'],
  health: ['observation', 'operations'],
  observability: ['observation', 'operations'],
  dashboards: ['observation', 'operations'],
  adoption: ['observation', 'cost-adoption'],
  audit: ['observation', 'audit-recordings'],
  evals: ['observation', 'audit-recordings'],
  retention: ['observation', 'audit-recordings'],
  attestation: ['observation', 'audit-recordings'],
  // What one identity can reach: a page of Audit, an administrator place.
  reach: ['observation', 'audit-recordings'],
  console: ['system', 'administration'],
  sourceDiff: ['system', 'administration'],
  onboarding: ['system', 'maintenance'],
  backups: ['system', 'maintenance'],
  updates: ['system', 'maintenance'],
  logs: ['system', 'maintenance'],
  apiPlayground: ['system', 'development'],
}

/** Pages only a Business build serves (business-views.tsx); Community registers none of them. */
const BUSINESS_ONLY_PLACEMENTS: Record<string, [string, string]> = {
  recordings: ['observation', 'audit-recordings'],
  compliance: ['observation', 'audit-recordings'],
  'session-viewer': ['observation', 'audit-recordings'],
}
const businessBuild = FEATURE_EXTENSIONS.length > 0

const t = i18n.getFixedT(null, 'nav') as never
/** The two extreme permission sets, as view gates. They go through `permissionGate` on
 *  purpose: the rule under test is that a view with NO permission is open to every
 *  signed-in principal, and a bare `() => false` would deny those too — measuring the
 *  gate instead of the area algebra. */
const allow = permissionGate(() => true)
const deny = permissionGate(() => false)

describe('route map — every route has its designated placement', () => {
  it('keeps every Community placement exact while extensions add views', () => {
    const actual: Record<string, [string, string] | 'root'> = {}
    const extensionIds = new Set(FEATURE_EXTENSIONS.map((view) => view.id))
    for (const v of FEATURE_VIEWS) {
      // Extensions may add views; they cannot move or replace a Community pin.
      if (extensionIds.has(v.id)) continue
      actual[v.id] =
        v.navigation.kind === 'root'
          ? 'root'
          : [v.navigation.areaId, v.navigation.sectionId]
    }
    // A console without the edition folders registers their views nowhere, and every other
    // placement exactly (registry.route-conservation.test.ts holds which routes it mounts).
    // A Community view that yields its address to a placed view this tree holds
    // (YIELDED_VIEW_IDS) is registered only where the tree withholds that view.
    expect(actual).toEqual(
      Object.fromEntries(
        Object.entries(RATIFIED).filter(
          ([id]) =>
            isRegistered(id) ||
            (HOLDS_EDITION_FOLDERS &&
              !YIELDED_VIEW_IDS.includes(id) &&
              !OVERLAY_VIEW_IDS.includes(id)),
        ),
      ),
    )
    if (businessBuild) {
      for (const [id, [areaId, sectionId]] of Object.entries(
        BUSINESS_ONLY_PLACEMENTS,
      )) {
        expect(
          FEATURE_VIEWS.find((view) => view.id === id),
          id,
        ).toMatchObject({
          navigation: { areaId, sectionId },
        })
      }
    }
  })

  it('names only sections the area declares, in a declared area', () => {
    const bad = FEATURE_VIEWS.filter((v) => {
      const nav = v.navigation
      if (nav.kind === 'root') return false
      const area = NAV_AREAS.find((a) => a.id === nav.areaId)
      return !area || !area.sections.includes(nav.sectionId)
    }).map((v) => v.id)
    expect(bad).toEqual([])
  })

  // The whole map holds a page in every section only with the edition folders: several
  // sections (Models, Work, Automation) hold pages of higher editions alone.
  it.runIf(HOLDS_EDITION_FOLDERS)(
    'gives every area at least one listed leaf, and every declared section a member (Preferences holds the utility)',
    () => {
      for (const area of NAV_AREAS) {
        const sections = viewsByArea(area.id)
        expect(sections.length, area.id).toBeGreaterThan(0)
        const used = new Set(sections.map((s) => s.sectionId))
        for (const s of area.sections) {
          if (
            area.id === SETTINGS_UTILITY.areaId &&
            s === SETTINGS_UTILITY.sectionId
          )
            continue
          if (
            area.id === 'automation' &&
            s === 'workflows' &&
            !FEATURE_VIEWS.some((v) => v.id === 'orchestration')
          )
            continue
          expect(used.has(s), `${area.id}/${s} has no view`).toBe(true)
        }
      }
    },
  )

  it('keeps the recording viewer a detail of Recordings, hidden from every list', () => {
    const viewer = FEATURE_VIEWS.find((v) => v.id === 'session-viewer')
    // Recordings and its viewer are Business pages: Community registers neither.
    if (!viewer) {
      expect(businessBuild).toBe(false)
      expect(
        buildNavSearchIndex(t).some((e) => e.id === 'session-viewer'),
      ).toBe(false)
      return
    }
    expect(viewer.hideInNav).toBe(true)
    expect(viewer.navigation).toEqual({
      kind: 'detail',
      areaId: 'observation',
      sectionId: 'audit-recordings',
      parentViewId: 'recordings',
    })
    const listed = viewsByArea('observation').flatMap((s) =>
      s.views.map((v) => v.id),
    )
    expect(listed.includes('recordings')).toBe(businessBuild)
    expect(listed).not.toContain('session-viewer')
    expect(buildNavSearchIndex(t).some((e) => e.id === 'session-viewer')).toBe(
      false,
    )
  })

  it('mounts exactly nine areas with unique paths under /areas/', () => {
    expect(NAV_AREAS).toHaveLength(9)
    const paths = NAV_AREAS.map((a) => a.path)
    expect(new Set(paths).size).toBe(9)
    for (const p of paths) expect(p).toMatch(/^\/areas\/[a-z-]+$/)
    expect(NAV_AREAS.map((a) => a.id)).toEqual([
      'infrastructure',
      'ai',
      'data-context',
      'work-communications',
      'automation',
      'security-identity',
      'deployment',
      'observation',
      'system',
    ])
  })
})

describe('directory descriptions (regression)', () => {
  // Every listed view has a description in EVERY published language; for the seven the
  // review found empty, the translation must also differ from the English sentence. That
  // is a presence-and-difference check — it does not certify the translation's quality.
  // The labels the console loads: nav.json and the edition folders' own (lib/i18n).
  const nav = (lng: string) => ({
    descriptions: i18n.getResource(lng, 'nav', 'descriptions') as Record<
      string,
      string
    >,
  })
  // Those of a view this tree registers: the export withholds the edition folders' labels.
  const SEVEN = [
    'routinePolicies',
    'agentcoreExport',
    'workspace-templates',
    'eventing',
    'team-costs',
    'backups',
    'logs',
  ].filter((id) => FEATURE_VIEWS.some((v) => v.id === id))

  it('describes every listed view in every language', () => {
    for (const lng of LANGUAGE_CODES) {
      const missing = FEATURE_VIEWS.filter(
        (v) =>
          !v.hideInNav &&
          !(i18n.getResource(lng, 'nav', `descriptions.${v.id}`) ?? '').trim(),
      ).map((v) => v.id)
      expect(missing, lng).toEqual([])
    }
  })

  it('translates the seven completed descriptions rather than copying the English sentence', () => {
    const en = nav('en').descriptions
    for (const id of SEVEN) expect(en[id].length, id).toBeGreaterThan(40)
    for (const lng of LANGUAGE_CODES) {
      if (lng === 'en') continue
      const d = nav(lng).descriptions
      for (const id of SEVEN) {
        expect((d[id] ?? '').trim().length, `${lng}:${id}`).toBeGreaterThan(20)
        expect(d[id], `${lng}:${id}`).not.toBe(en[id])
      }
    }
  })
})

describe('resolveLocation', () => {
  it('resolves every kind of location', () => {
    expect(resolveLocation('/now').kind).toBe('home')
    expect(resolveLocation('/areas/ai')).toMatchObject({
      kind: 'area',
      area: { id: 'ai' },
    })
    expect(resolveLocation('/agentops')).toMatchObject({
      kind: 'view',
      view: { id: 'agentops' },
      area: { id: 'ai' },
      parent: null,
    })
    expect(resolveLocation('/session-viewer/sess-a11y')).toMatchObject(
      businessBuild
        ? {
            kind: 'view',
            view: { id: 'session-viewer' },
            parent: { id: 'recordings' },
          }
        : { kind: 'unknown' },
    )
    expect(resolveLocation('/settings').kind).toBe('settings')
    expect(resolveLocation('/areas/nope').kind).toBe('unknown')
    expect(resolveLocation('/areas/ai/extra').kind).toBe('unknown')
    expect(resolveLocation('/does-not-exist').kind).toBe('unknown')
  })

  it('prefers the longest registry prefix (no shorter-path shadowing)', () => {
    const viewAt = (path: string) => {
      const loc = resolveLocation(path)
      return loc.kind === 'view' ? loc.view.id : null
    }
    expect(viewAt('/model-operations')).toBe(
      isRegistered('modelOps') ? 'modelOps' : null,
    )
    expect(viewAt('/models')).toBe(isRegistered('models') ? 'models' : null)
    expect(viewAt('/audit/some/detail')).toBe('audit')
  })

  it('derives the active area from the url, Settings included', () => {
    expect(activeAreaId(resolveLocation('/agentops'))).toBe('ai')
    expect(activeAreaId(resolveLocation('/areas/system'))).toBe('system')
    expect(activeAreaId(resolveLocation('/settings'))).toBe('system')
    expect(activeAreaId(resolveLocation('/'))).toBeNull()
  })
})

describe('visibility is the union of authorized leaves', () => {
  it('shows an area iff one of its leaves is authorized, with no parent permission', () => {
    // Data & context, Work & communications and Automation hold pages of higher editions
    // alone (knowledge, work, communications, orchestration).
    expect(visibleAreas(allow).map((a) => a.id)).toEqual(
      HOLDS_EDITION_FOLDERS
        ? NAV_AREAS.map((a) => a.id)
        : [
            'infrastructure',
            'ai',
            'security-identity',
            'deployment',
            'observation',
            'system',
          ],
    )
    // Every leaf but Vault asks for a permission, so an empty set opens only Vault's area:
    // every person with a role keeps a personal vault, and the engine admits each to their
    // own items and to the shared vaults they hold.
    expect(visibleAreas(deny).map((a) => a.id)).toEqual(['system'])
    // A principal holding ONLY the binding read: the AI area appears, with that one door.
    // The permission-only adapter: these cases are about the AREA algebra, not about
    // where a view's answer comes from. Production builds its gate in
    // features/navigation/authorization.ts.
    const bindingOnly = permissionGate(
      (p: string) => p === 'sessions:profile-binding:read',
    )
    // AI through that one door, and nothing else but Vault's area, which every person opens.
    expect(visibleAreas(bindingOnly).map((a) => a.id)).toEqual(['ai', 'system'])
    expect(authorizedSections('ai', bindingOnly)).toEqual([
      {
        sectionId: 'environments',
        views: [expect.objectContaining({ id: 'providerBindings' })],
      },
    ])
    // The sibling door needs its OWN permission; the union never lends it.
    expect(
      authorizedSections('ai', bindingOnly)
        .flatMap((s) => s.views)
        .some((v) => v.id === 'providerProfiles'),
    ).toBe(false)
  })

  //: Provider profiles, Source bindings and Provider accounts fold into AI tools, whose
  // tool menu opens their room. Each page stays a door under its own permission for a
  // principal who cannot open AI tools, and its address keeps working.
  //: the API key, account, profile and binding pages are doors into Tools, which
  // opens on the account read tier. A door is listed only to a principal who cannot open
  // Tools, under the tier it keeps.
  it('folds the API key, profile, binding and account pages into Tools', () => {
    const folded = ['providerProfiles', 'providerBindings', 'providerAccounts']
    const leaves = (gate: typeof allow) =>
      authorizedSections('ai', gate).flatMap((s) => s.views.map((v) => v.id))
    expect(leaves(allow)).toContain('agent-tools')
    for (const id of folded) expect(leaves(allow)).not.toContain(id)
    for (const [permission, id] of [
      ['sessions:provider:read', 'providers'],
      ['sessions:profile:write', 'providerProfiles'],
      ['sessions:profile-binding:read', 'providerBindings'],
      ['sessions:account:read', 'agent-tools'],
    ])
      expect(leaves(permissionGate((p: string) => p === permission))).toEqual([
        id,
      ])
    for (const id of folded)
      expect(
        resolveLocation(FEATURE_VIEWS.find((v) => v.id === id)!.path),
      ).toMatchObject({ kind: 'view', view: { id, doorTo: 'agent-tools' } })
  })

  // 26.10.1 review: Sessions, Observe sessions and Operate sessions were three
  // entries for one screen. /agentops is a second door into it, under its own
  // permission: navigation lists it only to a principal who cannot open /sessions.
  it('lists one Sessions entry, and the operate door only when Sessions cannot be opened', () => {
    const leaves = (gate: typeof allow) =>
      authorizedSections('ai', gate).flatMap((s) => s.views.map((v) => v.id))
    const listed = (gate: typeof allow) =>
      authorizedEntries(buildNavSearchIndex(t), gate)
        .filter((e) => e.kind === 'view')
        .map((e) => e.id)
    expect(leaves(allow)).toContain('sessions')
    expect(leaves(allow)).not.toContain('agentops')
    expect(listed(allow)).toContain('sessions')
    expect(listed(allow)).not.toContain('agentops')
    const runsOnly = permissionGate((p: string) => p === 'sessions:run:read')
    expect(leaves(runsOnly)).toEqual(['agentops'])
    expect(listed(runsOnly)).toContain('agentops')
    expect(listed(runsOnly)).not.toContain('sessions')
    // Each door reads as what it is: Sessions observes, Operate sessions is the other door.
    const label = i18n.getFixedT(null, 'nav')
    expect(label('items.sessions')).toBe('Sessions')
    expect(label('items.agentops')).toBe('Operate sessions')
    // The former names still find it.
    const found = (q: string) =>
      rankNavMatches(authorizedEntries(buildNavSearchIndex(t), allow), q).map(
        (e) => e.id,
      )
    expect(found('operate sessions')[0]).toBe('sessions')
    expect(found('observe sessions')[0]).toBe('sessions')
    expect(found('agentops')[0]).toBe('sessions')
  })

  it("opens the organization's /dashboards rollup on the administrator's gate, never on the tenant read", () => {
    // A member reads only their own work, and an editor keeps the tenant read for its own
    // pages: the rollup of the organization's reads is the administrator's.
    expect(isAreaVisible('observation', deny)).toBe(false)
    const tenantOnly = permissionGate((p: string) => p === 'tenant:read')
    expect(isAreaVisible('observation', tenantOnly)).toBe(false)
    const adminOnly = permissionGate((p: string) => p === 'tenant:admin')
    expect(
      authorizedSections('observation', adminOnly).flatMap((s) =>
        s.views.map((v) => v.id),
      ),
    ).toEqual(held(['dashboards']))
  })
})

describe('search ranking — one index for the sidebar and the palette', () => {
  const index = buildNavSearchIndex(t)
  const ids = (q: string) => rankNavMatches(index, q).map((e) => e.id)

  it('indexes every listed view and the Settings utility, in registry order, and no retired area', () => {
    expect(index.map((e) => e.kind)).not.toContain('area')
    // Each page that stands in for a view (navViews: the posture page for the Engineer
    // security page) is indexed beside it; the palette offers one of the two (isListed).
    const listed = navViews().filter((v) => !v.hideInNav).length
    expect(index.filter((e) => e.kind === 'view')).toHaveLength(listed)
    expect(index.filter((e) => e.kind === 'settings')).toHaveLength(1)
    expect(index.map((e) => e.order)).toEqual(index.map((_, i) => i))
    expect(rankNavMatches(index, '   ')).toEqual(index)
  })

  it('finds "sessions" and "sesion" (folded) with both session doors first, and "/agentops" by path', () => {
    const hits = ids('sessions')
    expect(hits.slice(0, 2)).toEqual(['sessions', 'agentops'])
    expect(hits).toContain('providerProfiles')
    expect(ids('/agentops')[0]).toBe('agentops')
    // Spanish, with and without the accent, folds to the same needle.
    // language-data-begin: accented sample the diacritic folding is tested with
    expect(fold('Sesión')).toBe(fold('sesion'))
    // language-data-end
  })

  it('finds the sessions doors by their former name "Claude Code" without eclipsing governance and adoption', () => {
    const hits = ids('claude code')
    expect(hits).toContain('agentops')
    expect(hits).toEqual(
      expect.arrayContaining(held(['claudePolicy', 'adoption'])),
    )
    // Label hits rank above the former-name hit: governance and adoption carry the words.
    if (isRegistered('claudePolicy'))
      expect(hits.indexOf('claudePolicy')).toBeLessThan(
        hits.indexOf('agentops'),
      )
  })

  it('finds Administration by its search alias "Admin console", and no alias says control', () => {
    expect(ids('admin console')[0]).toBe('console')
    expect(ids('control console')).toEqual([])
  })

  it('finds profiles and identity surfaces by label, English fallback and noun', () => {
    expect(ids('profiles')[0]).toBe('providerProfiles')
    expect(ids('identity')[0]).toBe('identity')
    // The NOUN "identities" reaches every surface that manages identities, the
    // administration console among them, exactly as the sidebar filter always did.
    expect(ids('identities')).toEqual(
      expect.arrayContaining(
        held(['identity', 'permissions', 'accessMap', 'console']),
      ),
    )
  })

  it('ranks an exact label above a prefix, a prefix above a word, and a description last', () => {
    // "models" is the exact label of /models; "Model Operations" is a word-prefix hit;
    // several descriptions mention models.
    const hits = ids('models')
    if (!isRegistered('models')) return
    expect(hits[0]).toBe('models')
    expect(hits).toContain('modelOps')
    if (FEATURE_EXTENSIONS.some((view) => view.id === 'finops')) {
      // The Business description-only hit follows every label hit.
      expect(hits).toContain('finops')
      expect(hits.indexOf('modelOps')).toBeLessThan(hits.indexOf('finops'))
    } else {
      expect(hits).not.toContain('finops')
    }
  })

  it('finds pages by their place and by a retired area name, which is no destination', () => {
    const security = rankNavMatches(index, 'security')
    // The Security place opens on Posture: the Engineer page (features/security) where the
    // tree holds it, the Community posture page that answers /security where it does not.
    expect(security[0]).toMatchObject({
      kind: 'view',
      id: isRegistered('security') ? 'security' : 'securityPosture',
    })
    // "Oversight" held cost, audit and evidence: its pages are found, the area is not offered.
    const oversight = ids('oversight')
    expect(oversight).toEqual(
      expect.arrayContaining(
        held(['audit', 'usage', 'storedBudgets', 'adoption']),
      ),
    )
    if (isRegistered('usage')) expect(ids('usage & cost')[0]).toBe('usage')
  })

  it('keeps the tie-break stable: equal scores stay in registry order', () => {
    const a = ids('sessions')
    const b = ids('sessions')
    expect(a).toEqual(b)
    const observe = index.find((e) => e.id === 'sessions')!
    const operate = index.find((e) => e.id === 'agentops')!
    expect(observe.order).toBeLessThan(operate.order)
  })

  it('folds Latin accents and leaves Russian and Japanese letters untouched', () => {
    expect(fold('Prüfung')).toBe('prufung')
    expect(fold('Задачи')).toBe('задачи')
    expect(fold('が')).toBe('が')
  })

  it('shows the place beside every page, the word of the sidebar', () => {
    const agentops = index.find((e) => e.id === 'agentops')!
    expect(agentops.context).toBe('Sessions')
    for (const id of held(['usage', 'storedBudgets']))
      expect(index.find((e) => e.id === id)!.context, id).toBe('Usage')
    expect(index.find((e) => e.id === 'permissions')!.context).toBe('Rules')
    // No page says a retired area name beside it.
    expect(
      index.filter((e) => /Oversight|Security & identity/.test(e.context)),
    ).toEqual([])
    const settings = index.find((e) => e.kind === 'settings')!
    expect(settings.context).toBe('')
  })
})
