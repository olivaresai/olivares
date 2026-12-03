// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readFileSync, existsSync } from 'node:fs'
import { resolve } from 'node:path'

/**
 * The ratchet on truncated lists, in ONE place.
 *
 * ⛔ WHY SHARED AND NOT COPIED. The first version lived inside the finops battery. When the second
 *    feature arrived it was going to copy it, and two copies of a check **age apart**: the finops
 *    one had already been fixed twice —multiset instead of set, and a derived inventory instead of a
 *    typed one— and the copy would have been born with both defects.
 *
 * It applies per FEATURE on purpose: the census counts eight features still carrying this defect,
 * and a tree-wide ratchet would be born red over debt this PR does not fix. A red nobody can clear
 * today teaches people to skip the gate.
 */

/** Resolves a path in the web tree whether vitest runs from `web/` or from the root. */
export function webPath(relative: string): string {
  const candidates = [
    resolve(process.cwd(), 'src', relative),
    resolve(process.cwd(), 'web/src', relative),
  ]
  const found = candidates.find((c) => existsSync(c))
  if (!found)
    throw new Error(`${relative} is in neither ${candidates.join(' nor ')}`)
  return found
}

/** A GET route as a template: every `{name}` parameter written `{}`. */
function routeTemplate(route: string): string {
  return route.replace(/\{[^}]+\}/g, '{}').split('?')[0]
}

type Schema = {
  $ref?: string
  type?: string
  properties?: Record<string, Schema>
}

let paginated: Set<string> | undefined

/**
 * The GET routes the contract answers with a page (an `items` array and `has_more`), as templates:
 * the Community documents and, in a tree that holds them, the whole ones.
 *
 * ⛔ WHY THE CONTRACT AND NOT ONLY THE TYPE ARGUMENT. A call typed from the contract
 *    (`http.get<AgentPage>('/v1/agents', …)`, the census's goal) names no `ListResponse`, and a
 *    route the type argument alone recognizes left the ratchet the day its call was typed from
 *    the contract, silently: what a route answers is the contract's to say.
 */
export function paginatedRoutes(): Set<string> {
  if (paginated) return paginated
  const out = new Set<string>()
  for (const name of [
    'openapi.json',
    'openapi.beta.json',
    'whole/openapi.json',
    'whole/openapi.beta.json',
  ]) {
    const file = [
      resolve(process.cwd(), 'openapi', name),
      resolve(process.cwd(), 'web/openapi', name),
    ].find((c) => existsSync(c))
    if (!file) continue
    const document = JSON.parse(readFileSync(file, 'utf8')) as {
      paths: Record<string, { get?: { responses?: Record<string, unknown> } }>
      components?: { schemas?: Record<string, Schema> }
    }
    const resolved = (s: Schema | undefined): Schema | undefined => {
      for (let i = 0; s?.$ref && i < 8; i++)
        s = document.components?.schemas?.[s.$ref.split('/').pop() ?? '']
      return s
    }
    for (const [path, item] of Object.entries(document.paths)) {
      const answer = item.get?.responses?.['200'] as
        { content?: Record<string, { schema?: Schema }> } | undefined
      const properties = resolved(
        answer?.content?.['application/json']?.schema,
      )?.properties
      if (
        resolved(properties?.items)?.type === 'array' &&
        properties &&
        'has_more' in properties
      )
        out.add(routeTemplate(path))
    }
  }
  if (out.size === 0)
    throw new Error(
      'no page route read from web/openapi: the contract is missing',
    )
  paginated = out
  return out
}

/** The route a call's first argument names: a literal or template whose `${CONSTANT}` is a path
 * constant of the same source, or that constant alone; any other `${…}` is a parameter. */
function routeOfCall(apiSrc: string, argument: string): string | undefined {
  const constants = new Map<string, string>()
  for (const m of apiSrc.matchAll(
    /^(?:export )?const ([A-Za-z_$][\w$]*)\s*(?::\s*string)?\s*=\s*(['"`])(\/[^'"`$]*)\2/gm,
  ))
    constants.set(m[1], m[3])
  const literal = /^([`'"])([^`'"]*)\1$/.exec(argument)
  if (!literal) return constants.get(argument)
  return routeTemplate(
    literal[2]
      .replace(
        /\$\{([A-Za-z_$][\w$]*)\}/g,
        (_, n: string) => constants.get(n) ?? '{}',
      )
      .replace(/\$\{[^}]*\}/g, '{}'),
  )
}

/**
 * The client methods that read a list, with where their read starts: a `ListResponse` type
 * argument, or a GET of a route the contract answers with a page (paginatedRoutes).
 *
 * The pattern is TEMPERED —it does not cross into the next entry— because a signature can span
 * several lines: in finops, `statements` has its parameter object spread out and a `[^\n]*` would
 * miss it. The floor caught it: it demanded 7 and found 6.
 */
export function listReads(apiSrc: string): Map<string, number> {
  const reads = new Map<string, number>()
  const note = (method: string, at: number) => {
    if (!reads.has(method)) reads.set(method, at)
  }
  for (const m of apiSrc.matchAll(
    /^\s{2}(\w+):(?:(?!^\s{2}\w+:)[\s\S]){0,400}?(http\.get<\s*ListResponse<)/gm,
  )) {
    note(m[1], (m.index ?? 0) + m[0].length - m[2].length)
  }
  // ⛔ And the SHORTHAND METHOD form (`name(args) { … }`), which the first version did not see: an
  //    adversarial cross-check built that false negative. Without this, a new route written that way does not
  //    enter the inventory and the view that renders it stays outside the ratchet.
  for (const m of apiSrc.matchAll(
    /^\s{2}(\w+)\((?:(?!^\s{2}\w+[:(])[\s\S]){0,400}?(http\.get<\s*ListResponse<)/gm,
  )) {
    note(m[1], (m.index ?? 0) + m[0].length - m[2].length)
  }
  // A read typed from the contract: its route is a page.
  const pages = paginatedRoutes()
  for (const m of apiSrc.matchAll(
    /^\s{2}(\w+)[:(](?:(?!^\s{2}\w+[:(])[\s\S]){0,400}?(http\.get<[^(]*?>\(\s*)((['"`])[^'"`]*\4|[A-Za-z_$][\w$]*)/gm,
  )) {
    const route = routeOfCall(apiSrc, m[3])
    if (route && pages.has(route))
      note(m[1], (m.index ?? 0) + m[0].length - m[3].length - m[2].length)
  }
  return reads
}

/** The names of the client methods that read a list (listReads). */
export function listMethodNames(apiSrc: string): string[] {
  return [...listReads(apiSrc).keys()]
}

/** Does the call that starts at `from` carry `limit:`? Counts parentheses. */
export function sendsLimit(src: string, from: number): boolean {
  let depth = 0
  let i = src.indexOf('(', from)
  const start = i
  for (; i < src.length; i++) {
    if (src[i] === '(') depth++
    else if (src[i] === ')') {
      depth--
      if (depth === 0) break
    }
  }
  const call = src.slice(start, i + 1)
  // ⛔ A bare `limit:` is not enough, and an adversarial cross-check pointed it out: `{ limit: undefined }` and
  //    `{ limit: 0 }` passed the probe and are NOT ceilings —the first does not travel and the second
  //    asks for zero—. A value that is a named constant or a positive integer is required.
  const m = call.match(/\blimit:\s*([A-Za-z_$][\w$]*|\d+)/)
  if (!m) return false
  if (m[1] === 'undefined' || m[1] === 'null') return false
  if (/^\d+$/.test(m[1]) && Number(m[1]) <= 0) return false
  return true
}

/**
 * List routes without a ceiling, BY NAME, skipping those with a written reason for not having one.
 *
 * ⛔ THE EXCLUSIONS CARRY THEIR MEASUREMENT, not a label. Some handlers **do not paginate**: they return
 *    the complete set by draining the pages inside. Asking for `limit` there is decorative and the
 *    notice would be **unreachable** — a notice that cannot appear does not protect, it only claims
 *    to protect. They are excluded by naming the engine file that proves it.
 */
export function routesWithoutLimit(
  apiSrc: string,
  unpaged: Record<string, string> = {},
): { routes: string[]; uncapped: string[] } {
  const reads = listReads(apiSrc)
  const routes = [...reads.keys()]
  const uncapped: string[] = []
  for (const [method, at] of reads) {
    if (method in unpaged) continue
    if (!sendsLimit(apiSrc, at)) uncapped.push(method)
  }
  return { routes, uncapped }
}

/** Queries and notices compared PER FILE: concatenation lets a compound drift escape. */
export function mismatchesByFile(
  views: Array<{ name: string; src: string }>,
  lists: string[],
  client: string,
): { total: number; mismatches: string[] } {
  let total = 0
  const mismatches: string[] = []
  for (const v of views) {
    const { listQueries, withNotice } = noticesByQuery(v.src, lists, client)
    total += listQueries.length
    const a = JSON.stringify(countOf(listQueries))
    const b = JSON.stringify(countOf(withNotice))
    if (a !== b) mismatches.push(`${v.name}: queries ${a} vs notices ${b}`)
  }
  return { total, mismatches }
}

/**
 * Queries and notices of the lists, as MULTISETS.
 *
 * ⛔ Multiset and not set, and an adversarial cross-check found this: two different components
 *    can call their query `q`. With a `Set`, deleting one's notice left the other's name
 *    covering it and the mutant escaped — a truncated list, silent, with the gate green.
 */
export function noticesByQuery(
  viewSrc: string,
  lists: string[],
  client: string,
): { listQueries: string[]; withNotice: string[] } {
  const listQueries: string[] = []
  const rx = new RegExp(
    `const (\\w+) = useQuery\\(\\{[\\s\\S]{0,240}?${client}\\.(\\w+)\\(`,
    'g',
  )
  for (const m of viewSrc.matchAll(rx)) {
    if (lists.includes(m[2])) listQueries.push(m[1])
  }
  const withNotice: string[] = []
  for (const m of viewSrc.matchAll(
    /<ListTruncationBadge[\s\S]{0,120}?query=\{(\w+)\}/g,
  )) {
    withNotice.push(m[1])
  }
  return { listQueries, withNotice }
}

/** Counts occurrences: the honest comparison between the two multisets. */
export function countOf(xs: string[]): Record<string, number> {
  return xs.reduce<Record<string, number>>(
    (a, x) => ({ ...a, [x]: (a[x] ?? 0) + 1 }),
    {},
  )
}

export function readWeb(relative: string): string {
  return readFileSync(webPath(relative), 'utf8')
}

/**
 * The `label` of each notice interpolates THE LOADED COUNT, not a constant.
 *
 * ⛔ WHY THIS AND NOT A VIEW CASE. Under the real state —`has_more` only turns on when the
 *    engine truncates, that is, with exactly `limit` rows— "interpolates the ceiling" and
 *    "interpolates the count" give THE SAME STRING, so no honest view case can tell them apart. What
 *    can be pinned is the SHAPE: that the number comes from the query and not from a literal.
 */
export function literalLabels(viewSrc: string): string[] {
  const wrong: string[] = []
  let seen = 0
  for (const m of viewSrc.matchAll(
    /<ListTruncationBadge[\s\S]{0,120}?query=\{(\w+)\}[\s\S]{0,240}?label=\{([^\n]*(?:\n[^\n]*){0,3}?)\}\}?/g,
  )) {
    seen++
    const [, variable, label] = m
    // ⛔ THE EXACT SHAPE, not "that it mentions `.data`". A adversarial cross-check built two escapes with the
    //    lax version: `n: q.data?.cursor?.length` —uses `.data` and counts something else— and
    //    `(q.data, t(…, { n: 1000 }))`, which mentions it and throws it away.
    if (!label.includes(`${variable}.data?.items?.length`))
      wrong.push(`${variable}: ${label.trim().slice(0, 70)}`)
  }
  // ⛔ And ZERO MATCHES IS NOT "ALL GOOD". If the pattern stops matching —attributes in another order,
  //    another format— the list comes out empty and the box goes green over a screen nobody checked.
  const notices = [...viewSrc.matchAll(/<ListTruncationBadge\b/g)].length
  if (seen !== notices)
    wrong.push(`the probe saw ${seen} labels and there are ${notices} notices`)
  return wrong
}
