// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Federated console search: GET /v1/search fans out server-side to every
// searchable kind, deny-closed per kind on the caller's own read permissions.
// Results carry entity names + a short non-sensitive detail only.
import { z } from 'zod'
import { http } from '@/lib/api/client'

const searchResultSchema = z.object({
  kind: z.string(),
  id: z.string(),
  name: z.string(),
  detail: z.string().optional(),
})
const searchResponseSchema = z.object({
  results: z.array(searchResultSchema),
  truncated: z.boolean(),
  // `degraded` is a DIFFERENT answer from `truncated` and the palette renders it
  // differently: truncated means "narrow your query", degraded means "a source failed and
  // this list is missing whatever it held". Optional in the schema so a console built
  // against an older engine still parses — the server always sends both.
  degraded: z.boolean().optional(),
  degraded_kinds: z.array(z.string()).optional(),
})

export type ConsoleSearchResult = z.infer<typeof searchResultSchema>
export type ConsoleSearchResponse = z.infer<typeof searchResponseSchema>

export const searchKeys = {
  /**
   * ⛔ THE TENANT GOES IN THE KEY, and its absence here cost data from the PREVIOUS tenant.
   * `/v1/search` resolves it per tenant (`core/api/search.go` `handleSearch` ->
   * `resolveTenant`), so the response differs in each one. With `['console-search', q]`
   * both shared one entry: searching «acme» in A, switching to B and repeating the term within
   * the 30 s of `staleTime` served A's entity names from cache under B's header,
   * without issuing a single request. Nobody clears the cache on a tenant change — the only
   * `queryClient.clear()` is the logout one (`lib/auth/context.tsx`) —, so the key is the
   * ONLY segregation there is. Measured and reproduced on 2026-08-23.
   */
  query: (tenant: string | null, q: string) =>
    ['console-search', tenant, q] as const,
}

export async function searchConsole(q: string): Promise<ConsoleSearchResponse> {
  const raw = await http.get<unknown>('/v1/search', { query: { q } })
  return searchResponseSchema.parse(raw)
}

/** The kind of a session hit; its id is the session's address in the console. */
export const SEARCH_KIND_SESSION = 'sessions.run'

/** Maps a server result kind to the console route that lists that entity. */
export const SEARCH_KIND_ROUTES: Record<string, string> = {
  workspace: '/workspace',
  user: '/identity',
  // Groups are managed on Organization (Business); a build without it drops the hit.
  group: '/organization',
  connector: '/console?tab=connectors',
  'governance.policy': '/permissions',
  'eventing.subscription': '/eventing',
  'notify.route': '/alerting',
  'orchestration.schedule': '/orchestration',
  [SEARCH_KIND_SESSION]: '/sessions',
}

/** Where a hit opens: a session opens itself, by its address; any other kind opens the
 * list of its entities. Undefined for a kind the console has no route for. */
export function searchHitRoute(hit: {
  kind: string
  id: string
}): string | undefined {
  const route = SEARCH_KIND_ROUTES[hit.kind]
  return route && hit.kind === SEARCH_KIND_SESSION
    ? `${route}?session=${encodeURIComponent(hit.id)}`
    : route
}

/** Maps a server result kind to the feature id whose nav label names it. */
export const SEARCH_KIND_FEATURE: Record<string, string> = {
  workspace: 'workspaceDashboard',
  user: 'identity',
  group: 'organization',
  connector: 'console',
  'governance.policy': 'permissions',
  'eventing.subscription': 'eventing',
  'notify.route': 'alerting',
  'orchestration.schedule': 'orchestration',
  [SEARCH_KIND_SESSION]: 'sessions',
}
