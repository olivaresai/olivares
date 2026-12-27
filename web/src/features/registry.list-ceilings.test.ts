// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Run the list-limit checks for every feature that owns an API client. A newly added
// client enters the test automatically. The source scan checks the query the client
// constructs. Server-side iteration over the returned pages has separate coverage.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { join, relative, resolve } from 'node:path'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { FEATURE_EXTENSIONS } from '@/features/extensions'

import {
  floorFor,
  HOLDS_EDITION_FOLDERS,
  OVERLAY_VIEW_IDS,
} from '@/test/edition-folders'
import { walk } from '@/test/empty-state-census'
import {
  countOf,
  listMethodNames,
  literalLabels,
  mismatchesByFile,
  noticesByQuery,
  readWeb,
  routesWithoutLimit,
  sendsLimit,
} from '@/test/list-ceiling-ratchet'

const FEATURE_ROOT = resolve(__dirname)
const breakGlassClient = join(FEATURE_ROOT, 'governance', 'break-glass-api.ts')

/** Discover the features that own their API client in this checkout. */
function featuresWithApi(): string[] {
  const out: string[] = []
  for (const name of readdirSync(FEATURE_ROOT)) {
    const dir = join(FEATURE_ROOT, name)
    if (!existsSync(dir) || !statSync(dir).isDirectory()) continue
    if (existsSync(join(dir, 'api.ts'))) out.push(name)
  }
  return out.sort()
}

/**
 * The source of a feature's routes: its `api.ts`, or the lib/api module that it
 * re-exports (agentops → lib/api/sessions/api.ts). The routes remain counted.
 */
function apiSource(f: string): string {
  const src = readFileSync(join(FEATURE_ROOT, f, 'api.ts'), 'utf8')
  const sources = [src]
  if (f === 'governance' && existsSync(breakGlassClient))
    sources.push(readFileSync(breakGlassClient, 'utf8'))
  const reExports = /^export (\*|\{[^}]*\}) from '@\/lib\/api\/([\w/-]+)'$/gm
  for (const [, names, module] of src.matchAll(reExports)) {
    if (names === '*' || /\b\w+Api\b/.test(names)) {
      sources.push(
        readFileSync(
          join(FEATURE_ROOT, '..', 'lib', 'api', `${module}.ts`),
          'utf8',
        ),
      )
    }
  }
  return sources.join('\n')
}

/**
 * Routes without an explicit limit. Documented exceptions identify the handler that
 * drains the store or returns a fixed result. Dated entries still need that classification.
 * The test below rejects stale entries so a future regression cannot reuse an exemption.
 */
const KNOWN_UNCAPPED_ROUTES: Record<string, Record<string, string>> = {
  'agent-artifacts': {
    aibomSeals: 'Pagination unclassified on 2026-08-28',
    artifacts: 'Pagination unclassified on 2026-08-28',
  },
  agentops: {
    listRuns: 'Pagination unclassified on 2026-08-28',
    listWorkspaces: 'Pagination unclassified on 2026-08-28',
    runEvents: 'Pagination unclassified on 2026-08-28',
  },
  alerting: {
    listDeliveries: 'Pagination unclassified on 2026-08-28',
    listOutbox: 'Pagination unclassified on 2026-08-28',
    listRoutes: 'Pagination unclassified on 2026-08-28',
  },
  capabilities: {
    listRevisions: 'Pagination unclassified on 2026-08-28',
  },
  cockpit: {
    read: 'Pagination unclassified on 2026-11-28 (typed from the contract, seen once the ratchet read the contract)',
  },
  'claude-policy': {
    pdpVersions: 'Pagination unclassified on 2026-08-28',
    threadEvents: 'Pagination unclassified on 2026-08-28',
  },
  compliance: {
    aimsPacks: 'Pagination unclassified on 2026-08-28',
    ccmDrift: 'Pagination unclassified on 2026-08-28',
    ccmSnapshots: 'Pagination unclassified on 2026-08-28',
    doraIncidents: 'Pagination unclassified on 2026-08-28',
    doraRegisters: 'Pagination unclassified on 2026-08-28',
    erasureEvents: 'Pagination unclassified on 2026-08-28',
    erasures: 'Pagination unclassified on 2026-08-28',
    fedrampPacks: 'Pagination unclassified on 2026-08-28',
    holdEvents: 'Pagination unclassified on 2026-08-28',
    holds: 'Pagination unclassified on 2026-08-28',
    nis2Incidents: 'Pagination unclassified on 2026-08-28',
    oscalProfiles: 'Pagination unclassified on 2026-08-28',
    residency: 'Pagination unclassified on 2026-08-28',
    retentionPolicies: 'Pagination unclassified on 2026-08-28',
    retentionRuns: 'Pagination unclassified on 2026-08-28',
    risk: 'Pagination unclassified on 2026-08-28',
    sectorPacks: 'Pagination unclassified on 2026-08-28',
    usLawPacks: 'Pagination unclassified on 2026-08-28',
  },
  deploy: {
    listRevisions: 'Pagination unclassified on 2026-08-28',
  },
  evals: {
    runResults: 'Pagination unclassified on 2026-08-28',
    scorecards: 'Pagination unclassified on 2026-08-28',
    suiteCases: 'Pagination unclassified on 2026-08-28',
  },
  estate: {
    scope:
      'scope is a function parameter, not a list method; readEstateFamily sends limit=25 on paginated reads and bounds each projection to 25 (estate/api.ts and api.test.ts)',
  },
  eventing: {
    deadLetters: 'Pagination unclassified on 2026-08-28',
    deliveries: 'Pagination unclassified on 2026-08-28',
    subscriptions: 'Pagination unclassified on 2026-08-28',
  },
  governance: {
    listAgentRiskProfiles: 'Pagination unclassified on 2026-08-28',
    listApprovals: 'Pagination unclassified on 2026-08-28',
    listBindings: 'Pagination unclassified on 2026-08-28',
    ...(existsSync(breakGlassClient)
      ? {
          listBreakGlass: 'Pagination unclassified on 2026-08-28',
          listBreakGlassUses: 'Pagination unclassified on 2026-08-28',
        }
      : {}),
    listDecisions: 'Pagination unclassified on 2026-08-28',
    listGroupMembers: 'Pagination unclassified on 2026-08-28',
    listPolicies: 'Pagination unclassified on 2026-08-28',
  },
  'session-secret-grants': {
    listSessionSecrets:
      'does not page: the engine answers every secret the caller may see in one answer and reads no limit',
  },
  health: {
    checks: 'Pagination unclassified on 2026-08-28',
    events: 'Pagination unclassified on 2026-08-28',
    incidents: 'Pagination unclassified on 2026-08-28',
    status: 'Pagination unclassified on 2026-08-28',
  },
  identity: {
    audit: 'Pagination unclassified on 2026-08-28',
    authSessions:
      'Pagination unclassified on 2026-11-28 (typed from the contract, seen once the ratchet read the contract)',
    groups: 'Pagination unclassified on 2026-08-28',
    identities: 'Pagination unclassified on 2026-08-28',
  },
  inventory: {
    collections:
      'modules/inventory/coverage_read.go: handleCollections selects one opened registration by source_id, source_revision and environment_ref (Limit 1), reads no limit or cursor and answers a single-item collection coverage envelope',
    entities: 'Pagination unclassified on 2026-08-28',
  },
  killswitch: {
    list: 'Pagination unclassified on 2026-11-28 (typed from the contract, seen once the ratchet read the contract)',
  },
  knowledge: {
    listRevisions: 'Pagination unclassified on 2026-08-28',
  },
  models: {
    aibomSeals: 'Pagination unclassified on 2026-08-28',
    datasets: 'Pagination unclassified on 2026-08-28',
    deployments: 'Pagination unclassified on 2026-08-28',
    finetuneJobs: 'Pagination unclassified on 2026-08-28',
    gpaiPostures: 'Pagination unclassified on 2026-08-28',
    modelAccess: 'Pagination unclassified on 2026-08-28',
    modelAdmissions: 'Pagination unclassified on 2026-08-28',
    modelVersions: 'Pagination unclassified on 2026-08-28',
    ownedModels: 'Pagination unclassified on 2026-08-28',
    routingPolicies: 'Pagination unclassified on 2026-08-28',
  },
  observability: {
    traces: 'Pagination unclassified on 2026-08-28',
  },
  // Identity & Scale assembles this API; keep its original ratchet there.
  ...(existsSync(join(FEATURE_ROOT, 'orchestration/api.ts'))
    ? {
        orchestration: {
          decisions: 'Pagination unclassified on 2026-08-28',
          flows: 'Pagination unclassified on 2026-08-28',
          scheduleDecisions: 'Pagination unclassified on 2026-08-28',
          schedules: 'Pagination unclassified on 2026-08-28',
          timeline: 'Pagination unclassified on 2026-08-28',
        },
      }
    : {}),
  providers: {
    presets:
      'modules/sessions/provider_record_api.go: handleListProviderPresets ignores the request, answers the whole fixed Presets table of connectors/modelprovider/presets.go in one response and never sets has_more',
  },
  ...(existsSync(join(FEATURE_ROOT, 'recordings/api.ts'))
    ? {
        recordings: {
          listSessions: 'Pagination unclassified on 2026-08-28',
        },
      }
    : {}),
  redteam: {
    results: 'Pagination unclassified on 2026-08-28',
  },
  ...(existsSync(join(FEATURE_ROOT, 'residency/api.ts'))
    ? {
        residency: {
          listOrgs: 'Pagination unclassified on 2026-08-28',
        },
      }
    : {}),
  sandbox: {
    outputs: 'Pagination unclassified on 2026-08-28',
  },
  security: {
    caseLinks: 'Pagination unclassified on 2026-08-28',
    cases: 'Pagination unclassified on 2026-08-28',
    findings: 'Pagination unclassified on 2026-08-28',
  },
  sessions: {
    live: 'Pagination unclassified on 2026-11-28 (typed from the contract, seen once the ratchet read the contract)',
  },
  skills: {
    builtins:
      'modules/skills/builtin.go: listBuiltins answers every pack of the embedded builtin/PIN.json in one response, reads no limit or cursor and never sets has_more; builtin_test.go TestBuiltinCatalogIgnoresLimitAndNeverTruncates proves limit=1 still returns every pinned pack',
    detected:
      'modules/skills/detected.go: listDetected returns the native scan in one response, reads no limit or cursor and never sets has_more; modules/sessions/detected_skills.go DetectSkills shares the skills.MaxFiles entry budget across homes and profiles; session_skills_test.go TestDetectedSkillsBoundScanAndSkipBadEntries proves the scan ceiling',
  },
  ...(existsSync(join(FEATURE_ROOT, 'tenants/api.ts'))
    ? {
        tenants: {
          list: 'Pagination unclassified on 2026-08-28',
        },
      }
    : {}),
  voice: {
    allDecisions: 'Pagination unclassified on 2026-08-28',
    decisions: 'Pagination unclassified on 2026-08-28',
    policies: 'Pagination unclassified on 2026-08-28',
    providers:
      'modules/voice/conversation.go: handleListProviders ignores the request, answers every option the voice settings give (cmd/olivares/voicedispatch.go Options) in one response and never sets has_more',
    sessions: 'Pagination unclassified on 2026-08-28',
  },
  work: {
    list: 'modules/sessions/work_attachments.go: listWorkAttachments drains every storage page of the item (Limit 500 until has_more is false, refusing a cursor that does not advance) and answers them in one response',
  },
}

/** Lists that left a feature's api.ts for a file the Community export withholds: the same
 * ratchet and the same declared debt, read where the tree holds the file. */
const MOVED_UNCAPPED_ROUTES: Record<string, Record<string, string>> = {
  'claude-policy/managed-api.ts': {
    listVersions:
      'modules/governance/revision.go: revisionHistory drains every storage page of the surface via listAll (helpers.go) and answers the complete history in one response, without the documents',
  },
  'console/roles-filters-api.ts': {
    listInheritanceFilters:
      'modules/governance/inheritance_filter.go: handleListInheritanceFilters drains every storage page via listAll (helpers.go); inheritance_filter_list_test.go proves 1001 sorted rows, no client pagination and tenant isolation',
  },
  'governance/routine-api.ts': {
    listRoutinePolicies: 'Pagination unclassified on 2026-08-28',
  },
  'identity/nhi-api.ts': {
    nhiLifecycle: 'Pagination unclassified on 2026-08-28',
  },
  'identity/posture-api.ts': {
    externalKeys: 'Pagination unclassified on 2026-08-28',
    workspaceResidency: 'Pagination unclassified on 2026-08-28',
  },
}

/** Paid features (docs/editions.md): Community does not carry their source, so their exemptions
 * are checked only where the feature exists. */
const PAID_OVERLAY_FEATURES = new Set(['deploy', 'session-secret-grants'])

describe('every feature API client supplies its list limits', () => {
  it('discovers the API clients in this checkout', () => {
    const features = featuresWithApi()
    // A missing tree must fail even when enumeration returns an empty list. The Community
    // export withholds the edition folders and the features placed above Community with them:
    // it held 19 on main 4b85d876 (2026-11-28), so its floor is below that.
    expect(features.length).toBeGreaterThanOrEqual(floorFor(40, 15))
    // Cost is Business's (features/finops): only a tree that holds the folder lists it.
    if (HOLDS_EDITION_FOLDERS) expect(features).toContain('finops')
  })

  it('requires a limit on every list route without a documented exception', () => {
    const violations: string[] = []
    for (const f of featuresWithApi()) {
      const src = apiSource(f)
      const { uncapped } = routesWithoutLimit(
        src,
        KNOWN_UNCAPPED_ROUTES[f] ?? {},
      )
      for (const route of uncapped) violations.push(`${f}.${route}`)
    }
    for (const [file, known] of Object.entries(MOVED_UNCAPPED_ROUTES)) {
      const path = join(FEATURE_ROOT, file)
      if (!existsSync(path)) continue
      const { uncapped } = routesWithoutLimit(readFileSync(path, 'utf8'), known)
      for (const route of uncapped) violations.push(`${file}.${route}`)
    }
    expect(
      violations,
      `List routes that need a limit or a documented exception:\n  ${violations.join('\n  ')}`,
    ).toEqual([])
  })

  it('recognizes real limits and rejects missing, undefined and zero limits', () => {
    // Exercise the detector independently of the registered clients.
    const cappedCall =
      'http.get<ListResponse<X>>(`${BASE}/x`, { query: { limit: 1000 } })'
    const uncappedCall =
      'http.get<ListResponse<X>>(`${BASE}/x`, { query: { status } })'
    const nestedLimit =
      'http.get<ListResponse<X>>(`${BASE}/x`, { query: { limit: F(g(1)) } })'
    expect(sendsLimit(cappedCall, 0)).toBe(true)
    expect(sendsLimit(uncappedCall, 0)).toBe(false)
    expect(sendsLimit(nestedLimit, 0)).toBe(true)
    // These values supply no usable limit.
    const undefinedLimit =
      'http.get<ListResponse<X>>(`${BASE}/x`, { query: { limit: undefined } })'
    const zeroLimit =
      'http.get<ListResponse<X>>(`${BASE}/x`, { query: { limit: 0 } })'
    expect(sendsLimit(undefinedLimit, 0)).toBe(false)
    expect(sendsLimit(zeroLimit, 0)).toBe(false)
  })

  it('recognizes wrapped ListResponse intersections in both API method forms', () => {
    for (const source of [
      `  members: () =>
    http.get<
      ListResponse<X> & { truncated?: boolean; not_found?: boolean }
    >('/members', { query: {} })`,
      `  members() {
    return http.get<
      ListResponse<X> & { truncated?: boolean; not_found?: boolean }
    >('/members', { query: {} })
  }`,
    ]) {
      expect(routesWithoutLimit(source)).toEqual({
        routes: ['members'],
        uncapped: ['members'],
      })
      expect(
        routesWithoutLimit(source.replace('query: {}', 'query: { limit: 25 }')),
      ).toEqual({
        routes: ['members'],
        uncapped: [],
      })
    }
  })

  it('recognizes a read typed from the contract by the page its route answers', () => {
    // GET /v1/agents answers a page in the contract; GET /v1/agents/{id} answers one agent.
    for (const source of [
      `  agents: () =>
    http.get<AgentPage>('/v1/agents', { query: {} }),`,
      `const AGENTS = '/v1/agents'
  agents: () =>
    http.get<AgentPage>(AGENTS, { query: {} }),`,
      `const BASE = '/v1'
  agents() {
    return http.get<
      paths['/v1/agents']['get']['responses'][200]['content']['application/json']
    >(\`\${BASE}/agents\`, { query: {} })
  }`,
    ]) {
      expect(routesWithoutLimit(source)).toEqual({
        routes: ['agents'],
        uncapped: ['agents'],
      })
      expect(
        routesWithoutLimit(source.replace('query: {}', 'query: { limit: 25 }')),
      ).toEqual({ routes: ['agents'], uncapped: [] })
    }
    expect(
      routesWithoutLimit(`  agent: (id: string) =>
    http.get<Agent>(\`/v1/agents/\${encodeURIComponent(id)}\`),`),
    ).toEqual({ routes: [], uncapped: [] })
  })

  it('requires each documented exception to describe a route that still lacks a limit', () => {
    // Remove obsolete entries so they cannot mask a new regression.
    const obsolete: string[] = []
    for (const [f, routes] of Object.entries(KNOWN_UNCAPPED_ROUTES)) {
      const api = join(FEATURE_ROOT, f, 'api.ts')
      if (!existsSync(api)) {
        // Its source arrives only with the paid overlay: check it in the build that carries it.
        // An edition folder the Community export withholds is checked where the tree holds it;
        // a tree that holds the edition folders holds every one, so a lost folder fails there.
        if (
          !PAID_OVERLAY_FEATURES.has(f) &&
          (HOLDS_EDITION_FOLDERS || existsSync(join(FEATURE_ROOT, f)))
        )
          obsolete.push(`${f} (the feature no longer owns an API client)`)
        continue
      }
      const src = apiSource(f)
      const { uncapped } = routesWithoutLimit(src)
      for (const route of Object.keys(routes)) {
        if (!uncapped.includes(route)) obsolete.push(`${f}.${route}`)
      }
    }
    for (const [file, routes] of Object.entries(MOVED_UNCAPPED_ROUTES)) {
      const path = join(FEATURE_ROOT, file)
      if (!existsSync(path)) continue
      const { uncapped } = routesWithoutLimit(readFileSync(path, 'utf8'))
      for (const route of Object.keys(routes)) {
        if (!uncapped.includes(route)) obsolete.push(`${file}.${route}`)
      }
    }
    expect(
      obsolete,
      `Remove the obsolete exceptions:\n  ${obsolete.join('\n  ')}`,
    ).toEqual([])
  })
})

// --- Every live paginated query declares its truncation (the Community source) ----------
//
// ONE TABLE, NOT TWELVE FILES. Each feature kept its own list-ceilings.test.ts with the
// same four checks and its own counts («routes toHaveLength(8)», «total toBe(6)»), so a
// new list route failed on a number, not on the rule. The rule, per feature: every list
// route its views read without an exemption above is read in a `useQuery` that has its
// own truncation notice, in the SAME file, and the notice counts what the query loaded.
// A feature the tree does not hold (an edition folder the Community export withholds) is
// skipped; a tree that holds the edition folders checks every row.

interface NoticeRow {
  feature: string
  /** The client object the views call (`evalsApi.list(…)`). */
  client: string
  views: string[]
  /** The views whose notice label must come from the query (some views count other
   *  things with a literal and are left out on purpose). */
  labelled: string[]
  /** `ShowMore` rows instead of `ListTruncationBadge` notices. */
  showMore?: boolean
  /** A Business view that only exists when its extension is registered. */
  extension?: string
}

const NOTICES: NoticeRow[] = [
  {
    feature: 'claude-policy',
    client: 'claudePolicyApi',
    views: [
      'features/claude-policy/drift.tsx',
      'features/claude-policy/managed-agents-hitl.tsx',
      'features/claude-policy/cedar-opa-view.tsx',
      'features/claude-policy/policy-authoring-panel.tsx',
    ],
    labelled: [
      'features/claude-policy/drift.tsx',
      'features/claude-policy/managed-agents-hitl.tsx',
    ],
  },
  {
    // Every compliance list drains (`listAll`): no query may need a notice.
    feature: 'compliance',
    client: 'complianceApi',
    views: [
      'features/compliance/compliance-view.tsx',
      'features/compliance/retention-view.tsx',
      'features/compliance/holds-view.tsx',
      'features/compliance/erasure-view.tsx',
      'features/executive/executive-view.tsx',
    ],
    labelled: [],
  },
  {
    feature: 'evals',
    client: 'evalsApi',
    views: ['features/evals/evals-view.tsx'],
    labelled: ['features/evals/evals-view.tsx'],
  },
  {
    feature: 'finops',
    client: 'finopsApi',
    views: [
      'features/finops/finops-view.tsx',
      'features/finops/model-rates-section.tsx',
    ],
    labelled: [
      'features/finops/finops-view.tsx',
      'features/finops/model-rates-section.tsx',
    ],
    extension: 'finops',
  },
  {
    feature: 'rate-limits',
    client: 'rateLimitsApi',
    views: ['features/rate-limits/rate-limits-view.tsx'],
    labelled: ['features/rate-limits/rate-limits-view.tsx'],
  },
  {
    feature: 'redteam',
    client: 'redteamApi',
    views: ['features/redteam/redteam-view.tsx'],
    labelled: ['features/redteam/redteam-view.tsx'],
    extension: 'redteam',
  },
  {
    feature: 'sandbox',
    client: 'sandboxApi',
    views: ['features/sandbox/sandbox-view.tsx'],
    labelled: ['features/sandbox/sandbox-view.tsx'],
  },
  {
    feature: 'workspace-dashboard',
    client: 'workspaceDashboardApi',
    views: ['features/workspace-dashboard/workspace-dashboard-view.tsx'],
    labelled: [],
    showMore: true,
  },
  {
    // The catalog lists templates. Only the licensed overlay holds it
    // (test/edition-folders.ts OVERLAY_VIEW_IDS); the launch picker is its slot there.
    feature: 'workspace-templates',
    client: 'templatesApi',
    views: ['features/workspace-templates/templates-view.tsx'],
    labelled: ['features/workspace-templates/templates-view.tsx'],
  },
]

const held = (feature: string) =>
  existsSync(join(FEATURE_ROOT, feature, 'api.ts'))

it('this is the one list-ceilings test file', () => {
  const files = walk(FEATURE_ROOT, ['.test.ts', '.test.tsx'])
    .map((f) => relative(FEATURE_ROOT, f))
    .filter((f) => /list-ceilings\.test\.tsx?$/.test(f))
  expect(files).toEqual(['registry.list-ceilings.test.ts'])
})
const registered = (row: { extension?: string }) =>
  !row.extension || FEATURE_EXTENSIONS.some((v) => v.id === row.extension)

describe('registry · every live paginated query declares its truncation', () => {
  it('a tree that holds the edition folders checks every row', () => {
    if (HOLDS_EDITION_FOLDERS)
      expect(
        NOTICES.filter(
          (r) => !held(r.feature) && !OVERLAY_VIEW_IDS.includes(r.feature),
        ),
      ).toEqual([])
    expect(NOTICES.filter((r) => held(r.feature)).length).toBeGreaterThan(0)
  })

  it.each(NOTICES.map((r) => [r.feature, r] as const))(
    '%s: each list query has its own notice, in its own file',
    (_f, row) => {
      if (!held(row.feature) || !registered(row)) return
      const api = readWeb(`features/${row.feature}/api.ts`)
      const exempt = KNOWN_UNCAPPED_ROUTES[row.feature] ?? {}
      const lists = listMethodNames(api).filter((n) => !(n in exempt))
      const views = row.views.map((name) => ({ name, src: readWeb(name) }))
      if (row.showMore) {
        for (const v of views) {
          const { listQueries } = noticesByQuery(v.src, lists, row.client)
          const rows = [
            ...v.src.matchAll(/<ShowMore[\s\S]{0,80}?query=\{(\w+)\}/g),
          ].map((m) => m[1])
          expect(countOf(rows), v.name).toEqual(countOf(listQueries))
          expect(listQueries.length).toBeGreaterThanOrEqual(lists.length)
        }
        return
      }
      const { total, mismatches } = mismatchesByFile(views, lists, row.client)
      // Not vacuous: every paginated route is read somewhere in these views.
      expect(total).toBeGreaterThanOrEqual(lists.length)
      expect(mismatches).toEqual([])
    },
  )

  it.each(NOTICES.map((r) => [r.feature, r] as const))(
    '%s: the notice number comes from the query, not from a literal',
    (_f, row) => {
      if (!held(row.feature) || !registered(row)) return
      expect(row.labelled.flatMap((v) => literalLabels(readWeb(v)))).toEqual([])
    },
  )
})

// --- The clients send the ceiling, and only where the engine pages -------------------
//
// The same checks capabilities, catalog and knowledge each kept: a paginated method
// sends the store's maximum, an explicit `limit: undefined` does not erase it, and a
// method whose handler drains sends no limit at all. One probe below proves a caller
// may still ask for fewer rows and keep its filters.

const CLIENTS = import.meta.glob<Record<string, unknown>>([
  './capabilities/api.ts',
  './catalog/api.ts',
  './knowledge/api.ts',
])

type Call = [method: string, ...args: unknown[]]

interface ClientRow {
  feature: string
  client: string
  /** Paginated: sends limit=1000. `opts` methods take their options last. */
  capped: Array<{ call: Call; opts: boolean }>
  /** Drains: sends no limit. */
  uncapped: Call[]
  /** A call that asks for fewer rows (its options last). */
  fewer: Call
  /** Calls whose filters survive the ceiling: the call, query key and value. */
  filters: Array<[Call, string, string]>
}

const CLIENT_ROWS: ClientRow[] = [
  {
    feature: 'capabilities',
    client: 'capabilitiesApi',
    capped: [
      { call: ['listServers'], opts: true },
      { call: ['listSkills'], opts: true },
      { call: ['listTools'], opts: true },
      { call: ['listConfigs'], opts: true },
    ],
    uncapped: [['wiring'], ['listRevisions', 'c1'], ['listToolPins']],
    fewer: ['listServers', { limit: 25 }],
    filters: [
      [['listSkills', { server_id: 's1' }], 'server_id', 's1'],
      [['listTools', { server_id: 's1' }], 'server_id', 's1'],
      [['listConfigs', { server_ref: 'github' }], 'server_ref', 'github'],
      [['listConfigs', { transport: 'stdio' }], 'transport', 'stdio'],
    ],
  },
  {
    feature: 'catalog',
    client: 'catalogApi',
    capped: [
      { call: ['listEntries'], opts: true },
      { call: ['listInstances'], opts: true },
      { call: ['listAdmissions', 'mcp', 'e1'], opts: false },
    ],
    uncapped: [],
    fewer: ['listEntries', { limit: 25 }],
    filters: [[['listAdmissions', 'mcp', 'e1'], 'entry_ref', 'e1']],
  },
  {
    feature: 'knowledge',
    client: 'knowledgeApi',
    capped: [
      { call: ['listKbs'], opts: true },
      { call: ['listLineage'], opts: true },
      { call: ['listPrompts'], opts: true },
      { call: ['listContextPolicies'], opts: true },
      { call: ['listDataProducts'], opts: true },
      { call: ['listDocuments', 'kb1'], opts: true },
      { call: ['listContracts', 'dp1'], opts: true },
      { call: ['listDPEvents', 'dp1'], opts: true },
      { call: ['labels'], opts: false },
    ],
    uncapped: [['allMemory'], ['listRevisions', 'p1']],
    fewer: ['listKbs', { limit: 25 }],
    filters: [[['listKbs', { status: 'ready' }], 'status', 'ready']],
  },
]

let urls: string[] = []
function captureFetch(): void {
  globalThis.fetch = vi.fn(async (url: string) => {
    urls.push(String(url))
    const body = { items: [], has_more: false, nodes: [], edges: [], note: '' }
    return new Response(JSON.stringify(body), {
      status: 200,
      headers: new Headers({ 'Content-Type': 'application/json' }),
    })
  }) as never
}
const param = (k: string) => new URL(urls[0], 'http://test').searchParams.get(k)

type Client = Record<string, (...a: unknown[]) => Promise<unknown>>
const name = (row: ClientRow, call: Call) => `${row.feature}.${call[0]}`

async function client(row: ClientRow) {
  const load = CLIENTS[`./${row.feature}/api.ts`]
  if (!load) return null
  const mod = await load()
  return mod[row.client] as Client
}

describe('registry · the clients send the ceiling, and only where the engine pages', () => {
  afterEach(() => {
    urls = []
    vi.restoreAllMocks()
  })

  it('a tree that holds the edition folders checks every client', () => {
    if (HOLDS_EDITION_FOLDERS)
      expect(
        CLIENT_ROWS.filter((r) => !CLIENTS[`./${r.feature}/api.ts`]),
      ).toEqual([])
  })

  const capped = CLIENT_ROWS.flatMap((row) =>
    row.capped.map((c) => [name(row, c.call), row, c.call, c.opts] as const),
  )

  it('preserves the caller’s live-session window and cursor', async () => {
    const { sessionsApi } = await import('./sessions/api')
    captureFetch()
    await sessionsApi.live()
    expect(new URL(urls[0], 'http://test').pathname).toBe('/v1/m/sessions/live')
    expect(param('limit')).toBeNull()
    urls = []
    await sessionsApi.live({ limit: 25, pagination: 'cursor', cursor: 'next' })
    expect(param('limit')).toBe('25')
    expect(param('pagination')).toBe('cursor')
    expect(param('cursor')).toBe('next')
  })

  it.each(capped)('%s sends the ceiling', async (_n, row, call) => {
    const api = await client(row)
    if (!api) return
    captureFetch()
    const [method, ...args] = call
    await api[method](...args)
    expect(param('limit')).toBe('1000')
  })

  it.each(capped.filter(([, , , opts]) => opts))(
    '%s keeps the ceiling under an explicit `limit: undefined`',
    async (_n, row, call) => {
      const api = await client(row)
      if (!api) return
      captureFetch()
      const [method, ...args] = call
      await api[method](...args, { limit: undefined })
      expect(param('limit')).toBe('1000')
    },
  )

  it.each(
    CLIENT_ROWS.flatMap((row) =>
      row.uncapped.map((call) => [name(row, call), row, call] as const),
    ),
  )('%s drains and sends no limit', async (_n, row, call) => {
    const api = await client(row)
    if (!api) return
    captureFetch()
    const [method, ...args] = call
    await api[method](...args)
    expect(param('limit')).toBeNull()
  })

  it.each(CLIENT_ROWS.map((r) => [r.feature, r] as const))(
    'PROBE %s — the ceiling is a maximum: fewer rows, and filters kept',
    async (_f, row) => {
      const api = await client(row)
      if (!api) return
      captureFetch()
      const [method, ...args] = row.fewer
      await api[method](...args)
      expect(param('limit')).toBe('25')
      for (const [[fn, ...rest], key, value] of row.filters) {
        urls = []
        await api[fn](...rest)
        expect(param('limit'), `${fn} ${key}`).toBe('1000')
        expect(param(key), `${fn} ${key}`).toBe(value)
      }
    },
  )
})
