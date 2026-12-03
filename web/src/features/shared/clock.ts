// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect, useState } from 'react'
import { usePreferencesStore } from '@/stores/preferences'

const REDUCE_QUERY = '(prefers-reduced-motion: reduce)'
// The engine's active window is about two minutes; past it the figure stops growing.
const MAX_TICK_SECONDS = 120

/**
 * The honest elapsed seconds of a live session. The engine advances
 * duration_seconds only when a new event lands, so an ACTIVE session's figure is
 * extrapolated from its last event to "now" (C2-DESIGN §3: the tabular figure
 * ticks each second). A missing, unparseable or future last_event_at leaves the
 * engine value untouched; a session that is not active never extrapolates.
 */
export function tickingDurationSeconds(
  durationSeconds: number | null | undefined,
  lastEventAt: string | null | undefined,
  nowMs: number,
): number | null | undefined {
  if (durationSeconds === null || durationSeconds === undefined)
    return durationSeconds
  if (!lastEventAt) return durationSeconds
  const last = Date.parse(lastEventAt)
  if (Number.isNaN(last) || last > nowMs) return durationSeconds
  // Capped: a stale last event never runs the figure away.
  const extra = Math.max(0, Math.floor((nowMs - last) / 1000))
  return durationSeconds + Math.min(MAX_TICK_SECONDS, extra)
}

/**
 * The live row as it reads this second: an ACTIVE session's duration_seconds ticked to
 * `nowMs` (tickingDurationSeconds); any other row comes back unchanged, as the same object.
 */
export function tickLive<
  T extends {
    cc_state: string
    duration_seconds: number
    last_event_at?: string | null
  },
>(live: T, nowMs: number): T {
  if (live.cc_state !== 'active') return live
  const seconds = tickingDurationSeconds(
    live.duration_seconds,
    live.last_event_at,
    nowMs,
  )
  return typeof seconds === 'number' && seconds !== live.duration_seconds
    ? { ...live, duration_seconds: seconds }
    : live
}

interface ClockOptions {
  /** How often the time is read again, in milliseconds (a second by default). */
  everyMs?: number
  /** A ticking figure someone watches: `?still` freezes it for captures, and the
   * reduced-motion preference (the operating system's or the console's Reduce motion
   * setting) stops it. A label that is read, not watched, leaves this off. */
  motion?: boolean
}

/**
 * THE CONSOLE'S ONE CLOCK: the time now, read again every `everyMs` while `enabled`. Each
 * start (mount, `enabled` turning on, a new cadence, motion allowed again) reads the time
 * at once, so a clock that starts late never shows the time of its mount. Only the
 * component that calls it paints again; the rest of the page does not.
 */
export function useClock(
  enabled = true,
  { everyMs = 1000, motion = false }: ClockOptions = {},
): number {
  const reduceMotion = usePreferencesStore((s) => s.reduceMotion)
  const stillForMotion = motion && reduceMotion
  const [nowMs, setNowMs] = useState(() => Date.now())

  useEffect(() => {
    if (!enabled) return
    const tick = () => setNowMs(Date.now())
    let first: number | undefined
    let id: number | undefined
    const stop = () => {
      window.clearTimeout(first)
      window.clearInterval(id)
      first = undefined
      id = undefined
    }
    // No setState in the effect body: the first reading is a timer of its own.
    const start = () => {
      if (id !== undefined) return
      first = window.setTimeout(tick, 0)
      id = window.setInterval(tick, everyMs)
    }
    if (!motion) {
      start()
      return stop
    }
    // A capture flag read at each (re)start of the clock, not view state: nothing to restore.
    // eslint-disable-next-line no-restricted-syntax
    const still = new URLSearchParams(window.location.search).has('still')
    if (still) return
    const query = window.matchMedia(REDUCE_QUERY)
    const sync = () => (stillForMotion || query.matches ? stop() : start())
    sync()
    query.addEventListener('change', sync)
    return () => {
      stop()
      query.removeEventListener('change', sync)
    }
  }, [enabled, everyMs, motion, stillForMotion])

  return nowMs
}
