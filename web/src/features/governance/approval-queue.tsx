// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LIST OF REQUESTS. Each request is one item: its row, and under the row, while it is
// open, the whole request with its answers. Up to five that wait are open at once; from the
// sixth they fold to a row that says who asks, what will run, the rule that asked and what
// it reaches, and the one picked opens in place. One row carries the needs-you tint: the
// first request still waiting that THIS person may decide. Selecting a row is a tone step
// and nothing else, so the tint never follows the selection: the flag says what needs you,
// the tone says what you read.
import {
  useLayoutEffect,
  useRef,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { formatDateTime, formatShortDateTime } from '@/lib/format'
import { Badge } from '@/components/ui/badge'
import { BoxedList, BoxedListRow } from '@/components/ui/boxed-list'
import { StatusBadge } from '@/components/data/badges'
import { StatusChip } from '@/components/ui/status-chip'
import { TrustChrome } from '@/components/ui/trust-chrome'
import { isTypingTarget } from '@/lib/keybindings/model'
import { cn } from '@/lib/utils'
import { RelTimeLabel } from '@/features/shared'
import {
  approvalHead,
  ApprovalRequestCell,
  ApprovalWhy,
  AskedByName,
  FLAG_ARM_MS,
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

/** How many waiting requests show whole. From the next one on, they are rows that open. */
export const WHOLE_REQUESTS = 5

export function ApprovalQueue({
  items,
  flaggedId,
  selectedId,
  whole = false,
  label,
  onSelect,
  children,
}: {
  items: readonly ApprovalDTO[]
  flaggedId: string | undefined
  /** The request on screen: the one that leads, with the orange button and the keys. */
  selectedId: string | undefined
  /** Every request is open; otherwise the selected one only. */
  whole?: boolean
  /** The list's name; the queue's own by default. */
  label?: string
  /** `place` is a request the person chose to read, so Back returns to the one before;
   * without it the keyboard only moved into another open request. */
  onSelect: (id: string, place: boolean) => void
  /** The open request, under its row. */
  children: (approval: ApprovalDTO, lead: boolean) => ReactNode
}) {
  const { t } = useTranslation('governance')
  const settling = useSettling(items.map((a) => a.id).join(' '))
  // The shared boxed list: one group on the card surface, hairlines between rows
  // only, and the request that waits for this person on the needs-you tint, which its
  // flag says in words too. The open request under a row is on the plain surface, with no
  // card of its own.
  return (
    <TrustChrome>
      <BoxedList
        role="list"
        aria-label={label ?? t('approvals.title')}
        data-list-keys
        tabIndex={-1}
        onKeyDown={moveRowFocus}
        onClickCapture={settling}
        className="flex flex-col outline-none"
      >
        {items.map((a) => {
          const lead = a.id === selectedId
          const open = whole || lead
          return (
            <BoxedListRow
              key={a.id}
              role="listitem"
              flush
              attention={a.id === flaggedId}
            >
              <QueueRow
                approval={a}
                flagged={a.id === flaggedId}
                selected={lead}
                open={open}
                foldable={!whole}
                onSelect={() => onSelect(a.id, true)}
              />
              {open ? (
                <div
                  className="bg-surface"
                  // The keys act on the request that leads, so the one the person moves
                  // into is the one that leads: `A` never approves the request above the
                  // one they are in.
                  onFocusCapture={
                    lead ? undefined : () => onSelect(a.id, false)
                  }
                >
                  {children(a, lead)}
                </div>
              ) : null}
            </BoxedListRow>
          )
        })}
      </BoxedList>
    </TrustChrome>
  )
}

/** A click is dropped for a moment after the list changed under the pointer: the poll can
 * bring another request, with its Approve, to where the hand was already going. */
function useSettling(order: string) {
  const seen = useRef(order)
  const changedAt = useRef(0)
  useLayoutEffect(() => {
    if (seen.current === order) return
    seen.current = order
    changedAt.current = Date.now()
  }, [order])
  return (e: MouseEvent<HTMLDivElement>) => {
    if (
      Date.now() - changedAt.current >= FLAG_ARM_MS ||
      // A dialog a request opened is not in the list: nothing moved in it.
      !e.currentTarget.contains(e.target as Node)
    )
      return
    e.preventDefault()
    e.stopPropagation()
  }
}

/** The order of the list: the flagged request leads, the others keep the engine's order. */
export function flaggedFirst(
  items: readonly ApprovalDTO[],
  flaggedId: string | undefined,
): ApprovalDTO[] {
  return [
    ...items.filter((a) => a.id === flaggedId),
    ...items.filter((a) => a.id !== flaggedId),
  ]
}

const ROW_STEP: Readonly<Record<string, number>> = {
  ArrowDown: 1,
  j: 1,
  J: 1,
  ArrowUp: -1,
  k: -1,
  K: -1,
}

/** A control that answers letters and arrows itself. */
const OWN_KEYS = '[role="combobox"],[role="listbox"],[role="menu"]'

/** `j`/`k` and the arrows walk the rows, from a row or from inside its open request; Enter
 * on one opens it, as its click does. From the list itself (the shell focuses it for a `j`
 * from the page) the open row takes focus. Never from a field, nor from a dialog a request
 * opened: its keys reach this list through React and are not the list's. */
function moveRowFocus(e: KeyboardEvent<HTMLDivElement>) {
  const step = ROW_STEP[e.key]
  if (!step || e.metaKey || e.ctrlKey || e.altKey) return
  const target = e.target as HTMLElement
  if (
    !e.currentTarget.contains(target) ||
    isTypingTarget(target) ||
    target.closest(OWN_KEYS)
  )
    return
  const rows = Array.from(
    e.currentTarget.querySelectorAll<HTMLElement>('[data-approval-row]'),
  )
  if (rows.length === 0) return
  e.preventDefault()
  const at = rows.findIndex((r) =>
    r.closest('[role="listitem"]')?.contains(document.activeElement),
  )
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
  open,
  foldable,
  onSelect,
}: {
  approval: ApprovalDTO
  flagged: boolean
  selected: boolean
  open: boolean
  foldable: boolean
  onSelect: () => void
}) {
  const { t } = useTranslation('governance')
  const session = useApprovalSession(approval)
  // Open, the request under the row says the rest: the row keeps its name, its risk and
  // its age, and what it says of itself is not said twice.
  const head = open ? approvalHead(approval, session.name) : ''
  return (
    <button
      type="button"
      data-approval-row
      data-flagged={flagged ? 'true' : undefined}
      aria-current={selected ? 'true' : undefined}
      aria-expanded={foldable ? open : undefined}
      onClick={onSelect}
      className={cn(
        'flex w-full min-w-0 flex-col gap-1.5 px-4 py-2.5 text-left outline-none transition-colors',
        'focus-ring',
        selected ? 'bg-active' : 'hover:bg-hover',
      )}
    >
      {flagged ? <span className="sr-only">{t('queue.needsYou')}</span> : null}
      <span className="flex min-w-0 flex-wrap items-baseline gap-2 text-caption text-text-2">
        <span className="min-w-0 truncate font-medium text-foreground">
          {head || <AskedByName approval={approval} />}
        </span>
        <span className="ml-auto flex shrink-0 items-baseline gap-2">
          <RiskTag tier={approval.risk_tier} />
          {approval.created_at ? (
            <RelTimeLabel ts={approval.created_at} />
          ) : null}
          {open ? null : (
            <span className="font-mono tabular-nums">
              {t('approvals.progressOf', {
                approved: approval.approve_count,
                required: approval.required_approvals,
              })}
            </span>
          )}
        </span>
      </span>
      {open ? null : (
        <>
          <ApprovalRequestCell
            approval={approval}
            className="w-full max-w-full"
          />
          <ApprovalWhy approval={approval} reaches={session.reaches} />
          <RequestState approval={approval} />
        </>
      )}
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
 * expiry, so a calm row stays calm. The open request says when it expires among its facts,
 * so its line leaves that out. */
export function RequestState({
  approval,
  open = false,
}: {
  approval: ApprovalDTO
  open?: boolean
}) {
  const { t } = useTranslation('governance')
  const pending = approval.status === 'pending'
  const expiredAt =
    approval.status === 'expired' ? approval.decided_at : undefined
  const expiresAt = pending && !open ? approval.expires_at : undefined
  if (
    pending &&
    !approval.escalated &&
    !expiresAt &&
    approval.reject_count === 0
  )
    return null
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
      ) : expiresAt ? (
        <span>
          {t('approvals.expires')} <RelTimeLabel ts={expiresAt} />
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
