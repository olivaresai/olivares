// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { ChangePasswordDialog } from '@/components/layout/change-password-dialog'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { BoxedList } from '@/components/ui/boxed-list'
import { Button } from '@/components/ui/button'
import { StatusChip } from '@/components/ui/status-chip'
import { identityApi, identityKeys } from '@/features/identity/api'
import { useAuth } from '@/lib/auth/context'
import { formatRelativeTime } from '@/lib/format'
import { useServerInfo } from '@/lib/hooks/use-server-info'
import { useSessionStore } from '@/stores/session'
import { SettingsRow } from './settings-row'

interface MethodListProps {
  children: ReactNode
  summary?: {
    sso: ReactNode
    passwordDescription: string
    password: ReactNode
    rows: ReactNode
  }
}

/** The announced providers and personal sign-in methods are readable in every build. */
export function SignInMethodList({ children, summary }: MethodListProps) {
  const { t } = useTranslation('settings')
  const info = useServerInfo()
  const { principal, can } = useAuth()
  const admin = can('system:admin')
  const signInEpoch = useSessionStore((session) => session.signInEpoch)
  const names = (info.data?.sso_providers ?? []).map((p) => p.label).join(', ')
  const localPassword =
    admin && info.isSuccess && info.data?.edition === 'community'
  return (
    <BoxedList>
      <SettingsRow
        name={
          names ? t('signIn.sso', { providers: names }) : t('signIn.ssoName')
        }
        description={info.data && !names ? t('signIn.noSso') : ''}
        control={
          summary ? (
            summary.sso
          ) : info.data && (!admin || localPassword) ? (
            <StatusChip tone={names ? 'ok' : 'neutral'}>
              {t(names ? 'signIn.available' : 'signIn.notSetUp')}
            </StatusChip>
          ) : null
        }
      />
      <SettingsRow
        name={t('signIn.password')}
        description={
          summary
            ? summary.passwordDescription
            : localPassword
              ? t('signIn.passwordAvailable')
              : admin
                ? ''
                : t('signIn.passwordManaged')
        }
        control={
          <div className="flex flex-wrap items-center gap-2">
            {summary ? (
              summary.password
            ) : localPassword ? (
              <StatusChip tone="ok">{t('signIn.available')}</StatusChip>
            ) : null}
            {principal?.kind === 'user' && principal.user_id ? (
              <OwnPasswordControl
                key={JSON.stringify([principal.user_id, signInEpoch])}
                userId={principal.user_id}
                signInEpoch={signInEpoch}
              />
            ) : null}
          </div>
        }
      />
      {children}
      {summary?.rows}
    </BoxedList>
  )
}

function OwnPasswordControl({
  userId,
  signInEpoch,
}: {
  userId: string
  signInEpoch: number
}) {
  const { t, i18n } = useTranslation('settings')
  const { activeTenant } = useAuth()
  const [open, setOpen] = useState(false)
  const status = useQuery({
    queryKey: identityKeys.ownPassword(activeTenant, userId, signInEpoch),
    queryFn: ({ signal }) => identityApi.ownPasswordStatus(signal),
  })
  if (status.isError)
    return (
      <QueryErrorState
        error={status.error}
        retry={() => void status.refetch()}
      />
    )
  if (!status.data?.local_password) return null
  return (
    <>
      {status.data.changed_at ? (
        <time
          dateTime={status.data.changed_at}
          className="text-caption text-text-2"
        >
          {t('signIn.passwordChanged', {
            age: formatRelativeTime(status.data.changed_at, i18n.language),
          })}
        </time>
      ) : (
        <span className="text-caption text-text-2">
          {t('signIn.passwordAgeUnknown')}
        </span>
      )}
      <Button size="sm" variant="outline" onClick={() => setOpen(true)}>
        {t('signIn.changePassword')}
      </Button>
      {open ? (
        <ChangePasswordDialog
          onOpenChange={setOpen}
          onChanged={() => void status.refetch()}
        />
      ) : null}
    </>
  )
}
