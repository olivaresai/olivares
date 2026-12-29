// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT PROTECTS THIS SERVER, on Overview: how a session is confined, how people sign in,
// whether the signed record holds, and how many enforcement points are on. It is the posture
// page's own read (GET /v1/security/posture, the permission and the cache entry of that page),
// each part as its name and its state; the sentence that explains it is on that page. The read
// checks the whole ledger, so it is asked for once in five minutes and never because a window
// came back to the front. A part the engine did not tell says «Not known».
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { BoxedListRow } from '@/components/ui/boxed-list'
import { Skeleton } from '@/components/ui/skeleton'
import { StatusChip } from '@/components/ui/status-chip'
import { postureApi, postureKeys, readPosture } from '@/features/posture/api'
import '@/features/posture/i18n'
import { useAuth } from '@/lib/auth/context'
import { HomeBox, HomeBoxLink, HomeRows } from './home-box'
import './i18n'

export function Protection({ href }: { href?: string }) {
  const { t } = useTranslation(['home', 'posture', 'common'])
  const { can, activeTenant } = useAuth()
  const permitted = can('audit:read')
  const posture = useQuery({
    queryKey: postureKeys.posture(activeTenant),
    queryFn: ({ signal }) => postureApi.get({ tenant: activeTenant, signal }),
    enabled: permitted && !!activeTenant,
    staleTime: 5 * 60_000,
    refetchOnWindowFocus: false,
  })
  if (!permitted) return null
  return (
    <HomeBox
      data-testid="home-protection"
      title={t('protection.title')}
      end={
        href ? (
          <HomeBoxLink href={href}>{t('protection.open')}</HomeBoxLink>
        ) : undefined
      }
    >
      {posture.isError ? (
        <div className="flex items-center justify-between gap-3 px-4 pb-4">
          <p className="text-body text-text-2">{t('protection.unread')}</p>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void posture.refetch()}
            offlineOk
          >
            {t('common:actions.retry')}
          </Button>
        </div>
      ) : posture.data === undefined ? (
        <div role="status" className="px-4 pb-4">
          <span className="sr-only">{t('posture:loading')}</span>
          <Skeleton className="h-24 w-full" />
        </div>
      ) : (
        <ProtectionRows posture={posture.data} />
      )}
    </HomeBox>
  )
}

function ProtectionRows({ posture }: { posture: unknown }) {
  const { t } = useTranslation('posture')
  const { confinement, signIn, audit, enforcement } = readPosture(posture)
  const unknown = { state: t('state.unknown'), tone: 'neutral' as const }
  const folder = confinement?.folder.mode === 'landlock'
  const container = confinement?.available.includes('container') === true
  // What this host refuses a session weakens a confinement that otherwise holds: the posture
  // page says which and how to allow it.
  const limited =
    confinement?.mounts?.state === 'refused' ||
    confinement?.mounts?.state === 'unanswered' ||
    confinement?.process_view?.state === 'refused'
  const rows = [
    {
      name: t('confinement.name'),
      ...(confinement === null
        ? unknown
        : confinement.launches_refused
          ? { state: t('state.refused'), tone: 'bad' as const }
          : {
              state: container
                ? t('state.contained')
                : folder
                  ? t('state.folder')
                  : t('state.hostOnly'),
              tone:
                (container || folder) && !limited
                  ? ('ok' as const)
                  : ('warn' as const),
            }),
    },
    {
      name: t('signIn.name'),
      ...(signIn === null
        ? unknown
        : signIn.admin_step_up_asks === 'none'
          ? { state: t('state.basic'), tone: 'warn' as const }
          : { state: t('state.stepUp'), tone: 'ok' as const }),
    },
    {
      name: t('audit.name'),
      ...(audit === null
        ? unknown
        : audit.ok
          ? { state: t('state.intact'), tone: 'ok' as const }
          : { state: t('state.broken'), tone: 'bad' as const }),
    },
    {
      name: t('figures.pointsOn'),
      ...(enforcement === null
        ? unknown
        : {
            state: t('figures.ofTotal', {
              on: enforcement.points_on,
              total: enforcement.points.length,
            }),
            tone:
              enforcement.points_on > 0 ? ('ok' as const) : ('warn' as const),
          }),
    },
  ]
  return (
    <HomeRows role="list">
      {rows.map((row) => (
        <BoxedListRow key={row.name} role="listitem">
          <span className="min-w-0 flex-1 text-body text-text">{row.name}</span>
          <StatusChip tone={row.tone}>{row.state}</StatusChip>
        </BoxedListRow>
      ))}
    </HomeRows>
  )
}
