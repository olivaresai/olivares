// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The state of the kill switch, said the same way on its own page and in Security's overview.
import type { UseQueryResult } from '@tanstack/react-query'
import { OctagonAlert, OctagonX, Power } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { Card, CardContent } from '@/components/ui/card'
import { useMemberNames } from '@/features/shared'
import { RelTime } from '@/features/shared/rel-time'
import { cn } from '@/lib/utils'
import './i18n'
import type { KillSwitchStateDTO } from './types'

/** The state block: whether anything is stopped, in one title and one sentence, with the
 *  stops beside it. A stop is an alert, its colour on the icon and its words in the title;
 *  the calm state answers "is anything stopped?" at a glance. A read that failed, the
 *  first or a later poll, says so in place of the last answer: a stale "Nothing is
 *  stopped" is the one sentence this page must never show. The stops stay offered while
 *  the state cannot be read: an emergency stop never waits on a read. */
export function StopState({
  query,
  actions,
  stacked = false,
}: {
  query: UseQueryResult<KillSwitchStateDTO>
  actions?: ReactNode
  /** In a column beside something else: the stops go under the words, and the block says
   *  which switch it is, since no page title above does. */
  stacked?: boolean
}) {
  const { t } = useTranslation(['killswitch', 'common'])
  const state = query.isError ? undefined : query.data
  const estateStop = state?.estate_stopped
    ? state.active.find((s) => s.scope_kind === 'estate')
    : undefined
  const agentStops =
    state?.active.filter((s) => s.scope_kind === 'agent').length ?? 0
  const Icon = estateStop ? OctagonX : agentStops > 0 ? OctagonAlert : Power
  const tone = !state
    ? 'text-muted-foreground'
    : estateStop
      ? 'text-danger'
      : agentStops > 0
        ? 'text-warning'
        : 'text-success'

  return (
    <Card role="region" aria-labelledby="ks-state-title">
      <CardContent>
        <div
          className={cn(
            'flex flex-col gap-4',
            !stacked && 'sm:flex-row sm:items-center',
          )}
        >
          <div
            aria-hidden
            className="flex size-12 shrink-0 items-center justify-center rounded-[14px] bg-muted"
          >
            <Icon className={cn('size-6', tone)} />
          </div>
          <div
            role={estateStop || agentStops > 0 ? 'alert' : undefined}
            className="min-w-0 flex-1"
          >
            {stacked ? (
              <p className="text-caption text-text-2">{t('title')}</p>
            ) : null}
            {state ? (
              <>
                <h2
                  id="ks-state-title"
                  className="font-display text-title text-foreground"
                >
                  {estateStop
                    ? t('banner.estateTitle')
                    : agentStops > 0
                      ? t('banner.agentCount', { count: agentStops })
                      : t('banner.noneTitle')}
                </h2>
                <p className="mt-1 text-body text-muted-foreground">
                  {estateStop
                    ? t('banner.estateBody')
                    : agentStops > 0
                      ? t('banner.agentBody')
                      : t('banner.noneBody')}
                </p>
                {estateStop ? (
                  <p className="mt-1 text-caption text-muted-foreground">
                    {t('banner.engagedBy')}{' '}
                    <EngagedBy reference={estateStop.engaged_by} />
                    {' · '}
                    <RelTime ts={estateStop.engaged_at} />
                    {estateStop.reason ? ` · ${estateStop.reason}` : ''}
                    {' · '}
                    {t('banner.revoked', {
                      count: estateStop.revoked_approvals,
                    })}
                  </p>
                ) : null}
              </>
            ) : (
              <>
                <h2 id="ks-state-title" className="sr-only">
                  {t('title')}
                </h2>
                {query.isError ? (
                  <QueryErrorState
                    error={query.error}
                    retry={() => void query.refetch()}
                  />
                ) : (
                  <p role="status" className="text-body text-muted-foreground">
                    {t('common:states.loading')}
                  </p>
                )}
              </>
            )}
          </div>
          {actions ? (
            <div className="flex flex-wrap items-center gap-2">{actions}</div>
          ) : null}
        </div>
      </CardContent>
    </Card>
  )
}

/** Who stopped: the person's name from the roster, else the engine's own reference
 *  (`user:<id>`, `system`), never a composed label. */
export function EngagedBy({ reference }: { reference?: string }) {
  const names = useMemberNames()
  const name = names.nameOf(reference)
  if (name) return <>{name}</>
  return <span className="font-mono">{reference || '—'}</span>
}
