// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { http } from '@/lib/api'
import type { components } from '@/lib/api/openapi.gen'
import { useAuth } from '@/lib/auth/context'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { BoxedList } from '@/components/ui/boxed-list'
import { AppLink } from '@/components/ui/app-link'
import { Spinner } from '@/components/ui/spinner'
import '@/features/identity/i18n'
import '@/features/server-trust/i18n'
import { SettingsRow } from './settings-row'

export type ExposureStatus = components['schemas']['ConsoleExposure']
export const exposureApi = {
  get: (signal?: AbortSignal) =>
    http.get<ExposureStatus>('/v1/console/exposure', { signal }),
}

export function ConsoleExposure() {
  const { t } = useTranslation(['settings', 'identity', 'common'])
  const { activeTenant, principal, can } = useAuth()
  const allowed = can('system:admin')
  const key = [
    'settings',
    'console-exposure',
    activeTenant,
    principal?.actor,
    principal?.admin_step_up,
  ] as const
  const query = useQuery({
    queryKey: key,
    queryFn: ({ signal }) => exposureApi.get(signal),
    enabled: allowed,
  })
  if (!allowed) return null
  if (query.isPending) return <Spinner />
  if (query.isError)
    return (
      <QueryErrorState error={query.error} retry={() => void query.refetch()} />
    )
  const state = query.data
  const fact = (text: ReactNode) => (
    <span className="font-mono text-caption break-all text-text-2">{text}</span>
  )
  return (
    <section
      className="flex max-w-form flex-col gap-3"
      aria-labelledby="console-exposure-title"
    >
      <h2
        id="console-exposure-title"
        className="text-body-l font-semibold text-text"
      >
        {t('settings:exposure.title')}
      </h2>
      <BoxedList>
        <SettingsRow
          name={t('settings:exposure.listen')}
          description=""
          control={fact(state.listen || t('settings:exposure.notSet'))}
        />
        <SettingsRow
          name={t('settings:exposure.url')}
          description=""
          control={fact(state.public_url || t('settings:exposure.notSet'))}
        />
        <SettingsRow
          name={t('settings:exposure.grpc')}
          description=""
          control={fact(state.grpc_listen || t('settings:exposure.notSet'))}
        />
        <SettingsRow
          name={t('settings:exposure.tls')}
          description=""
          control={
            <span className="text-body text-text-2">
              {t(
                state.tls
                  ? 'settings:exposure.encrypted'
                  : 'settings:exposure.unencrypted',
              )}
            </span>
          }
        />
        <SettingsRow
          name={t('settings:exposure.policy')}
          description=""
          control={
            <span className="text-body text-text-2">
              {t(`identity:stepUpPolicy.options.${state.admin_step_up}`)}
            </span>
          }
        />
        <SettingsRow
          name={t('settings:exposure.addresses')}
          description=""
          control={fact(
            state.addresses?.length
              ? state.addresses.map((address) => (
                  <span key={address} className="block">
                    {address}
                  </span>
                ))
              : t('settings:exposure.notSet'),
          )}
        />
      </BoxedList>
      <p className="text-body">{t('settings:exposure.unverified')}</p>
      <p className="text-caption text-text-2">{t('settings:exposure.hint')}</p>
      <p className="text-caption text-text-2">
        {t(
          state.managed_public
            ? 'settings:exposure.managed'
            : 'settings:exposure.unmanaged',
        )}
      </p>
      <AppLink
        href="/settings?section=serverAddress"
        className="inline-flex min-h-11 items-center underline underline-offset-2"
      >
        {t('serverTrust:address.change')}
      </AppLink>
      <p className="text-caption text-text-2">
        {t('settings:exposure.tunnelHint')}
      </p>
    </section>
  )
}
