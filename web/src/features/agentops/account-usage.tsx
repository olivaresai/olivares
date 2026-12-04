// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The usage an account's tool reported, said the same way wherever the console names the
// account: its share of the week and of five hours, with when each resets (its title, and
// read aloud), its burn-rate pace against the elapsed fraction of an active window, a window
// at 100 % marked with when it resets, and nothing (never 0 %) when the tool reported none.
// Every window by its own name, with credits, pace and reset times, is the account's detail:
// on Usage, and in the account's sheet on AI tools.
import { Fragment } from 'react'
import { useTranslation } from 'react-i18next'
import { Meter } from '@/components/ui/meter'
import type { ProviderSnapshot } from '@/features/agent-tools/api'
import { useProfileList } from '@/features/agent-tools/use-profiles'
import { formatDateTime } from '@/lib/format'
import { cn } from '@/lib/utils'
import './i18n'
import type { ProviderAccountUsage } from '@/lib/api/sessions/types'

/** The two windows with local names, shown first in the detail; other rows use the tool's label. */
const NAMED = [
  { window: 'five_hour', key: 'fiveHour' },
  { window: 'seven_day', key: 'week' },
] as const

/** The windows an account is judged by, the week first: its share of each is what every
 * place that names the account says. */
const SHARES = [
  { window: 'seven_day', key: 'shareOfWeek' },
  { window: 'five_hour', key: 'shareOfFiveHours' },
] as const

/** The engine's own labels for its two plan windows, for a reading that carries only the
 * label (the provider snapshot), and its label for a per-model weekly cap
 * ("Weekly (<model>)", agenttoolsapi/providers_probe.go). */
const ENGINE_LABELS: Record<string, string> = {
  '5-hour': 'five_hour',
  Weekly: 'seven_day',
}
const MODEL_WEEK = /^Weekly \((.+)\)$/

const FIVE_HOUR_MS = 5 * 60 * 60 * 1000
const SEVEN_DAY_MS = 7 * 24 * 60 * 60 * 1000

const PACE_KEYS: Record<
  Exclude<NonNullable<ProviderAccountUsage['pace']>, 'unknown'>,
  'underPace' | 'onTrack' | 'aheadOfPace' | 'atLimit'
> = {
  under_pace: 'underPace',
  on_track: 'onTrack',
  ahead_of_pace: 'aheadOfPace',
  at_limit: 'atLimit',
}

export interface ComputedWindowPace {
  status: Exclude<NonNullable<ProviderAccountUsage['pace']>, 'unknown'>
  elapsedPercent?: number
  burnRate?: number
}

function windowDurationMs(u: {
  window?: string
  label?: string
}): number | undefined {
  const id = u.window ?? (u.label ? ENGINE_LABELS[u.label] : undefined)
  if (id === 'five_hour' || u.label === '5-hour') return FIVE_HOUR_MS
  if (
    id === 'seven_day' ||
    id?.startsWith('seven_day:') ||
    u.label === 'Weekly' ||
    (u.label ? MODEL_WEEK.test(u.label) : false)
  ) {
    return SEVEN_DAY_MS
  }
  return undefined
}

/** Computes burn-rate pace against the elapsed fraction of an active 5-hour or weekly window.
 * Returns undefined when the window has no active reset horizon inside its natural duration
 * (unless an explicit non-unknown pace was supplied on `u`). */
export function windowPace(
  u: ProviderAccountUsage,
  nowMs: number = Date.now(),
): ComputedWindowPace | undefined {
  if (u.credit) return undefined
  const util = u.utilization
  if (util === undefined || !Number.isFinite(util)) return undefined

  const dur = windowDurationMs(u)
  let elapsedPercent = u.elapsed_percent
  let burnRate: number | undefined

  if (dur !== undefined && u.resets_at) {
    const resetMs = Date.parse(u.resets_at)
    if (!Number.isNaN(resetMs)) {
      const remaining = resetMs - nowMs
      if (remaining > 0 && remaining <= dur) {
        const elapsed = dur - remaining
        elapsedPercent = Math.round((elapsed / dur) * 1000) / 10
        burnRate = Math.round((util / Math.max(elapsedPercent, 1)) * 100) / 100
      }
    }
  }

  if (u.pace && u.pace !== 'unknown') {
    return { status: u.pace, elapsedPercent, burnRate }
  }
  if (elapsedPercent === undefined) return undefined
  if (util >= 100) {
    return { status: 'at_limit', elapsedPercent, burnRate }
  }
  const delta = util - elapsedPercent
  if (delta >= 10) {
    return { status: 'ahead_of_pace', elapsedPercent, burnRate }
  }
  if (delta <= -10) {
    return { status: 'under_pace', elapsedPercent, burnRate }
  }
  return { status: 'on_track', elapsedPercent, burnRate }
}

/** A provider snapshot's limits in an account's shape: the snapshot names a window by the
 * engine's label alone. */
export function snapshotUsage(s: ProviderSnapshot): ProviderAccountUsage[] {
  return s.limits.map((l) => ({
    window: ENGINE_LABELS[l.label] ?? l.label,
    label: l.label,
    utilization: l.percent,
    resets_at: l.resets_at,
    observed_at: s.checked_at,
  }))
}

/** A usage window in the console's language: "Semanal", or "Solo Fable" for a weekly cap
 * of one model. A window the console has no word for keeps the tool's own label. */
export function useWindowName(): (u: {
  window?: string
  label?: string
}) => string {
  const { t } = useTranslation('agentops')
  return ({ window, label = '' }) => {
    const id = window ?? ENGINE_LABELS[label]
    const key = NAMED.find((n) => n.window === id)?.key
    if (key) return t(`usage.${key}`)
    const model = MODEL_WEEK.exec(label)?.[1]
    if (model) return t('usage.weekModel', { model })
    return label || window || ''
  }
}

/** A percent that says 100 only when the window is at its limit. */
const shownPercent = (utilization: number) =>
  utilization >= 100 ? 100 : Math.min(99, Math.max(0, Math.round(utilization)))

/** The windows still in force. One whose reset time has passed is the tool's reading from
 * before the reset, so it is unknown now, not a figure and not a limit. */
const inForce = (usage: readonly ProviderAccountUsage[] | undefined) =>
  usage?.filter((u) => !u.resets_at || !(Date.parse(u.resets_at) <= Date.now()))

/** A window in force with the figure the tool gave: a percent or a credit balance. */
type Figure = {
  usage: ProviderAccountUsage
  percent?: number
  balance?: string
  warning: boolean
}

/** The windows in force the tool gave a figure for; one without is unknown, never 0. */
function figures(usage: readonly ProviderAccountUsage[] | undefined): Figure[] {
  return (inForce(usage) ?? []).flatMap((u): Figure[] => {
    if (u.credit) {
      const balance = u.credit.unlimited ? '∞' : u.credit.balance
      return balance === undefined
        ? []
        : [{ usage: u, balance, warning: false }]
    }
    if (u.utilization === undefined || !Number.isFinite(u.utilization))
      return []
    return [
      {
        usage: u,
        percent: shownPercent(u.utilization),
        warning: u.utilization >= 80,
      },
    ]
  })
}

/** Whether any window still in force has a figure: what `UsageWindows` shows. */
export const hasFigures = (
  usage: readonly ProviderAccountUsage[] | undefined,
) => figures(usage).length > 0

/** The account's share of the week and of five hours, the week first; a window the tool
 * did not report is left out. */
export function sharesOf(usage: readonly ProviderAccountUsage[] | undefined) {
  const all = figures(usage)
  return SHARES.flatMap(({ window, key }) => {
    const f = all.find((f) => f.usage.window === window)
    return f?.percent === undefined
      ? []
      : [{ key, percent: f.percent, warning: f.warning, usage: f.usage }]
  })
}

/** The first window at 100 % or more (a per-model window counts), else undefined. */
export function limitReached(
  usage: readonly ProviderAccountUsage[] | undefined,
): ProviderAccountUsage | undefined {
  return inForce(usage)?.find(
    (u) => u.utilization !== undefined && u.utilization >= 100,
  )
}

/** Compact pace indicator for one quota window (on-track, ahead-of-pace, under-pace, at-limit). */
export function UsagePace({
  usage,
  nowMs,
  className,
}: {
  usage: ProviderAccountUsage
  nowMs?: number
  className?: string
}) {
  const { t } = useTranslation('agentops')
  const pace = windowPace(usage, nowMs)
  if (!pace) return null
  const label = t(`usage.pace.${PACE_KEYS[pace.status]}`)
  const hot = pace.status === 'ahead_of_pace' || pace.status === 'at_limit'
  return (
    <span
      data-testid="usage-pace"
      data-pace={pace.status}
      className={cn(
        'text-caption',
        hot ? 'text-warning' : 'text-text-3',
        className,
      )}
    >
      {label}
    </span>
  )
}

/** "29% of the week · 17% of 5 hours". With `showUnknown` an account that reported nothing
 * says so; otherwise it says nothing. */
export function AccountUsage({
  usage,
  showUnknown = false,
  showPace = false,
  className,
}: {
  usage: readonly ProviderAccountUsage[] | undefined
  showUnknown?: boolean
  showPace?: boolean
  className?: string
}) {
  const { t, i18n } = useTranslation('agentops')
  const windowName = useWindowName()
  const shares = sharesOf(usage)
  if (shares.length === 0)
    return showUnknown && figures(usage).length === 0 ? (
      <span className={cn('text-caption text-text-2', className)}>
        {t('usage.unknown')}
      </span>
    ) : null
  // When each window shown resets (U7, V11): the line's title, and read after it.
  const resets = SHARES.flatMap(({ window }) => {
    const u = inForce(usage)?.find((w) => w.window === window)
    return u?.resets_at && !Number.isNaN(Date.parse(u.resets_at))
      ? [
          t('usage.windowResets', {
            window: windowName(u),
            when: formatDateTime(u.resets_at, i18n.language),
          }),
        ]
      : []
  }).join(' · ')
  return (
    <span
      data-testid="account-usage"
      title={resets || undefined}
      className={cn('text-caption tabular-nums text-text-2', className)}
    >
      {shares.map((s, i) => (
        <Fragment key={s.key}>
          {i > 0 ? ' · ' : null}
          <span className={s.warning ? 'text-warning' : undefined}>
            {t(`usage.${s.key}`, { percent: s.percent })}
          </span>
          {showPace && windowPace(s.usage) ? (
            <>
              {' ('}
              <UsagePace usage={s.usage} />
              {')'}
            </>
          ) : null}
        </Fragment>
      ))}
      {resets ? <span className="sr-only">. {resets}</span> : null}
    </span>
  )
}

/** Every window the account's tool reported, by name, with its figure, burn-rate pace and
 * when it resets: the account's detail on Usage, the one place a window's own name is shown. */
export function UsageWindows({
  usage,
  className,
}: {
  usage: readonly ProviderAccountUsage[] | undefined
  className?: string
}) {
  const { t, i18n } = useTranslation('agentops')
  const windowName = useWindowName()
  const all = figures(usage)
  if (all.length === 0) return null
  const ordered = [
    ...NAMED.flatMap(({ window }) =>
      all.filter((f) => f.usage.window === window),
    ),
    ...all.filter((f) => !NAMED.some((n) => n.window === f.usage.window)),
  ]
  return (
    <ul
      className={cn(
        'flex flex-col gap-1 text-caption tabular-nums text-text-2',
        className,
      )}
    >
      {ordered.map(({ usage: u, percent, balance, warning }, i) => {
        const name = windowName(u)
        const resets =
          u.resets_at && !Number.isNaN(Date.parse(u.resets_at))
            ? u.resets_at
            : undefined
        const pace = windowPace(u)
        return (
          <li
            key={`${u.window}:${i}`}
            className="flex flex-wrap justify-between gap-x-3"
          >
            <span className={warning ? 'text-warning' : undefined}>
              {balance === undefined
                ? t('usage.percent', { window: name, percent })
                : `${name} ${balance}`}
              {pace ? (
                <>
                  {' · '}
                  <UsagePace usage={u} />
                </>
              ) : null}
            </span>
            {resets ? (
              <time dateTime={resets} className="text-text-3">
                {t('usage.resets', {
                  when: formatDateTime(resets, i18n.language),
                })}
              </time>
            ) : null}
          </li>
        )
      })}
    </ul>
  )
}

/** One short bar per account: the larger of its two shares, 0-100. */
export function UsageMeter({
  usage,
}: {
  usage: readonly ProviderAccountUsage[] | undefined
}) {
  const shares = sharesOf(usage)
  if (shares.length === 0) return null
  // The figures beside it say the same in words; the bar, unlabelled, is for the eye.
  return (
    <Meter
      value={Math.max(...shares.map((s) => s.percent))}
      warn={shares.some((s) => s.warning)}
      over={shares.some((s) => s.percent >= 100)}
      className="ms-2 me-1.5 w-10"
    />
  )
}

/** One named meter per window an account is judged by, five hours first and then the week:
 * each bar is its own window's figure, amber from 80 % and over the limit at 100 %, with an
 * elapsed-window pace marker when the reset horizon is active. A window the tool did not
 * report, or whose reset has passed, has no bar (unknown, never 0 %). */
export function UsageMeters({
  usage,
  className,
}: {
  usage: readonly ProviderAccountUsage[] | undefined
  className?: string
}) {
  const { t } = useTranslation('agentops')
  const windowName = useWindowName()
  const all = figures(usage)
  const bars = ['five_hour', 'seven_day'].flatMap((window) => {
    const f = all.find((f) => f.usage.window === window)
    return f?.percent === undefined ? [] : [{ window, f, percent: f.percent }]
  })
  if (bars.length === 0) return null
  return (
    <span className={cn('flex flex-col gap-1.5', className)}>
      {bars.map(({ window, f, percent }) => {
        const name = windowName({ window })
        const pace = windowPace(f.usage)
        const paceLabel = pace
          ? t(`usage.pace.${PACE_KEYS[pace.status]}`)
          : undefined
        return (
          <span
            key={window}
            title={paceLabel}
            className="relative inline-flex items-center"
          >
            <Meter
              value={percent}
              warn={f.warning}
              over={percent >= 100}
              label={name}
              valueText={t('usage.percent', { window: name, percent })}
              className="w-24"
            />
            {pace?.elapsedPercent !== undefined ? (
              <span
                aria-hidden="true"
                data-testid="pace-marker"
                data-pace={pace.status}
                style={{
                  left: `${Math.min(100, Math.max(0, pace.elapsedPercent))}%`,
                }}
                className="pointer-events-none absolute top-0 bottom-0 w-px bg-text-1/60"
              />
            ) : null}
          </span>
        )
      })}
    </span>
  )
}

/** The mark before a launch: the limit reached and when it resets. A window other than the
 * week or five hours is not named here; its name is on Usage. `quiet` drops the live
 * status, for a row in a list that says it among others. */
export function AtLimit({
  usage,
  quiet = false,
  className,
}: {
  usage: readonly ProviderAccountUsage[] | undefined
  quiet?: boolean
  className?: string
}) {
  const { t, i18n } = useTranslation('agentops')
  const hit = limitReached(usage)
  if (!hit) return null
  const key =
    NAMED.find((n) => n.window === hit.window)?.key ?? ('other' as const)
  const time =
    hit.resets_at && !Number.isNaN(Date.parse(hit.resets_at))
      ? formatDateTime(hit.resets_at, i18n.language)
      : ''
  return (
    <span
      role={quiet ? undefined : 'status'}
      className={cn('text-caption font-medium text-warning', className)}
    >
      {t(`usage.limit.${key}${time ? 'Resets' : ''}`, { time })}
    </span>
  )
}

/** The usage of the account a session or a pick names, read from the account list every
 * surface shares; nothing while the list is not allowed, not read yet, or lacks it. */
export function useAccountUsageOf(
  accountRef: string | undefined,
): readonly ProviderAccountUsage[] | undefined {
  const list = useProfileList(!!accountRef)
  return list.data?.accounts.find((a) => a.account_ref === accountRef)?.usage
}
