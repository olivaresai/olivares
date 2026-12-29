// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE STRIP AT THE TOP OF THE LIST: "2 need you", "5 working", "$14 today", each with the look
// of the Cockpit's filters; on Overview, one line of the same words.
//
// Each part is a link. Need you and working narrow the list to their section (`?show=`,
// a second press shows the whole list again); the cost opens Usage. A part with nothing to
// say is left out, and with nothing at all there is no strip. The cost is what today's
// sessions reported; one that reported none is left out of it, never counted as $0, and
// with none reported there is no cost part. It is told only where Usage opens for the
// person (`usagePath`): money follows the capability, whatever cost a caller hands in.
// Overview shows the same strip with what failed today, its filters opening Sessions.
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'
import { formatMicroUsd } from '@/lib/format'
import { cn } from '@/lib/utils'
import { PANE_PARAM, SHOW_PARAM, type StripFilter } from './session-address'
import './i18n'

const PART =
  'rounded-sm outline-none hover:text-text hover:underline focus-ring'
/** A filter of this list, in the look of the Cockpit's: a quiet control that holds the neutral
 * fill while it narrows the list. The figure in it is the count, so no tile repeats it. */
const FILTER =
  'inline-flex min-h-7 items-center rounded-ctl border border-line px-2.5 font-medium whitespace-nowrap outline-none transition-colors hover:bg-hover hover:text-text data-[current]:border-line-strong data-[current]:bg-active data-[current]:text-text focus-ring max-[760px]:min-h-11'

export function SessionStrip({
  needYou,
  running,
  failed = null,
  costMicroUsd,
  usagePath,
  listPath,
  show,
  toList = false,
  needYouLinked = true,
  className,
}: {
  /** Needs you: the count its section prints; null when that count is not known. */
  needYou: number | null
  /** False where the list does not hold the count's rows (Overview, which counts approvals
   *  too): the part is then plain text, not a link to the list. */
  needYouLinked?: boolean
  /** Sessions in the Working section; null when the run half was not read. */
  running: number | null
  /** Sessions that failed today (Overview); null when not said. */
  failed?: number | null
  /** What today's sessions reported they cost; null when none did, and 0 is left out. */
  costMicroUsd: number | null
  /** The Usage page where it opens for the person (`useUsagePath`); null, no cost. */
  usagePath: string | null
  /** Another page's strip (Overview): need you and running open this list narrowed to
   *  their section; null, the person may not open it and they are plain text. */
  listPath?: string | null
  /** The section the list is narrowed to now (`?show=`, decoded by the view). */
  show?: StripFilter
  /** The list is not on screen (a phone in a conversation): a filter also brings it. */
  toList?: boolean
  className?: string
}) {
  const { t } = useTranslation('sessions')

  const filter = (section: StripFilter, text: string) => {
    const tone = section === 'attention' && 'text-warning'
    if (listPath === null) return <span className={cn(tone)}>{text}</span>
    if (listPath)
      return (
        <Link
          to={listPath as never}
          search={{ [SHOW_PARAM]: section } as never}
          className={cn(PART, tone)}
        >
          {text}
        </Link>
      )
    const on = show === section
    return (
      <Link
        to="."
        search={
          ((prev: Record<string, unknown>) => ({
            ...prev,
            [SHOW_PARAM]: on ? undefined : section,
            ...(toList ? { [PANE_PARAM]: 'rail' } : {}),
          })) as never
        }
        // The router calls a link active when the URL holds every key it sets, and the
        // link that clears `show` would read as the page; `show` must match, unset or not.
        activeOptions={{ explicitUndefined: true }}
        aria-current={on ? 'true' : undefined}
        data-current={on ? '' : undefined}
        className={cn(FILTER, tone)}
      >
        {text}
      </Link>
    )
  }

  const cost = costMicroUsd
    ? t('strip.costToday', { amount: formatMicroUsd(costMicroUsd) })
    : null
  const parts = [
    needYou ? (
      needYouLinked ? (
        filter('attention', t('strip.needYou', { count: needYou }))
      ) : (
        <span className="text-warning">
          {t('strip.needYou', { count: needYou })}
        </span>
      )
    ) : null,
    running ? filter('active', t('strip.running', { count: running })) : null,
    failed ? (
      <span className="text-bad">
        {t('strip.failedToday', { count: failed })}
      </span>
    ) : null,
    cost && usagePath ? (
      <Link to={usagePath as never} className={PART}>
        {cost}
      </Link>
    ) : null,
  ].filter(Boolean)
  if (parts.length === 0) return null
  // On this list the parts are its filters, side by side; on another page, a line of links.
  const filters = listPath === undefined

  return (
    <nav
      aria-label={t('strip.label')}
      aria-live="polite"
      data-testid="sessions-strip"
      className={cn(
        'min-w-0 px-3 pt-1 pb-2 text-caption tabular-nums text-text-2',
        filters ? 'flex flex-wrap items-center gap-2' : 'truncate',
        className,
      )}
    >
      {parts.map((part, i) => (
        <span key={i}>
          {i > 0 && !filters ? <span aria-hidden="true"> · </span> : null}
          {part}
        </span>
      ))}
    </nav>
  )
}
