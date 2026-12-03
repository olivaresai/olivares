// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import type { CreateRunRequest } from './types'

/** The session POST /v1/m/sessions/runs starts, as the contract publishes it. */
export type LaunchedRunDTO =
  paths['/v1/m/sessions/runs']['post']['responses'][201]['content']['application/json']

/**
 * Start a session with a delegated (token-exchanged) bearer instead of the person's own
 * credential. The client sends it as `delegatedBearer`: the tenant is pinned and the write
 * stamped like any other, and nothing renews, replays or signs out the person's session.
 * `dispatchGuard` runs before the request is sent and again once it settles, so an
 * authority that changed mid-flight sends nothing more and reads nothing back.
 */
export async function launchRunWithDelegatedBearer(
  body: CreateRunRequest,
  bearer: string,
  tenant: string,
  authority: { dispatchGuard: () => void; signal?: AbortSignal },
): Promise<LaunchedRunDTO> {
  const { dispatchGuard } = authority
  let launched: LaunchedRunDTO
  try {
    launched = await http.post<LaunchedRunDTO>('/v1/m/sessions/runs', body, {
      tenant,
      delegatedBearer: bearer,
      cache: 'no-store',
      signal: authority.signal,
      dispatchGuard,
    })
  } catch (error) {
    dispatchGuard()
    throw error
  }
  dispatchGuard()
  return launched
}
