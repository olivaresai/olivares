// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A WRITE GOES TO THE TENANT IT WAS ASKED IN, OR NOWHERE.
//
// A mutation takes its tenant from the variables given at `mutate()`, when the person acted.
// TanStack runs a paused mutation later (offline, a step-up, a refresh of the session), and by
// then the person may have switched tenant. The write must not follow the switch, and it must not
// go out quietly to a tenant the person has left either: it is refused, never sent.
import { useState } from 'react'
import type { RequestOptions } from '@/lib/api/client'
import { refuseMoved } from '@/lib/api/tenant-stamp'
import { useTenantStore } from '@/stores/tenant'

export { TenantMovedError } from '@/lib/api/tenant-stamp'

/**
 * The tenant a form was opened in: `tenant` as it was at the form's first render. A form left
 * open across a switch of tenant still names the tenant it was filled in, so its write is
 * refused (`askedIn`) instead of carrying what was filled for one tenant into another.
 */
export function useOpenedIn<T extends string | null>(tenant: T): T {
  const [opened] = useState(tenant)
  return opened
}

/** Throws `TenantMovedError` unless the session's tenant is still `tenant`. */
export function assertStillIn(tenant: string | null): void {
  const live = useTenantStore.getState().activeTenant
  if (live !== tenant) refuseMoved(tenant, live)
}

/**
 * The request options of a write asked in `tenant`: the tenant itself, and a dispatch guard that
 * refuses the request when the session's tenant is no longer that one. The client calls the guard
 * right before every fetch (the first send, and a replay after a refresh); it is also checked here,
 * when the mutation runs, so a wrapper that rebuilds its options cannot drop it. `authority` (a
 * step-up attempt, a preflight) keeps its signal and its own guard, which run first.
 */
export function askedIn<
  A extends Pick<RequestOptions, 'signal' | 'dispatchGuard'> = Record<
    never,
    never
  >,
>(
  tenant: string | null,
  authority?: A,
): A & {
  tenant: string | null
  askedIn: string | null
  dispatchGuard: () => void
} {
  const dispatchGuard = () => {
    authority?.dispatchGuard?.()
    assertStillIn(tenant)
  }
  dispatchGuard()
  return { ...(authority as A), tenant, askedIn: tenant, dispatchGuard }
}
