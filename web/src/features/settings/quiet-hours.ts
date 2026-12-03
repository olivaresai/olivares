// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useUiState } from '@/features/console/use-ui-state'
import type { QuietHours } from '@/features/saved-views/types'

export type { QuietHours }

const EVERY_DAY = [0, 1, 2, 3, 4, 5, 6]

/** Until a person saves theirs: off, at night every day, in this zone. */
export function defaultQuietHours(): QuietHours {
  return {
    enabled: false,
    start: '22:00',
    end: '07:00',
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    days: [...EVERY_DAY],
  }
}

const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
const minutes = (clock: string) =>
  Number(clock.slice(0, 2)) * 60 + Number(clock.slice(3, 5))

/**
 * Whether `now` falls inside the person's quiet hours, by the engine's rule
 * (modules/consoleviews/ui_state.go, quietHours.at): read in their time zone,
 * the window belongs to the day it starts on and ends before its end minute,
 * and a start equal to its end is the whole day. A zone this browser does not
 * know holds nothing.
 */
export function quietAt(quiet: QuietHours | undefined, now: Date): boolean {
  if (!quiet?.enabled) return false
  let parts: Intl.DateTimeFormatPart[]
  try {
    parts = new Intl.DateTimeFormat('en-US', {
      timeZone: quiet.time_zone,
      weekday: 'short',
      hour: '2-digit',
      minute: '2-digit',
      hourCycle: 'h23',
    }).formatToParts(now)
  } catch {
    return false
  }
  const part = (type: string) => parts.find((p) => p.type === type)?.value
  const today = WEEKDAYS.indexOf(part('weekday') ?? '')
  const minute = Number(part('hour')) * 60 + Number(part('minute'))
  const start = minutes(quiet.start)
  const end = minutes(quiet.end)
  const on = (day: number) => quiet.days.includes(day)
  if (start < end) return on(today) && minute >= start && minute < end
  return (on(today) && minute >= start) || (on((today + 6) % 7) && minute < end)
}

/** The person's saved quiet hours in this tenant, or none. */
export function useQuietHours(): QuietHours | undefined {
  return useUiState().query.data?.quiet_hours
}
