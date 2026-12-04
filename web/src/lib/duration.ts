// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { localeTag } from '@/lib/i18n'

/** The units a duration is entered in, largest first, with their length in seconds. */
export const DURATION_UNITS = [
  { unit: 'day', seconds: 86400 },
  { unit: 'hour', seconds: 3600 },
  { unit: 'minute', seconds: 60 },
  { unit: 'second', seconds: 1 },
] as const
export type DurationUnit = (typeof DURATION_UNITS)[number]['unit']

/** Seconds in one of the units. */
export function unitSeconds(unit: DurationUnit): number {
  return DURATION_UNITS.find((u) => u.unit === unit)!.seconds
}

/** The duration in the largest unit that divides it evenly; zero reads as minutes. */
export function splitDuration(seconds: number): {
  amount: number
  unit: DurationUnit
} {
  if (!Number.isFinite(seconds) || seconds <= 0)
    return { amount: 0, unit: 'minute' }
  const whole = Math.round(seconds)
  const found =
    DURATION_UNITS.find((u) => whole % u.seconds === 0) ??
    DURATION_UNITS[DURATION_UNITS.length - 1]
  return { amount: whole / found.seconds, unit: found.unit }
}

export function toSeconds(amount: number, unit: DurationUnit): number {
  return amount * unitSeconds(unit)
}

/** "10 minutes", "1 hour": the duration in the reader's language, in one unit. */
export function formatDuration(seconds: number, locale: string): string {
  const { amount, unit } = splitDuration(seconds)
  return new Intl.NumberFormat(localeTag(locale), {
    style: 'unit',
    unit,
    unitDisplay: 'long',
  }).format(amount)
}

/** The name of a unit alone ("minutes"), for a unit chooser. */
export function unitName(unit: DurationUnit, locale: string): string {
  const parts = new Intl.NumberFormat(localeTag(locale), {
    style: 'unit',
    unit,
    unitDisplay: 'long',
  }).formatToParts(2)
  return parts.find((p) => p.type === 'unit')?.value ?? unit
}
