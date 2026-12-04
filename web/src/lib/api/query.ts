// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  MutationCache,
  QueryClient,
  hashKey,
  type Mutation,
  type MutationOptions,
  type MutationState,
  type QueryKey,
} from '@tanstack/react-query'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { ApiError } from './errors'
import { runStamped, type TenantStamp } from './tenant-stamp'

/**
 * The mutation cache of the console: each mutation is stamped with the session's tenant when it
 * is created (`mutate()`, when the person acted), and every run of its `mutationFn` (the first,
 * a resume after being offline, a re-run after a step-up) starts only while the session is still
 * in that tenant; otherwise it is refused before anything is sent (lib/api/tenant-stamp.ts).
 * The stamp holds whatever the mutation's options read: TanStack hands a
 * waiting mutation the options of the newest render, so the wrap is applied to every options
 * object it is given.
 */
export class TenantStampedMutationCache extends MutationCache {
  override build<TData, TError, TVariables, TOnMutateResult>(
    client: QueryClient,
    options: MutationOptions<TData, TError, TVariables, TOnMutateResult>,
    state?: MutationState<TData, TError, TVariables, TOnMutateResult>,
  ): Mutation<TData, TError, TVariables, TOnMutateResult> {
    const mutation = super.build(client, options, state)
    const stamp: TenantStamp = {
      tenant: useTenantStore.getState().activeTenant,
    }
    const setOptions = mutation.setOptions.bind(mutation)
    mutation.setOptions = (next) => {
      const fn = next.mutationFn
      setOptions(
        fn
          ? {
              ...next,
              mutationFn: (variables, context) =>
                runStamped(stamp, useTenantStore.getState().activeTenant, () =>
                  fn(variables, context),
                ),
            }
          : next,
      )
    }
    mutation.setOptions(mutation.options)
    return mutation
  }
}

/**
 * TanStack Query is the single source of truth for SERVER state (cache,
 * invalidation, polling for the live views builds). Zustand owns only local
 * UI state. createQueryClient returns a fresh client (the app makes one; tests
 * make isolated ones).
 *
 * Defaults:
 *  - Never retry a 4xx (a 401/403/404 won't fix itself by retrying) or a 501 (this
 *    installation does not offer the operation: N2's PostgreSQL run without the admin
 *    pool answered /v1/system/orgs 501 and the console kept asking); retry transient
 *    5xx/network up to twice with backoff.
 *  - 30s staleTime — operator data is fresh-ish without hammering the engine;
 *    live views opt into shorter intervals via refetchInterval.
 *  - Every cache entry is the PRINCIPAL's (`principalScopedHash`): the same key read by
 *    two people on one tab is two entries, so nothing cached for one can be served to the
 *    other, whatever the key's author remembered to put in it.
 *  - Every mutation is stamped with the tenant it was asked in (`TenantStampedMutationCache`).
 */
export function createQueryClient(): QueryClient {
  return new QueryClient({
    mutationCache: new TenantStampedMutationCache(),
    defaultOptions: {
      queries: {
        queryKeyHashFn: principalScopedHash,
        staleTime: 30_000,
        gcTime: 5 * 60_000,
        refetchOnWindowFocus: true,
        retry: (failureCount, error) => {
          if (
            error instanceof ApiError &&
            (error.status < 500 || error.status === 501)
          )
            return false
          return failureCount < 2
        },
      },
      mutations: {
        retry: false,
      },
    },
  })
}

/**
 * The reads that belong to no person: `/v1/server-info` is anonymous, and whoami is how the
 * console learns who the installed credential belongs to, so it cannot be filed under the
 * answer it is waiting for. AuthProvider owns whoami's lifetime (it is removed when the
 * credential ends). Every other key is the principal's.
 */
export function isPrincipalFree(queryKey: QueryKey): boolean {
  return (
    queryKey[0] === queryKeys.whoami[0] ||
    queryKey[0] === queryKeys.serverInfo[0]
  )
}

/**
 * The cache's identity of a key: the key plus the principal the installed credential belongs
 * to (`stores/session` principalKey). Query keys carry the tenant, not the person, and a tab
 * changes hands inside one tenant (an expired or revoked session on a shared device), so the
 * person is added here, once, for every key — the ~500 factory entries and literals included.
 * The principal is not secret (whoami's `kind:user_id`) and never leaves memory.
 */
export function principalScopedHash(queryKey: QueryKey): string {
  if (isPrincipalFree(queryKey)) return hashKey(queryKey)
  return hashKey([
    { principal: useSessionStore.getState().principalKey },
    ...queryKey,
  ])
}

/**
 * Query-key factory. CONTRACT:
 *  - Tenant-scoped data MUST include the active tenant id in its key (via
 *    `tenantScope`), so switching tenant cache-isolates and refetches cleanly.
 *  - Global/system data uses a flat key.
 *  - Invalidate the narrowest prefix that changed, e.g. after creating an agent:
 *      qc.invalidateQueries({ queryKey: queryKeys.agents.all(tenant) })
 * A feature-module defines its own keys the same way under its namespace.
 */
export const queryKeys = {
  serverInfo: ['server-info'] as const,
  whoami: ['whoami'] as const,
  orgs: ['system', 'orgs'] as const,
  // Omitting params returns the tenant's family prefix for invalidation. Explicit
  // params, including null, select a concrete key. A null tenant remains a tenant
  // dimension; it never broadens the key to other tenants.
  users: (tenant: string | null, params?: unknown) =>
    params === undefined
      ? (['users', tenant] as const)
      : (['users', tenant, params] as const),
  agents: {
    all: (tenant: string | null) => ['agents', tenant] as const,
    list: (tenant: string | null, params?: unknown) =>
      params === undefined
        ? (['agents', tenant, 'list'] as const)
        : (['agents', tenant, 'list', params] as const),
    detail: (tenant: string | null, id: string) =>
      ['agents', tenant, 'detail', id] as const,
  },
  accessGraph: {
    all: (tenant: string | null) => ['access-graph', tenant] as const,
    edges: (tenant: string | null, params?: unknown) =>
      params === undefined
        ? (['access-graph', tenant, 'edges'] as const)
        : (['access-graph', tenant, 'edges', params] as const),
    drift: (tenant: string | null, params?: unknown) =>
      params === undefined
        ? (['access-graph', tenant, 'drift'] as const)
        : (['access-graph', tenant, 'drift', params] as const),
  },
  audit: {
    all: (tenant: string | null) => ['audit', tenant] as const,
    list: (tenant: string | null, params?: unknown) =>
      params === undefined
        ? (['audit', tenant, 'list'] as const)
        : (['audit', tenant, 'list', params] as const),
    systemList: (tenant: string | null, params?: unknown) =>
      params === undefined
        ? (['audit', tenant, 'system-list'] as const)
        : (['audit', tenant, 'system-list', params] as const),
    verify: (tenant: string | null) => ['audit', tenant, 'verify'] as const,
    pubkey: (tenant: string | null) => ['audit', tenant, 'pubkey'] as const,
  },
}
