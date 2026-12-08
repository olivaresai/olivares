// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
import { apiFetch } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import { InvariantError } from '@/lib/api/invariant-error'
import type { paths } from '@/lib/api/openapi.gen'
import { useSessionStore } from '@/stores/session'
import { AuthorityLostError } from '@/lib/api/sessions/auth-boundary'
import {
  launchRunWithDelegatedBearer,
  type LaunchedRunDTO,
} from '@/lib/api/sessions/delegated-launch'
import type { CreateRunRequest } from '@/lib/api/sessions/types'

/** The token-exchange answer (RFC 8693) the launch reads. */
type TokenExchangeAnswer =
  paths['/v1/auth/token-exchange']['post']['responses'][200]['content']['application/json']

/** Exchange and launch are one explicit operator intent. The delegated bearer stays
 * in this stack frame, never in React, a store, a query key or mutation variables.
 * Neither request renews/replays; denial never launches with human authority. */
export async function launchRunAsAgent(
  body: CreateRunRequest,
  actor: string,
  tenant: string | null,
  authority: { dispatchGuard: () => void; signal?: AbortSignal },
): Promise<LaunchedRunDTO> {
  const { csrfToken: token, credentialGeneration } = useSessionStore.getState()
  const dispatchGuard = () => {
    authority.dispatchGuard()
    const current = useSessionStore.getState()
    if (
      !actor ||
      !tenant ||
      !token ||
      current.csrfToken !== token ||
      current.credentialGeneration !== credentialGeneration
    )
      throw new AuthorityLostError()
  }
  dispatchGuard()
  const form = new URLSearchParams({
    grant_type: 'urn:ietf:params:oauth:grant-type:token-exchange',
    subject_token: 'browser-session',
    subject_token_type: 'urn:ietf:params:oauth:token-type:access_token',
    requested_actor: actor,
    resource: window.location.origin,
    scope: 'write',
    name: 'Console agent session launch',
  })
  let exchange: TokenExchangeAnswer
  try {
    exchange = await apiFetch<TokenExchangeAnswer>('/v1/auth/token-exchange', {
      method: 'POST',
      rawBody: form.toString(),
      contentType: 'application/x-www-form-urlencoded',
      tenant,
      sessionEffects: 'none',
      signal: authority.signal,
      dispatchGuard,
    })
  } catch (error) {
    if (
      error instanceof ApiError &&
      error.body &&
      typeof error.body === 'object' &&
      'error_description' in error.body &&
      typeof error.body.error_description === 'string'
    ) {
      // The OAuth error of the exchange; a refusal below the edition also names the edition
      // and the capability, as the engine's error envelope does.
      const oauth: Record<string, unknown> = { ...error.body }
      const details: Record<string, unknown> = {}
      for (const key of ['edition', 'capability'])
        if (typeof oauth[key] === 'string') details[key] = oauth[key]
      throw new ApiError(
        error.status,
        typeof oauth.error === 'string' ? oauth.error : error.code,
        error.body.error_description,
        error.requestId,
        details,
      )
    }
    throw error
  }
  dispatchGuard()
  if (
    !exchange.access_token ||
    exchange.token_type !== 'Bearer' ||
    exchange.issued_token_type !==
      'urn:ietf:params:oauth:token-type:access_token' ||
    !(exchange.expires_in > 0)
  )
    throw new InvariantError('agent_token_exchange_invalid')
  // The exchanged credential goes to the client as `delegatedBearer`, never in a header a
  // caller composes (lib/api/sessions/delegated-launch.ts).
  return launchRunWithDelegatedBearer(body, exchange.access_token, tenant!, {
    dispatchGuard,
    signal: authority.signal,
    actor,
  })
}
