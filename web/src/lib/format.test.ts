// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { afterAll, afterEach, describe, expect, it } from 'vitest'
import { humanDurationSeconds } from '@/features/shared/format'
import { useClientSettings } from '@/features/settings/preferences'
import i18n from './i18n'
import {
  formatCalendarDate,
  formatDate,
  formatDateTime,
  formatDayKey,
  formatDuration,
  formatFraction,
  formatInt,
  formatLatency,
  formatMicroUsd,
  formatPercent,
  formatScore,
  formatShortDateTime,
  formatTokens,
  sinceForRange,
  truncateHash,
} from './format'
import { withEveryLanguage } from '@/test/languages'

withEveryLanguage()

describe('formatMicroUsd', () => {
  it('renders dollars from integer micro-USD', () => {
    // 9_000_000 µUSD = $9.00
    expect(formatMicroUsd(9_000_000)).toBe('$9.00')
    // 1_000_000 µUSD = $1.00 (a budget limit)
    expect(formatMicroUsd(1_000_000)).toBe('$1.00')
  })

  it('keeps sub-cent per-token prices truthful, not rounded to zero', () => {
    // 15 µUSD = $0.000015 — must not collapse to $0.00
    const out = formatMicroUsd(15)
    expect(out).not.toBe('$0.00')
    expect(out).toContain('0.0000')
  })

  it('compacts large sums on request', () => {
    expect(formatMicroUsd(12_000_000_000, { compact: true })).toBe('$12K')
  })

  it('returns an em-dash for nil', () => {
    expect(formatMicroUsd(null)).toBe('—')
    expect(formatMicroUsd(undefined)).toBe('—')
  })
})

describe('percentages', () => {
  it('formats an already-percent value', () => {
    expect(formatPercent(60)).toBe('60%')
    expect(formatPercent(180)).toBe('180%')
  })
  it('formats a 0..1 fraction as a percent', () => {
    expect(formatFraction(0.8)).toBe('80%')
  })
})

describe('tokens / score / latency / duration', () => {
  it('compacts large token counts', () => {
    expect(formatTokens(1_200_000)).toBe('1.2M')
    expect(formatTokens(42)).toBe('42')
  })
  it('formats a 0..1 score to two decimals', () => {
    expect(formatScore(0.9234)).toBe('0.92')
  })
  it('formats latency and duration', () => {
    expect(formatLatency(110)).toBe('110 ms')
    expect(formatDuration(42_000)).toBe('42s')
    expect(formatDuration(62_000)).toBe('1m 2s')
    expect(formatDuration(300)).toBe('300ms')
  })
})

describe('formatDuration: the console says a duration one way', () => {
  it('carries a rounded 60 seconds into the next minute', () => {
    // 16 min 59.6 s read "16m 60s" in the Activity panel.
    expect(formatDuration(16 * 60_000 + 59_600)).toBe('17m')
    expect(formatDuration(59_600)).toBe('1m')
    expect(formatDuration(999.6)).toBe('1s')
  })

  it('keeps a tenth only under ten seconds, and never a trailing .0', () => {
    expect(formatDuration(8_000)).toBe('8s')
    expect(formatDuration(8_140)).toBe('8.1s')
    expect(formatDuration(9_960)).toBe('10s')
    expect(formatDuration(16_100)).toBe('16s')
  })

  it('names at most two units, up to days', () => {
    expect(formatDuration(143_000)).toBe('2m 23s')
    expect(formatDuration(60 * 60_000 + 5 * 60_000 + 30_000)).toBe('1h 5m')
    expect(formatDuration(2 * 3_600_000)).toBe('2h')
    expect(formatDuration(50 * 3_600_000)).toBe('2d 2h')
  })

  it('is the formatter the whole-seconds helper speaks with', () => {
    for (const s of [0, 1, 45, 90, 959, 3_659, 90_000])
      expect(humanDurationSeconds(s)).toBe(
        s === 0 ? '0s' : formatDuration(s * 1000),
      )
  })

  it('says nothing for what is not a duration', () => {
    expect(formatDuration(null)).toBe('—')
    expect(formatDuration(Number.NaN)).toBe('—')
    expect(formatDuration(Number.POSITIVE_INFINITY)).toBe('—')
  })
})

describe('truncateHash', () => {
  it('keeps a head…tail fingerprint and leaves short strings intact', () => {
    const long = 'a'.repeat(8) + 'b'.repeat(50) + 'c'.repeat(6)
    expect(truncateHash(long)).toBe('aaaaaaaa…cccccc')
    expect(truncateHash('deadbeef')).toBe('deadbeef')
    expect(truncateHash('')).toBe('—')
  })
})

describe('formatDayKey', () => {
  it('renders a YYYY-MM-DD bucket as a short axis label', () => {
    // Locale-formatted; assert it mentions the month and day, not the raw key.
    const out = formatDayKey('2026-06-01')
    expect(out).toMatch(/Jun/)
    expect(out).toMatch(/1/)
  })
})

//the formatters must follow the ACTIVE UI language, not a hardcoded en-US —
// otherwise a de/fr/ja operator sees US number/date formats. The default locale is
// currentLanguage(); changing the language changes the output with no explicit arg.
describe('locale awareness (active UI language)', () => {
  afterAll(async () => {
    await i18n.changeLanguage('en')
  })

  it('groups thousands per the active language when no locale is passed', async () => {
    await i18n.changeLanguage('de')
    // German groups with '.' and would read "1.234.567"; en reads "1,234,567".
    expect(formatInt(1234567)).toBe('1.234.567')
    await i18n.changeLanguage('en')
    expect(formatInt(1234567)).toBe('1,234,567')
  })

  it('localizes currency and dates to the active language', async () => {
    await i18n.changeLanguage('de')
    const deDate = formatDate('2026-06-15T00:00:00Z')
    // The USD amount uses de grouping ("1.234,00 $"-style), not en's "1,234.00".
    const deUsd = formatMicroUsd(1_234_000_000)
    await i18n.changeLanguage('en')
    const enDate = formatDate('2026-06-15T00:00:00Z')

    expect(deDate).not.toBe(enDate) // localized, not a fixed en-US render
    expect(deDate).toMatch(/^15/) // German medium date is day-first (15.06.2026)
    expect(enDate).toMatch(/Jun/) // English medium uses the month abbreviation
    expect(deUsd).toContain('1.234') // de groups thousands with a dot
  })

  it('renders trend-axis day keys in the active language too', async () => {
    // The trap: formatDayKey defaulted to a hardcoded en-US while every
    // sibling formatter follows currentLanguage() — a de operator's chart axes
    // read "Dec 1" instead of "1. Dez.". December because its de abbreviation
    // ("Dez.") cannot be mistaken for the English one ("Dec").
    await i18n.changeLanguage('de')
    expect(formatDayKey('2026-12-01')).toContain('Dez')
    await i18n.changeLanguage('en')
    expect(formatDayKey('2026-12-01')).toContain('Dec')
  })
})

describe('clock preference', () => {
  const iso = '2026-06-15T15:04:00.000Z'

  afterEach(() => {
    useClientSettings.setState({ clock: '24' })
  })

  it('draws a 12-hour clock and a 24-hour clock', () => {
    useClientSettings.setState({ clock: '12' })
    const h12 = formatDateTime(iso, 'en-US')
    useClientSettings.setState({ clock: '24' })
    const h24 = formatDateTime(iso, 'en-US')
    expect(h12).toMatch(/\b(AM|PM)\b/)
    expect(h24).not.toMatch(/AM|PM/)
    expect(h12).not.toBe(h24)
  })

  it('leaves a UTC calendar record on the same day either way', () => {
    useClientSettings.setState({ clock: '12' })
    const twelve = formatCalendarDate('2026-06-15', 'en-US')
    useClientSettings.setState({ clock: '24' })
    const twentyFour = formatCalendarDate('2026-06-15', 'en-US')
    expect(twelve).toBe('Jun 15, 2026')
    expect(twentyFour).toBe(twelve)
  })
})

describe('formatShortDateTime: the shortest absolute time a table cell needs', () => {
  const now = new Date('2026-10-02T15:00:00')
  it('today: the time alone', () => {
    expect(formatShortDateTime('2026-10-02T13:03:00', 'en', now)).toBe('13:03')
  })
  it('this year: the day and the time', () => {
    expect(formatShortDateTime('2026-09-28T09:05:00', 'en', now)).toBe(
      'Sep 28, 09:05',
    )
  })
  it('another year: the full date and time', () => {
    expect(formatShortDateTime('2025-12-31T23:59:00', 'en', now)).toMatch(
      /2025/,
    )
  })
  it('nothing or nonsense: the dash', () => {
    expect(formatShortDateTime(undefined, 'en', now)).toBe('—')
    expect(formatShortDateTime('soon', 'en', now)).toBe('—')
  })
})

describe('sinceForRange: the start of a dashboard range', () => {
  const now = Date.UTC(2026, 10, 16, 12, 30)

  it('counts back whole days for a day range', () => {
    expect(sinceForRange('7d', now)).toBe(
      new Date(now - 7 * 86_400_000).toISOString(),
    )
    expect(sinceForRange('90d', now)).toBe(
      new Date(now - 90 * 86_400_000).toISOString(),
    )
  })

  it('starts month to date at the first of the month, UTC', () => {
    expect(sinceForRange('mtd', now)).toBe('2026-11-01T00:00:00.000Z')
  })

  it('reads an unknown range as thirty days', () => {
    expect(sinceForRange('nope', now)).toBe(
      new Date(now - 30 * 86_400_000).toISOString(),
    )
  })
})
