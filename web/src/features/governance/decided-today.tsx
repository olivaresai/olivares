// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// «DECIDED TODAY» UNDER THE QUEUE. The requests decided since the start of this
// person's day, newest first, each with its state and who decided it. A row opens
// the request beside the queue, as a queue row does. The read is one page: the store
// gives no cursor for this order, so a fuller day says that more were decided.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { QueryErrorState } from '@/components/layout/query-error-state'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { Skeleton } from '@/components/ui/skeleton'
import { useClock } from '@/features/shared/clock'
import { useAuth } from '@/lib/auth/context'
import { formatDateTime, formatShortDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import { governanceApi, governanceKeys } from './api'
import { ApprovalRequestCell } from './approval-preview'
import { ApprovalStatusWord } from './approval-queue'
import './i18n'
import type { ApprovalDTO } from './types'

/** The start of the local day of `now`, as an RFC 3339 instant. */
export function startOfLocalDay(now: Date): string {
  const day = new Date(now)
  day.setHours(0, 0, 0, 0)
  return day.toISOString()
}

export function DecidedToday({
  pollMs,
  selectedId,
  onSelect,
}: {
  pollMs: number
  selectedId: string | undefined
  onSelect: (id: string) => void
}) {
  const { t } = useTranslation('governance')
  const { activeTenant } = useAuth()
  // The minute clock moves "today" past midnight on a page left open: the poll
  // alone keeps the bound it was built with, and an unchanged answer never renders.
  const since = startOfLocalDay(new Date(useClock(true, { everyMs: 60_000 })))
  const decided = useQuery({
    queryKey: governanceKeys.decidedSince(activeTenant, since),
    queryFn: () => governanceApi.listDecidedApprovals(since),
    refetchInterval: pollMs,
  })
  const items = decided.data?.items ?? []
  return (
    <section
      aria-labelledby="decided-today-title"
      className="flex flex-col gap-2"
    >
      <h2
        id="decided-today-title"
        className="text-body font-medium text-foreground"
      >
        {t('decidedToday.title')}
      </h2>
      {decided.isLoading ? (
        <Skeleton className="h-12 w-full" />
      ) : decided.error ? (
        <QueryErrorState
          error={decided.error}
          retry={() => decided.refetch()}
        />
      ) : items.length === 0 ? (
        <p className="text-caption text-muted-foreground">
          {t('decidedToday.empty')}
        </p>
      ) : (
        // V4: the shared boxed list, as the queue above it (V1); each row stays one
        // button that opens the request.
        <BoxedList role="list" aria-labelledby="decided-today-title">
          {items.map((a) => (
            <BoxedListRow key={a.id} role="listitem" flush>
              <DecidedRow
                approval={a}
                selected={a.id === selectedId}
                onSelect={() => onSelect(a.id)}
              />
            </BoxedListRow>
          ))}
        </BoxedList>
      )}
      {decided.data?.has_more && items.length > 0 ? (
        <p className="text-caption text-muted-foreground">
          {t('decidedToday.more', { shown: items.length })}
        </p>
      ) : null}
    </section>
  )
}

function DecidedRow({
  approval,
  selected,
  onSelect,
}: {
  approval: ApprovalDTO
  selected: boolean
  onSelect: () => void
}) {
  const { t } = useTranslation('governance')
  const by = approval.decided_by ?? []
  const names = by.map((p) => p.display_name || p.user_id).join(', ')
  return (
    <button
      type="button"
      data-decided-row
      aria-current={selected ? 'true' : undefined}
      onClick={onSelect}
      className={cn(
        'flex w-full min-w-0 flex-col gap-1.5 px-3 py-2.5 text-left outline-none transition-colors',
        'focus-ring',
        selected ? 'bg-active' : 'hover:bg-hover',
      )}
    >
      <ApprovalRequestCell approval={approval} className="w-full max-w-full" />
      <span className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-text-2">
        <ApprovalStatusWord approval={approval} />
        {names ? (
          <span className="min-w-0 truncate">
            {t('decidedToday.by', { names })}
          </span>
        ) : null}
        {approval.decided_at ? (
          <span
            className="ml-auto font-mono tabular-nums"
            title={formatDateTime(approval.decided_at)}
          >
            {formatShortDateTime(approval.decided_at)}
          </span>
        ) : null}
      </span>
    </button>
  )
}
