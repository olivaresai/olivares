// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { http } from '@/lib/api/client'
import { ApiError } from '@/lib/api/errors'
import type { paths } from '@/lib/api/openapi.gen'
import { useAuth } from '@/lib/auth/context'

const EMAIL = '/v1/m/sessions/email'

type SessionEmailResponse =
  paths['/v1/m/sessions/email']['get']['responses'][200]['content']['application/json']

/**
 * Where the person's session mail goes. `unavailable` is a server without mail
 * settings (the engine answers 503); `failed` is a read that did not answer.
 */
export type SessionEmail =
  | { state: 'loading' }
  | { state: 'unavailable' }
  | { state: 'failed' }
  | { state: 'ready'; address: string }

/** The caller's own address for session mail in this tenant. */
export function useSessionEmail(): SessionEmail {
  const { activeTenant } = useAuth()
  const query = useQuery({
    queryKey: ['sessions', activeTenant, 'email'],
    queryFn: async ({ signal }): Promise<SessionEmail> => {
      try {
        const { address } = await http.get<SessionEmailResponse>(EMAIL, {
          tenant: activeTenant,
          signal,
        })
        return { state: 'ready', address }
      } catch (error) {
        if (error instanceof ApiError && error.status === 503)
          return { state: 'unavailable' }
        throw error
      }
    },
    retry: false,
  })
  if (query.data) return query.data
  return query.isError ? { state: 'failed' } : { state: 'loading' }
}
