// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { formatDuration, splitDuration, toSeconds } from './duration'

// A duration is entered and shown in the unit a person thinks in: the largest
// of seconds, minutes, hours and days that divides it evenly.
describe('durations in human units', () => {
  it.each([
    [0, { amount: 0, unit: 'minute' }],
    [1, { amount: 1, unit: 'second' }],
    [60, { amount: 1, unit: 'minute' }],
    [90, { amount: 90, unit: 'second' }],
    [600, { amount: 10, unit: 'minute' }],
    [3600, { amount: 1, unit: 'hour' }],
    [5400, { amount: 90, unit: 'minute' }],
    [86400, { amount: 1, unit: 'day' }],
    [2592000, { amount: 30, unit: 'day' }],
  ] as const)('splits %i seconds', (seconds, want) => {
    expect(splitDuration(seconds)).toEqual(want)
  })

  it('converts back to seconds', () => {
    expect(toSeconds(10, 'minute')).toBe(600)
    expect(toSeconds(2, 'hour')).toBe(7200)
    expect(toSeconds(1, 'day')).toBe(86400)
    expect(toSeconds(45, 'second')).toBe(45)
  })

  it('says the duration in the reader’s language', () => {
    expect(formatDuration(600, 'en')).toBe('10 minutes')
    expect(formatDuration(3600, 'en')).toBe('1 hour')
    expect(formatDuration(600, 'es')).toBe('10 minutos')
    expect(formatDuration(3600, 'de')).toBe('1 Stunde')
  })
})
