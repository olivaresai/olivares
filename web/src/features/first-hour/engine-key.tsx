// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE KEY IN THE ENGINE'S ENVIRONMENT, at first run. Sessions never inherit the engine's
// environment, so a key the service was started with runs nothing by itself. The engine
// names it (the tool and the variable, never the key) to a person who may take it for
// their own account, and one click asks the engine to copy it there. The browser sends
// the tool's name and nothing else. On a server several people use, each person signs
// in with their own account instead, and this says so.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { AppLink } from '@/components/ui/app-link'
import { agentOpsKeys } from '@/lib/api/sessions/api'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { ProviderAccountDTO } from '@/lib/api/sessions/types'
import { http } from '@/lib/api'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'
import { useAuth } from '@/lib/auth/context'
import { usePrivilegedMutation } from '@/lib/hooks/use-privileged-mutation'
import { firstHourKeys } from './api'
import './i18n'

const ENGINE_KEYS = '/v1/m/sessions/engine-keys'

export type EngineKeysDTO =
  paths['/v1/m/sessions/engine-keys']['get']['responses'][200]['content']['application/json']
/** The caller's own provider account, on the key copied from the engine's environment. */
type KeyAdopted =
  paths['/v1/m/sessions/engine-keys/{driver}/adopt']['post']['responses'][201]['content']['application/json']

export const engineKeyApi = {
  /** What the engine's environment offers this person: reads and makes nothing. */
  list: (request: TenantRequestOptions & Pick<RequestOptions, 'signal'>) =>
    http.get<EngineKeysDTO>(ENGINE_KEYS, request),
  /** The engine copies the key into the person's own account: no body, no key. */
  adopt: (
    driver: string,
    request: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<KeyAdopted>(
      `${ENGINE_KEYS}/${encodeURIComponent(driver)}/adopt`,
      undefined,
      request,
    ),
}

const engineKeysKey = (tenant: string | null) =>
  [...firstHourKeys.all(tenant), 'engine-keys'] as const

/** The engine's offer for the active organization; a refusal or a failure offers nothing.
 * It is asked only of a person who may take a key for their own account (the route's
 * permission): a member, who launches on what the administrators assigned, is never asked,
 * so their New session dialog shows no refusal it cannot act on. */
export function useEngineKeys(enabled = true) {
  const { activeTenant, can } = useAuth()
  return useQuery({
    queryKey: engineKeysKey(activeTenant),
    queryFn: ({ signal }) =>
      engineKeyApi.list({ tenant: activeTenant as string, signal }),
    enabled: enabled && !!activeTenant && can('sessions:own-account:write'),
    retry: false,
  })
}

/** The offer of the engine's key, or, on a server several people use, the sentence that
 * each person signs in with their own account. `primary`: the offer is the screen's one
 * next step. */
export function EngineKeyStep({ primary = true }: { primary?: boolean }) {
  const { t } = useTranslation('firstHour')
  const { activeTenant } = useAuth()
  const offer = useEngineKeys()
  const take = usePrivilegedMutation<
    { driver: string; tenant: string },
    ProviderAccountDTO
  >({
    stepUpAction: 'providers',
    // The organization the click was made in travels with the request.
    mutationFn: ({ driver, tenant }, authority) =>
      engineKeyApi.adopt(driver, { tenant, ...authority }),
    invalidateKeys: (_, { tenant }) => [
      engineKeysKey(tenant),
      firstHourKeys.readiness(tenant),
      agentOpsKeys.all(tenant),
    ],
    successMessage: (_, { driver }) =>
      t('engineKey.done', { tool: toolName(driver) }),
  })
  const items = offer.data?.items ?? []
  if (!activeTenant || (!items.length && !offer.data?.per_person)) return null
  return (
    <div className="flex flex-col gap-3">
      {items.map((item) => (
        <div
          key={item.driver}
          className="flex flex-wrap items-center justify-between gap-3"
        >
          <p className="text-body text-text-2">
            {t('engineKey.offer', {
              tool: toolName(item.driver),
              variable: item.variable,
            })}
          </p>
          <Button
            variant={primary ? 'primary' : 'secondary'}
            disabled={take.isPending}
            onClick={() =>
              take.mutate({ driver: item.driver, tenant: activeTenant })
            }
          >
            {t('engineKey.use')}
          </Button>
        </div>
      ))}
      {offer.data?.per_person ? (
        <p className="text-body text-text-2">
          {t('engineKey.perPerson')}{' '}
          <AppLink href="/" className="underline underline-offset-2">
            {t('engineKey.yourAccounts')}
          </AppLink>
        </p>
      ) : null}
    </div>
  )
}
