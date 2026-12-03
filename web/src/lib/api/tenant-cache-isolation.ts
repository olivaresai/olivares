// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { QueryClient } from '@tanstack/react-query'
import { useTenantStore } from '@/stores/tenant'

/**
 * ⛔ WHY THIS EXISTS: the key is computed at RENDER time and the header is read at SEND time.
 *
 * The contract of `query.ts` says tenant data carries the tenant in its key, «so switching
 * tenant cache-isolates and refetches cleanly», and that is true for what is already in the
 * cache. It is not true for what is IN FLIGHT. The header does not travel with the key: for the
 * JSON queries that go through the generic client without setting `opts.tenant`, the tenant is
 * read at send time, from a getter on the store (`app/providers.tsx` → `lib/api/client.ts:212`).
 * Between those two moments the operator can switch tenant, and then tenant B's answer is stored
 * under tenant A's key.
 *
 * (Measured limit: this does NOT apply to the whole console. The transports that receive the
 * tenant and set it explicitly (SSE in `features/shared/sse.ts:79`, several raw downloads) have
 * no such race. `RequestOptions.tenant` already existed as a per-request seam, and no production
 * JSON query uses it today.)
 *
 * Three windows, all three in the code and not assumed:
 *
 *  1 · BEFORE THE SEND, and only when the credential expires soon: `apiFetchWithMeta` does
 *      `await refreshOnce()` (client.ts:200) BEFORE composing the headers.
 *  2 · THE RETRY. `createQueryClient` retries 5xx and network failures twice (query.ts:23) with
 *      the default backoff. A retry after the switch carries the NEW header and is stored under
 *      the OLD key.
 *  3 · THE REPLAY AFTER A 401: the client refreshes and enters `apiFetchWithMeta` again
 *      (client.ts:269), which recomposes the headers and reads the current tenant again. The
 *      cross-check found this one; it is the most deliberate of the three, because the code
 *      creates it on purpose.
 *
 * And the damage is not visible at once: the data stays cached under tenant A's key, so it is
 * shown, without being fetched again, when the operator goes BACK to A. It is not only the 30 s
 * of `staleTime`: after that, TanStack keeps serving the cached data while it refreshes, and the
 * entry lives until `gcTime` (5 min).
 *
 * THE FIX IS ONE, IN ONE PLACE. There is no need to pass the tenant through the ~474 calls to the
 * factories: it is enough that no query started under the old tenant can WRITE after the
 * switch. `cancelQueries` cancels what is in flight and the pending retries, and TanStack Query
 * 5.101.4 discards the result of a cancelled query even if its promise ends up resolving
 * (`retryer.ts:111-115`, `query.ts:565-579`). The documented exception is Suspense hooks, and
 * `web/src` uses none.
 *
 * ⛔ ONLY THE OLD TENANT'S QUERIES ARE CANCELLED, AND THAT IS NOT A DETAIL. The first version
 *    called `cancelQueries()` with no filter. The cross-check measured it with a real observer:
 *    a GLOBAL query cancelled in flight stays at `{status:'pending', fetchStatus:'idle'}` and
 *    **is not retried by itself**; since `isLoading` is true only for `pending + fetching`,
 *    `AsyncSection` returns `null` (`features/_intel/async.tsx:36`) and the tenant list stays on
 *    a spinner (`features/tenants/tenants-view.tsx:104`) for as long as the view stays mounted.
 *    That is: the first version cured the poisoning and left blank sections in exchange.
 *
 *    The filter relies on the ratchet in `features/tenant-scoped-keys.test.ts`, which requires
 *    every tenant key to carry the id inside it. It is exactly as strong as that ratchet and no
 *    stronger: if someone disabled it, this filter would stop reaching those keys.
 *
 * ⛔ WHAT THIS DOES **NOT** COVER, said up front so nobody reads it as covered:
 *
 *  · **Mutations.** `cancelQueries` walks only the `QueryCache`; the `MutationCache` is not
 *    touched, and the installed version has no public `cancelMutations`. A WRITE started in A
 *    that pauses at the early refresh or at the 401 replay is applied in B. It is a worse defect
 *    than the read one and is NOT fixed here: it needs the tenant pinned at the call
 *    (`RequestOptions.tenant` from the mutation's variables). Reported separately.
 *  · **Authorization boundaries.** Keeping the old tenant's cache is right for an ordinary
 *    switch, and not for a change of principal, a terminal 401 or a withdrawn membership. A
 *    change of principal (sign-out, expiry, revocation, terminal 401, another sign-in) is
 *    emptied by `principal-cache-isolation.ts`; a withdrawn membership is still not covered.
 *  · **The first switch before the effect.** The hook takes as «previous» the value present when
 *    it runs; a switch that happened between the render and the effect becomes the baseline.
 */
export function isolateCacheOnTenantChange(
  queryClient: QueryClient,
): () => void {
  let previo = useTenantStore.getState().activeTenant
  return useTenantStore.subscribe((s) => {
    if (s.activeTenant === previo) return
    const viejo = previo
    previo = s.activeTenant
    // Without a previous tenant there is no key carrying it: nothing to isolate.
    if (viejo === null) return
    // `void`: canceling is fire-and-forget — the promise only says when it finished canceling.
    void queryClient.cancelQueries({
      predicate: (q) => q.queryKey.some((seg) => seg === viejo),
    })
  })
}
