// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  MutationCache,
  QueryClient,
  hashKey,
  type DefaultError,
  type DefaultedQueryObserverOptions,
  type Mutation,
  type MutationOptions,
  type MutationState,
  type QueryKey,
  type QueryObserverOptions,
} from '@tanstack/react-query'
import { useSessionStore } from '@/stores/session'
import { useTenantStore } from '@/stores/tenant'
import { ApiError, isBusyRefusal } from './errors'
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

/** The most times a read is sent again after a transport failure or a 5xx. */
const MAX_RETRIES = 2

/**
 * A refusal: the engine answered a 4xx (a 401, 403 or 404 does not fix itself by asking
 * again) or a 501 (this installation does not offer the operation: N2's PostgreSQL run
 * without the admin pool answered /v1/system/orgs 501 and the console kept asking).
 */
export function isRefusal(error: unknown): error is ApiError {
  return (
    error instanceof ApiError && (error.status < 500 || error.status === 501)
  )
}

type Trigger<Q, V> = V | ((query: Q) => V) | undefined

/** A trigger that asks again by itself, held back while the read's last answer is a refusal. */
function unlessRefused<Q extends { state: { error: unknown } }, V>(
  trigger: Trigger<Q, V>,
  fallback: V,
  held: V,
): (query: Q) => V {
  return (query) => {
    if (isRefusal(query.state.error)) return held
    if (typeof trigger === 'function')
      return (trigger as (query: Q) => V)(query)
    return trigger ?? fallback
  }
}

/**
 * A REFUSED READ IS NEVER ASKED AGAIN BY ITSELF. A refusal settles the read; only a
 * transport failure or a 5xx is sent again, at most MAX_RETRIES times with TanStack's growing
 * waits. Settled means nothing sends it again on its own: not a retry, not a component that
 * mounts on the same key, not the window's focus, not a reconnect, not a polling interval.
 * A person's own Retry (refetch) and an invalidation after a change still ask.
 *
 * It is enforced here, on every read's options, because a read's own options replace the
 * client's defaults: a read that polls or retries on its own terms is held to it too.
 *
 * The case that made it a rule: the New session dialog waits for the profile list, then
 * draws the form, which reads the same list. A read that failed has no data, and TanStack
 * sends such a read again when another component mounts on it (retryOnMount), and puts it
 * back to pending while it does: the form unmounted, the 403 came back, the form mounted and
 * asked again, about 16 times a second, and the dialog never left «Loading…».
 */
class ConsoleQueryClient extends QueryClient {
  override defaultQueryOptions<
    TQueryFnData = unknown,
    TError = DefaultError,
    TData = TQueryFnData,
    TQueryData = TQueryFnData,
    TQueryKey extends QueryKey = QueryKey,
    TPageParam = never,
  >(
    options:
      | QueryObserverOptions<
          TQueryFnData,
          TError,
          TData,
          TQueryData,
          TQueryKey,
          TPageParam
        >
      | DefaultedQueryObserverOptions<
          TQueryFnData,
          TError,
          TData,
          TQueryData,
          TQueryKey
        >,
  ): DefaultedQueryObserverOptions<
    TQueryFnData,
    TError,
    TData,
    TQueryData,
    TQueryKey
  > {
    const defaulted = super.defaultQueryOptions(options)
    // Options defaulted once are not defaulted again (TanStack returns them as given).
    if (options._defaulted) return defaulted
    const own = defaulted.retry
    return {
      ...defaulted,
      retry: (failureCount: number, error: TError) => {
        if (isRefusal(error) || failureCount >= MAX_RETRIES) return false
        if (typeof own === 'function') return own(failureCount, error)
        if (typeof own === 'number') return failureCount < own
        return own !== false
      },
      retryOnMount: false,
      refetchOnMount: unlessRefused(defaulted.refetchOnMount, true, false),
      refetchOnWindowFocus: unlessRefused(
        defaulted.refetchOnWindowFocus,
        true,
        false,
      ),
      refetchOnReconnect: unlessRefused(
        defaulted.refetchOnReconnect,
        true,
        false,
      ),
      refetchInterval: unlessRefused(defaulted.refetchInterval, false, false),
    }
  }
}

/**
 * TanStack Query is the single source of truth for SERVER state (cache,
 * invalidation, polling for the live views builds). Zustand owns only local
 * UI state. createQueryClient returns a fresh client (the app makes one; tests
 * make isolated ones).
 *
 * Defaults:
 *  - A refusal settles a read (`ConsoleQueryClient`); a transient 5xx or transport
 *    failure is sent again up to MAX_RETRIES times with backoff.
 *  - 30s staleTime — operator data is fresh-ish without hammering the engine;
 *    live views opt into shorter intervals via refetchInterval.
 *  - Every cache entry is the PRINCIPAL's (`principalScopedHash`): the same key read by
 *    two people on one tab is two entries, so nothing cached for one can be served to the
 *    other, whatever the key's author remembered to put in it.
 *  - Every mutation is stamped with the tenant it was asked in (`TenantStampedMutationCache`).
 */
/** How many times a read the engine refused for a moment (isBusyRefusal) is asked again: each
 * after the engine's Retry-After (10 s for a busy tool home), so about a minute in all. */
export const BUSY_RETRIES = 6
const BUSY_MAX_WAIT_MS = 30_000

/** busyRetry is the retry rule of a query that a busy server may refuse for a moment: it asks
 * again, at most BUSY_RETRIES times, only after such a refusal. */
export function busyRetry(failureCount: number, error: unknown): boolean {
  return isBusyRefusal(error) && failureCount < BUSY_RETRIES
}

/** busyRetryDelay waits the engine's Retry-After after a busy refusal, and React Query's own
 * backoff (1 s doubling, at most 30 s) after anything else. */
export function busyRetryDelay(failureCount: number, error: unknown): number {
  if (isBusyRefusal(error))
    return Math.min(Number(error.retryAfter) * 1000, BUSY_MAX_WAIT_MS)
  return Math.min(1000 * 2 ** failureCount, BUSY_MAX_WAIT_MS)
}

/** isBusyWaiting says that a query is waiting out a busy refusal: it is asking again, and the
 * last answer was the engine's «busy, try again in a moment». The view says «waiting». */
export function isBusyWaiting(query: {
  isFetching: boolean
  failureReason: unknown
}): boolean {
  return query.isFetching && isBusyRefusal(query.failureReason)
}

export function createQueryClient(): QueryClient {
  return new ConsoleQueryClient({
    mutationCache: new TenantStampedMutationCache(),
    defaultOptions: {
      queries: {
        queryKeyHashFn: principalScopedHash,
        staleTime: 30_000,
        gcTime: 5 * 60_000,
        refetchOnWindowFocus: true,
        retry: (failureCount, error) => {
          if (isBusyRefusal(error)) return busyRetry(failureCount, error)
          return !isRefusal(error) && failureCount < MAX_RETRIES
        },
        retryDelay: busyRetryDelay,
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
