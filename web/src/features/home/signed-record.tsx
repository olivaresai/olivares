// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SIGNED RECORD, on Overview: the last entries of the ledger, one line each (what happened
// and who did it, when, and the first six digits of the hash the next entry carries), with
// «Check it now» in sight. The engine does not record this read (GET /v1/audit/recent), so
// opening the page writes nothing. An entry of a session names the session by its reference
// and never by what was said in it.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/button'
import { BoxedListRow } from '@/components/ui/boxed-list'
import { Skeleton } from '@/components/ui/skeleton'
import { StatusChip } from '@/components/ui/status-chip'
import { readableAction } from '@/components/layout/bell-events'
import { eventLabel } from '@/features/audit/event-label'
import { useVerifyChain } from '@/features/audit/ledger'
import '@/features/audit/i18n'
import { RelTimeLabel, useMemberNames } from '@/features/shared'
import { refTail } from '@/features/shared/entity-names'
import { auditApi } from '@/lib/api/endpoints'
import { useAuth } from '@/lib/auth/context'
import { HomeBox, HomeBoxLink, HomeRows } from './home-box'
import './i18n'

const ENTRIES = 5
const SESSION_ACTOR = 'session:'

export function SignedRecord({ href }: { href?: string }) {
  const { t } = useTranslation(['home', 'audit', 'common'])
  const { activeTenant, can } = useAuth()
  const permitted = can('audit:read') && !!activeTenant
  const recent = useQuery({
    queryKey: ['home', 'signed-record', activeTenant],
    queryFn: () => auditApi.recent({ limit: ENTRIES, exclude_internal: true }),
    enabled: permitted,
    staleTime: 60_000,
  })
  const members = useMemberNames()
  if (!permitted) return null
  const items = recent.data?.items
  // A server with no entry yet has nothing to show or to check.
  if (items?.length === 0) return null
  return (
    <HomeBox
      data-testid="home-signed-record"
      title={t('record.title')}
      end={
        href ? (
          <HomeBoxLink href={href}>{t('record.open')}</HomeBoxLink>
        ) : undefined
      }
    >
      {recent.isError ? (
        <div className="flex items-center justify-between gap-3 px-4 pb-4">
          <p className="text-body text-text-2">{t('record.unread')}</p>
          <Button
            variant="ghost"
            size="sm"
            onClick={() => void recent.refetch()}
            offlineOk
          >
            {t('common:actions.retry')}
          </Button>
        </div>
      ) : items === undefined ? (
        <div role="status" className="px-4 pb-4">
          <span className="sr-only">{t('common:states.loading')}</span>
          <Skeleton className="h-24 w-full" />
        </div>
      ) : (
        <>
          <HomeRows role="list">
            {items.map((e) => {
              const what = eventLabel(e.action, (key, options) =>
                t(`audit:${key}`, options),
              )
              const who = e.actor.startsWith(SESSION_ACTOR)
                ? t('audit:ledger.session', {
                    ref: refTail(e.actor.slice(SESSION_ACTOR.length)),
                  })
                : e.actor_kind === 'user'
                  ? (members.nameOf(e.actor) ?? t('audit:detail.actorMember'))
                  : t(`audit:actorKind.${e.actor_kind}`, {
                      defaultValue: readableAction(e.actor_kind || 'system'),
                    })
              return (
                <BoxedListRow key={e.id} role="listitem">
                  <span className="min-w-0 flex-1 text-body text-text [overflow-wrap:anywhere]">
                    {t('audit:ledger.sentence', { what, who })}
                  </span>
                  <span className="shrink-0 whitespace-nowrap text-caption tabular-nums text-text-2">
                    <RelTimeLabel ts={e.occurred_at} />
                  </span>
                  <span
                    className="shrink-0 font-mono text-mono-s text-text-2"
                    title={e.hash}
                  >
                    {e.hash.slice(0, 6)}
                  </span>
                </BoxedListRow>
              )
            })}
          </HomeRows>
          <CheckRecord />
        </>
      )}
    </HomeBox>
  )
}

/** The engine's own check of the chain and its signed checkpoints, made when asked for. */
function CheckRecord() {
  const { t } = useTranslation(['audit', 'common'])
  const verify = useVerifyChain()
  const report = verify.data
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t border-line px-4 py-2">
      <Button
        variant="secondary"
        size="sm"
        disabled={verify.isFetching}
        onClick={() => void verify.refetch()}
      >
        {t('audit:verify.now')}
      </Button>
      <div role="status" className="min-w-0 text-caption text-text-2">
        {verify.isFetching ? (
          t('common:states.loading')
        ) : verify.isError ? (
          t('audit:verify.failed')
        ) : report ? (
          <StatusChip tone={report.ok ? 'ok' : 'bad'}>
            {report.ok ? t('audit:verify.verified') : t('audit:verify.invalid')}
          </StatusChip>
        ) : null}
      </div>
    </div>
  )
}
