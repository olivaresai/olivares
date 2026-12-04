// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { defaultQuietHours, quietAt, type QuietHours } from './quiet-hours'

const EVERY_DAY = [0, 1, 2, 3, 4, 5, 6]
const hours = (
  start: string,
  end: string,
  time_zone: string,
  days: number[],
  enabled = true,
): QuietHours => ({ enabled, start, end, time_zone, days })

/** A wall-clock time in Madrid in November 2026 (CET, UTC+1). 2026-11-13 is a Friday. */
const madrid = (day: number, hour: number, minute: number) =>
  new Date(
    `2026-11-${String(day).padStart(2, '0')}T${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}:00+01:00`,
  )

// The same table as the engine's TestQuietHoursHoldBrowserNotifications
// (modules/consoleviews/quiet_hours_test.go): the console marks a notice by the rule the
// engine holds a push by.
describe('quietAt', () => {
  const fridayNight = hours('22:00', '07:00', 'Europe/Madrid', [5])
  const sameDay = hours('13:00', '14:00', 'Europe/Madrid', EVERY_DAY)
  const weekend = hours('00:00', '00:00', 'Europe/Madrid', [0, 6])
  const newYork = hours('22:00', '07:00', 'America/New_York', EVERY_DAY)
  it.each([
    ['Friday before the window', fridayNight, madrid(13, 21, 59), false],
    ['Friday at the start', fridayNight, madrid(13, 22, 0), true],
    ['Friday night', fridayNight, madrid(13, 23, 30), true],
    ['Saturday early, Friday window', fridayNight, madrid(14, 3, 0), true],
    ['Saturday at the end minute', fridayNight, madrid(14, 7, 0), false],
    ['Saturday night, not chosen', fridayNight, madrid(14, 23, 30), false],
    ['Sunday early, after Saturday', fridayNight, madrid(15, 3, 0), false],
    ['inside a same-day window', sameDay, madrid(16, 13, 30), true],
    ['after a same-day window', sameDay, madrid(16, 14, 0), false],
    ['a whole Sunday', weekend, madrid(15, 12, 0), true],
    ['a Monday after a whole Sunday', weekend, madrid(16, 0, 0), false],
    ['read in the person own time zone', newYork, madrid(13, 23, 30), false],
    ['New York night', newYork, madrid(14, 5, 0), true],
  ] as const)('%s', (_name, quiet, now, want) => {
    expect(quietAt(quiet, now)).toBe(want)
  })

  // Madrid skips 02:00-03:00 on 2026-03-29 and repeats 02:00-03:00 on
  // 2026-10-25. The window is read on the wall clock: a skipped hour is never
  // quiet, a repeated one is quiet twice.
  const changeover = hours('01:30', '02:30', 'Europe/Madrid', EVERY_DAY)
  it.each([
    ['spring, 01:45 CET', '2026-03-29T00:45:00Z', true],
    ['spring, 03:15 CEST', '2026-03-29T01:15:00Z', false],
    ['autumn, first 02:15 (CEST)', '2026-10-25T00:15:00Z', true],
    ['autumn, second 02:15 (CET)', '2026-10-25T01:15:00Z', true],
    ['autumn, 02:45 CET', '2026-10-25T01:45:00Z', false],
  ] as const)('daylight saving changeover: %s', (_name, instant, want) => {
    expect(quietAt(changeover, new Date(instant))).toBe(want)
  })

  it('is never quiet when turned off, absent, or in a time zone this browser does not know', () => {
    const always = hours('00:00', '00:00', 'Europe/Madrid', EVERY_DAY)
    expect(quietAt(always, madrid(13, 23, 30))).toBe(true)
    expect(quietAt({ ...always, enabled: false }, madrid(13, 23, 30))).toBe(
      false,
    )
    expect(quietAt(undefined, madrid(13, 23, 30))).toBe(false)
    expect(
      quietAt({ ...always, time_zone: 'Mars/Olympus' }, madrid(13, 23, 30)),
    ).toBe(false)
  })
})

it('starts off, at night on every day, in this browser time zone', () => {
  expect(defaultQuietHours()).toEqual({
    enabled: false,
    start: '22:00',
    end: '07:00',
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    days: EVERY_DAY,
  })
})
