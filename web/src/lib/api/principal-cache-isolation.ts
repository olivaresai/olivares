// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { QueryClient } from '@tanstack/react-query'
import { useSessionStore } from '@/stores/session'
import { isPrincipalFree } from './query'

/**
 * What the console read or started for one principal ends when the principal
 * does.
 *
 * Until this existed only `logout()` emptied the query client. A session that expired, an
 * administrator's revocation, a terminal 401 on any request, or another sign-in over the
 * session left every entry in place for its `gcTime` (5 min). Keys carry the tenant, not the
 * person, so the next person on the tab in the same tenant was painted the previous person's
 * rows, and joined the previous person's reads still in flight.
 *
 * The session store advances `principalEpoch` on every one of those moves, and on nothing
 * else (a renewal keeps it). When it moves:
 *  · every query is cancelled, then removed. Cancelling first aborts the request through the
 *    query's signal and makes TanStack discard an answer that still arrives;
 *  · every mutation is removed, with its variables and its answer;
 *  · whoami and server-info stay (`isPrincipalFree`): server-info is anonymous, and
 *    AuthProvider owns whoami, which is how the new principal is learned.
 *
 * Two other layers close what removal cannot: the cache hash carries the principal
 * (`principalScopedHash`), so what lands while nobody is signed in is never read by the next
 * person; and the API client drops the answer to any request sent under an earlier epoch,
 * which is what stops a mutation still in flight from running its `onSuccess` into the next
 * person's cache.
 */
export function isolateCacheOnPrincipalChange(
  queryClient: QueryClient,
): () => void {
  let epoch = useSessionStore.getState().principalEpoch
  return useSessionStore.subscribe((s) => {
    if (s.principalEpoch === epoch) return
    epoch = s.principalEpoch
    const personal = {
      predicate: (q: { queryKey: readonly unknown[] }) =>
        !isPrincipalFree(q.queryKey),
    }
    // `void`: the cancel itself is synchronous; the promise only says when it finished.
    void queryClient.cancelQueries(personal)
    queryClient.removeQueries(personal)
    queryClient.getMutationCache().clear()
  })
}
