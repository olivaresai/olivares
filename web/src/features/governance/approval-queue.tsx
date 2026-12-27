// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE QUEUE OF THE RULES PLACE (, concepts-c2 estate/approvals.html). Each request
// is one row: who asks, what will run, the rule that asked and what it reaches. One row
// carries the orange edge: the first request still waiting that THIS person may decide.
// Selecting a row is a tone step and nothing else, so the edge never follows the
// selection (C2-IMPROVE L4): the flag says what needs you, the tone says what you read.
import type { KeyboardEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { formatDateTime, formatShortDateTime } from '@/lib/format'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { StatusBadge } from '@/components/data/badges'
import { StatusChip } from '@/components/ui/status-chip'
import { TrustChrome } from '@/components/ui/trust-chrome'
import { cn } from '@/lib/utils'
import { RelTimeLabel } from '@/features/shared'
import {
  ApprovalRequestCell,
  ApprovalWhy,
  AskedByName,
  useApprovalSession,
} from './approval-preview'
import './i18n'
import type { ApprovalDTO } from './types'

/** The request that needs this person: the first one still waiting that they may decide,
 * in the engine's order (oldest first). None when they may decide nothing here. */
export function flaggedApprovalId(
  items: readonly ApprovalDTO[],
  mayDecide: (approval: ApprovalDTO) => boolean,
): string | undefined {
  return items.find((a) => a.status === 'pending' && mayDecide(a))?.id
}

export function ApprovalQueue({
  items,
  flaggedId,
  selectedId,
  onSelect,
}: {
  items: readonly ApprovalDTO[]
  flaggedId: string | undefined
  selectedId: string | undefined
  onSelect: (id: string) => void
}) {
  const { t } = useTranslation('governance')
  // The flagged request leads; the others keep the engine's order.
  const ordered = flaggedId
    ? [
        ...items.filter((a) => a.id === flaggedId),
        ...items.filter((a) => a.id !== flaggedId),
      ]
    : items
  // The shared boxed list ( V1): one group on the card surface, hairlines between rows
  // only, and the request that waits for this person on the needs-you tint, which its
  // flag says in words too.
  return (
    <TrustChrome>
      <BoxedList
        role="list"
        aria-label={t('approvals.title')}
        data-list-keys
        tabIndex={-1}
        onKeyDown={moveRowFocus}
        className="flex flex-col outline-none"
      >
        {ordered.map((a) => (
          <BoxedListRow
            key={a.id}
            role="listitem"
            flush
            attention={a.id === flaggedId}
          >
            <QueueRow
              approval={a}
              flagged={a.id === flaggedId}
              selected={a.id === selectedId}
              onSelect={() => onSelect(a.id)}
            />
          </BoxedListRow>
        ))}
      </BoxedList>
    </TrustChrome>
  )
}

const ROW_STEP: Readonly<Record<string, number>> = {
  ArrowDown: 1,
  j: 1,
  J: 1,
  ArrowUp: -1,
  k: -1,
  K: -1,
}

/** `j`/`k` and the arrows walk the rows; Enter on one opens it, as its click does. From
 * the list itself (the shell focuses it for a `j` from the page) the open row takes focus. */
function moveRowFocus(e: KeyboardEvent<HTMLDivElement>) {
  const step = ROW_STEP[e.key]
  if (!step || e.metaKey || e.ctrlKey || e.altKey) return
  const rows = Array.from(
    e.currentTarget.querySelectorAll<HTMLElement>('[data-approval-row]'),
  )
  if (rows.length === 0) return
  e.preventDefault()
  const at = rows.indexOf(document.activeElement as HTMLElement)
  const next =
    at < 0
      ? Math.max(
          rows.findIndex((r) => r.getAttribute('aria-current') === 'true'),
          0,
        )
      : Math.min(Math.max(at + step, 0), rows.length - 1)
  rows[next].focus()
}

function QueueRow({
  approval,
  flagged,
  selected,
  onSelect,
}: {
  approval: ApprovalDTO
  flagged: boolean
  selected: boolean
  onSelect: () => void
}) {
  const { t } = useTranslation('governance')
  const session = useApprovalSession(approval)
  return (
    <button
      type="button"
      data-approval-row
      data-flagged={flagged ? 'true' : undefined}
      aria-current={selected ? 'true' : undefined}
      onClick={onSelect}
      className={cn(
        'flex w-full min-w-0 flex-col gap-1.5 px-3 py-2.5 text-left outline-none transition-colors',
        'focus-ring',
        selected ? 'bg-active' : 'hover:bg-hover',
      )}
    >
      {flagged ? <span className="sr-only">{t('queue.needsYou')}</span> : null}
      <span className="flex min-w-0 flex-wrap items-baseline gap-2 text-caption text-text-2">
        <span className="min-w-0 truncate font-medium text-foreground">
          <AskedByName approval={approval} />
        </span>
        <span className="ml-auto flex shrink-0 items-baseline gap-2">
          <RiskTag tier={approval.risk_tier} />
          {approval.created_at ? (
            <RelTimeLabel ts={approval.created_at} />
          ) : null}
          <span className="font-mono tabular-nums">
            {t('approvals.progressOf', {
              approved: approval.approve_count,
              required: approval.required_approvals,
            })}
          </span>
        </span>
      </span>
      <ApprovalRequestCell approval={approval} className="w-full max-w-full" />
      <ApprovalWhy approval={approval} reaches={session.reaches} />
      <RowState approval={approval} />
    </button>
  )
}

/** The risk tier the engine derived for the request, in words; critical and high carry
 * their tone. */
function RiskTag({ tier }: { tier?: string }) {
  const { t } = useTranslation('governance')
  if (!tier) return null
  const variant =
    tier === 'critical' ? 'danger' : tier === 'high' ? 'warning' : 'neutral'
  return (
    <Badge variant={variant}>
      {t(`agentRisk.tier.${tier}`, { defaultValue: tier })}
    </Badge>
  )
}

/** Status, escalation and time, on one line; nothing for a plain waiting request with no
 * expiry, so a calm row stays calm. */
function RowState({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  const pending = approval.status === 'pending'
  const expiredAt =
    approval.status === 'expired' ? approval.decided_at : undefined
  if (pending && !approval.escalated && !approval.expires_at) return null
  return (
    <span className="flex min-w-0 flex-wrap items-center gap-1.5 text-caption text-text-2">
      {pending ? null : <ApprovalStatusWord approval={approval} />}
      {approval.reject_count > 0 ? (
        <span className="text-danger">
          {t('approvals.rejectedCount', { count: approval.reject_count })}
        </span>
      ) : null}
      {approval.escalated ? <EscalatedBadge approval={approval} /> : null}
      {/* An expired request says so with the time the engine stored (acceptance: a no-expiry
          policy has no expires_at, but the bounded wait still ends it). */}
      {expiredAt ? (
        <span title={formatDateTime(expiredAt)}>
          {t('approvals.expiredAt', { time: formatShortDateTime(expiredAt) })}
        </span>
      ) : pending && approval.expires_at ? (
        <span>
          {t('approvals.expires')} <RelTimeLabel ts={approval.expires_at} />
        </span>
      ) : null}
    </span>
  )
}

/** An escalated request, and the group that was asked to decide it where one was. */
export function EscalatedBadge({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  const group = approval.escalated_to
  return (
    <Badge
      variant="warning"
      className="max-w-full"
      title={t('approvals.escalatedHint')}
    >
      <span className="truncate">
        {group
          ? t('approvals.escalatedTo', { group })
          : t('approvals.escalatedBadge')}
      </span>
    </Badge>
  )
}

/** The state of a request, as the engine reads it. An approved one also says whether its
 * grant was spent (`consumed`): that is all the console knows of its use. */
export function ApprovalStatusWord({ approval }: { approval: ApprovalDTO }) {
  const { t } = useTranslation('governance')
  if (approval.closed_by_restart)
    return <StatusChip tone="neutral">{t('status.closedByRestart')}</StatusChip>
  if (approval.status !== 'approved')
    return <StatusBadge status={approval.status} />
  return (
    <StatusChip tone="ok">
      {approval.consumed
        ? t('status.approvedUsed')
        : t('status.approvedNotUsed')}
    </StatusChip>
  )
}
