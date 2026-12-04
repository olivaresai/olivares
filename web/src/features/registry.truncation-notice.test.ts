// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Every screen that calls an operation the CONTRACT declares truncatable announces the truncation.
//
// ⛔ WHY IT EXISTS. The console asks the engine for lists, and the engine paginates by default. If
// the screen does not say the list is truncated, the operator reads an incomplete list BELIEVING it
// is complete. A UX quality review of the console named this gap: of the EIGHT per-screen
// properties that had a witness, the truncation notice had none. This test is the ninth.
//
// ⛔ WHY THE DENOMINATOR COMES FROM THE CONTRACT AND NOT FROM A HEURISTIC, which is what makes
//    this guard defensible. The same review documents a REFUTED probe: pairing every `useQuery`
//    with its notice gives "8 notices in the whole tree" while a `grep` for `has_more` finds 84
//    in 32 view files — pairing by variable is full of false negatives on the INLINE form
//    (`{q.data?.has_more && …}`) that `main` uses today.
//    Measured while writing this test: a detector by "useQuery + items" gave 50 features and 24
//    without a notice, against the review's 22/11. **Four heuristics give four figures and all of
//    them look true.** So none is inherited here: the denominator is the operations whose 200
//    response declares `has_more` IN `web/openapi/openapi.json`, which is a fact of the contract
//    and not an opinion about the shape of the code.
//
// ⛔ AND TESTS DO NOT COUNT AS A NOTICE, which is the trap that nearly caught the author. `evals`
//    shows 17 mentions of `has_more` if the whole tree is counted — and all 17 are in `.test.tsx`
//    files, mocking `has_more: false`. A test that simulates the field is not a screen that SHOWS
//    it. Only view files count.
//
// ⛔ SCOPE, said here so that nobody reads this test as "truncation is covered". The embedded
//    contract declares `has_more` on TEN operations; the review counts 82 list queries. This guard
//    is an exact FLOOR, not the full census: it covers what the contract can prove. The features
//    the review lists as open and that do not call these ten remain open and are separate work.
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs'
import { join, resolve, sep } from 'node:path'
import { describe, expect, it } from 'vitest'
import openapi from '../../openapi/openapi.json'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { listMethodNames } from '@/test/list-ceiling-ratchet'

const FEATURE_ROOT = resolve(__dirname)

/** Find operations whose successful response declares has_more. */
function paginatedOperations(): string[] {
  const operations: string[] = []
  const declaresHasMore = (o: unknown, depth = 0): boolean => {
    if (depth > 6 || o === null || typeof o !== 'object') return false
    if (!Array.isArray(o)) {
      const props = (o as Record<string, unknown>).properties
      if (props && typeof props === 'object' && 'has_more' in (props as object))
        return true
    }
    return Object.values(o as Record<string, unknown>).some((v) =>
      declaresHasMore(v, depth + 1),
    )
  }
  const paths =
    (openapi as { paths?: Record<string, Record<string, unknown>> }).paths ?? {}
  for (const methods of Object.values(paths)) {
    for (const op of Object.values(methods ?? {})) {
      if (!op || typeof op !== 'object') continue
      const r200 = (
        (op as Record<string, unknown>).responses as Record<string, unknown>
      )?.['200']
      const oid = (op as Record<string, string>).operationId
      if (oid && declaresHasMore(r200)) operations.push(oid)
    }
  }
  return [...new Set(operations)].sort()
}

/** Read production view files. Types, fixture values, tests and mocks cannot show a notice to an operator. */
function viewFiles(dir: string): string[] {
  const result: string[] = []
  const walk = (d: string) => {
    for (const e of readdirSync(d)) {
      const p = join(d, e)
      if (statSync(p).isDirectory()) {
        walk(p)
        continue
      }
      if (!/\.tsx$/.test(e)) continue // Only view files can show a notice.
      if (/\.(test|spec)\./.test(e)) continue
      result.push(p)
    }
  }
  walk(dir)
  return result
}

function featuresCallingOperation(oid: string): string[] {
  const features = new Set<string>()
  for (const f of readdirSync(FEATURE_ROOT)) {
    const dir = join(FEATURE_ROOT, f)
    if (!statSync(dir).isDirectory()) continue
    for (const v of viewFiles(dir)) {
      if (new RegExp(`\\b${oid}\\b`).test(readFileSync(v, 'utf8'))) {
        features.add(f)
        break
      }
    }
  }
  return [...features].sort()
}

/** Recognize an inline field check, the shared badge, or a call to the shared truncation helper. Mounting the view tests whether a declared notice is reachable. */
function declaresTruncation(feature: string): boolean {
  const dir = join(FEATURE_ROOT, feature)
  return viewFiles(dir).some((v) => {
    const src = readFileSync(v, 'utf8')
    const sourceLines = src
      .split('\n')
      .filter((l) => !/^\s*(\/\/|\*|\/\*)/.test(l))
      .join('\n')
    return (
      src.includes('has_more') ||
      src.includes('ListTruncationBadge') ||
      /\blistaRecortada\(/.test(sourceLines)
    )
  })
}

/** Read feature client methods as well as the core OpenAPI contract to include paginated module calls. */
function paginatedMethods(feature: string): Set<string> {
  const api = join(FEATURE_ROOT, feature, 'api.ts')
  if (!existsSync(api)) return new Set()
  // A list read is a ListResponse type argument or a GET the contract answers with a page: the
  // list-ceiling ratchet's detector, shared so that the two checks cannot age apart.
  return new Set(listMethodNames(readFileSync(api, 'utf8')))
}

/** Follow calls to specific list methods on an imported feature API. Importing the API alone also matches aggregate calls. */
function importedListCalls(feature: string): string[] {
  const dir = join(FEATURE_ROOT, feature)
  const calls: string[] = []
  for (const v of viewFiles(dir)) {
    const src = readFileSync(v, 'utf8')
    for (const imp of src.matchAll(
      /import \{([^}]*)\} from '@\/features\/([a-z-]+)\/api'/g,
    )) {
      const importedFeature = imp[2]
      if (importedFeature === feature) continue
      const paginated = paginatedMethods(importedFeature)
      if (paginated.size === 0) continue
      for (const ident of imp[1]
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean)) {
        for (const m of paginated) {
          if (new RegExp(`\\b${ident}\\.${m}\\(`).test(src))
            calls.push(`${importedFeature}.${m}`)
        }
      }
    }
  }
  return [...new Set(calls)].sort()
}

/** Find paginated methods consumed through the feature’s own API. */
function localListCalls(feature: string): string[] {
  const paginated = paginatedMethods(feature)
  if (paginated.size === 0) return []
  const dir = join(FEATURE_ROOT, feature)
  // Only objects exported by this feature can receive calls to its own API.
  const api = join(dir, 'api.ts')
  const receivers = existsSync(api)
    ? [
        ...readFileSync(api, 'utf8').matchAll(
          /^export const ([A-Za-z][A-Za-z0-9_]*) = \{/gm,
        ),
      ].map((m) => m[1])
    : []
  if (receivers.length === 0) return []
  const calls: string[] = []
  for (const v of viewFiles(dir)) {
    if (v.endsWith(`${sep}api.ts`)) continue // Only count consumers.
    const src = readFileSync(v, 'utf8')
    for (const m of paginated) {
      // Another object can have a method with the same name. Match the exported receiver as well.
      if (receivers.some((r) => new RegExp(`\\b${r}\\.${m}\\b`).test(src))) {
        calls.push(`${feature}.${m}`)
      }
    }
  }
  return [...new Set(calls)].sort()
}

/** Match each consumed query variable with its inline check or badge in the same view. Comments can describe a notice without rendering one. */
function queryNotices(feature: string): {
  consumed: string[]
  announced: string[]
} {
  const paginated = paginatedMethods(feature)
  const consumed: string[] = []
  const announced: string[] = []
  if (paginated.size === 0) return { consumed, announced }
  for (const v of viewFiles(join(FEATURE_ROOT, feature))) {
    const lines = readFileSync(v, 'utf8').split('\n')
    const sourceLines = lines.map((l) =>
      /^\s*(\/\/|\*|\/\*)/.test(l) ? '' : l,
    )
    const src = sourceLines.join('\n')
    // Match each query variable to the API method in its query function.
    const methodByQuery = new Map<string, string>()
    for (let i = 0; i < sourceLines.length; i += 1) {
      const def = /^\s*const ([A-Za-z][A-Za-z0-9_]*)\s*=\s*useQuery\(\{/.exec(
        sourceLines[i],
      )
      if (!def) continue
      const body = sourceLines.slice(i + 1, i + 10).join('\n')
      const fn = /queryFn:[^\n]*?\.([A-Za-z][A-Za-z0-9_]*)\(/.exec(body)
      if (fn && paginated.has(fn[1])) methodByQuery.set(def[1], fn[1])
    }
    for (const [queryName, method] of methodByQuery) {
      consumed.push(`${feature}.${method}`)
      const inline = new RegExp(`\\b${queryName}\\.data\\??\\.has_more`).test(
        src,
      )
      const badge = new RegExp(`query=\\{${queryName}\\}`).test(src)
      if (inline || badge) announced.push(`${feature}.${method}`)
    }
  }
  return {
    consumed: [...new Set(consumed)].sort(),
    announced: [...new Set(announced)].sort(),
  }
}

/** Include direct OpenAPI operations, imported clients and the local client. */
function consumesPaginatedList(feature: string, paginated: string[]): boolean {
  if (paginated.some((oid) => featuresCallingOperation(oid).includes(feature)))
    return true
  if (importedListCalls(feature).length > 0) return true
  return localListCalls(feature).length > 0
}

// Each exception identifies a feature whose apparent pagination has a documented explanation.
const KNOWN_NOTICE_EXCEPTIONS: Record<string, string> = {
  // Compliance handlers drain listAll and return Items without a continuation. The client uses the same response type as paginated lists.
  compliance:
    'Compliance listAll handlers return every item without setting HasMore.',
}

/** The exceptions of the features this tree holds: an edition folder the Community
 * export withholds (compliance is Business's) takes its exception with it. The
 * development tree holds every folder, so it keeps every exception, and one whose
 * folder is gone is still reported as no longer needed. */
const heldExceptions = () =>
  Object.keys(KNOWN_NOTICE_EXCEPTIONS).filter(
    (f) => HOLDS_EDITION_FOLDERS || existsSync(join(FEATURE_ROOT, f)),
  )

describe('views that consume paginated lists declare truncation', () => {
  it('the API contract declares at least one paginated operation', () => {
    // A missing pagination contract must fail this positive control.
    expect(paginatedOperations().length).toBeGreaterThan(0)
  })

  it('each feature using a paginated operation declares a notice or a documented exception', () => {
    const paginated = paginatedOperations()
    const missingNotices: string[] = []
    const checkFeature = (f: string) => {
      if (!declaresTruncation(f) && !missingNotices.includes(f))
        missingNotices.push(f)
    }
    for (const oid of paginated)
      for (const f of featuresCallingOperation(oid)) checkFeature(f)
    // Views can reach list operations through their own API or another feature.
    for (const f of readdirSync(FEATURE_ROOT)) {
      if (!statSync(join(FEATURE_ROOT, f)).isDirectory()) continue
      if (importedListCalls(f).length > 0 || localListCalls(f).length > 0)
        checkFeature(f)
    }
    const missing = missingNotices
      .filter((f) => !(f in KNOWN_NOTICE_EXCEPTIONS))
      .sort()
    expect(
      missing,
      `Features missing a truncation notice: ${missing.join(', ')}`,
    ).toEqual([])
  })

  it('cross-feature detection identifies a paginated list and excludes an aggregate', () => {
    // Check a real list and an aggregate to detect undercounting and overcounting.
    const identityMethods = paginatedMethods('identity')
    expect(
      [...identityMethods],
      'identityApi.identities returns ListResponse<IdentityDTO>',
    ).toContain('identities')
    expect(
      [...identityMethods],
      'identityApi.ssoStatus returns an aggregate',
    ).not.toContain('ssoStatus')
    // The Engineer and Business clients ship with their folders, which the
    // Community export withholds: the tree that holds them checks them too.
    if (!HOLDS_EDITION_FOLDERS) return
    const securityMethods = paginatedMethods('security')
    expect(
      [...securityMethods],
      'securityApi.findings returns ListResponse<Finding>',
    ).toContain('findings')
    const finopsMethods = paginatedMethods('finops')
    expect(
      [...finopsMethods],
      'finopsApi.summary returns an aggregate',
    ).not.toContain('summary')
  })

  it('multi-line methods can declare their list response after the third line', () => {
    // These multi-line definitions put the generic return type beyond the third line.
    const consoleMethods = paginatedMethods('console')
    expect(
      [...consoleMethods],
      'console.listAgents has a multi-line list response',
    ).toContain('listAgents')
    expect(
      [...consoleMethods],
      'console.includeSecondFactors has a multi-line list response',
    ).toContain('includeSecondFactors')
    // The sourcescope and models clients are Engineer's (features/sourcescope,
    // features/models), which the Community export withholds: the tree that holds
    // them checks them too.
    if (!HOLDS_EDITION_FOLDERS) return
    const sourceScopeMethods = paginatedMethods('sourcescope')
    expect(
      [...sourceScopeMethods],
      'sourcescope.listAssignments has a multi-line list response',
    ).toContain('listAssignments')
    expect(
      [...sourceScopeMethods],
      'sourcescope.listWsConnectors has a multi-line list response',
    ).toContain('listWsConnectors')
    const modelMethods = paginatedMethods('models')
    expect(
      [...modelMethods],
      'models.deployments has a multi-line list response',
    ).toContain('deployments')
    expect(
      [...modelMethods],
      'models.modelAdmissions has a multi-line list response',
    ).toContain('modelAdmissions')
  })

  it('each console notice is matched to the query it describes', () => {
    // The console has notices on some binding queries and also consumes lists without a matching notice.
    const c = queryNotices('console')
    expect(
      c.announced.length,
      'the console declares at least one list notice',
    ).toBeGreaterThan(0)
    expect(
      c.consumed.length,
      'the console consumes more paginated lists than it declares notices for',
    ).toBeGreaterThan(c.announced.length)
    // A feature without a local API should have no local query pairs.
    expect(queryNotices('home').consumed, 'home has no local API').toEqual([])
  })

  it('each documented exception is still needed', () => {
    // Remove an exception when its feature starts declaring a notice or stops consuming a paginated list.
    const paginated = paginatedOperations()
    const obsolete = heldExceptions().filter((f) => {
      return !consumesPaginatedList(f, paginated) || declaresTruncation(f)
    })
    expect(obsolete, `Obsolete exceptions: ${obsolete.join(', ')}`).toEqual([])
  })
})
