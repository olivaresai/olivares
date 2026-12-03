// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { RunUsageRowDTO } from '@/lib/api/sessions/types'

/** The window: today and the 29 UTC days before it. */
export const SPEND_DAYS = 30

const DAY_MS = 86_400_000

/** The RFC 3339 bound the read takes: 00:00 UTC, `SPEND_DAYS - 1` days before `now`. It holds
 * still all day, so the read's cache key does too (the engine buckets by UTC day). */
export function spendSince(now: Date = new Date()): string {
  const today = Date.UTC(
    now.getUTCFullYear(),
    now.getUTCMonth(),
    now.getUTCDate(),
  )
  return new Date(today - (SPEND_DAYS - 1) * DAY_MS)
    .toISOString()
    .replace('.000Z', 'Z')
}

/** What one key or profile spent: `runs` sessions and their cost, `null` when none of them
 * reported one. No run is `{ runs: 0, microUsd: null }`: it had no sessions, which is not a
 * cost of 0. `own` says the totals are the caller's own sessions only (below Engineer the
 * engine totals no one else's), so «no sessions» then means «none of yours». */
export interface Spend {
  runs: number
  microUsd: number | null
  own: boolean
}

/** The spend of `key` in `rows`, or undefined when there is nothing to tell: the read is out
 * or failed, or the engine left the cost out for this caller. */
export function spendOf(
  rows: readonly RunUsageRowDTO[] | undefined,
  key: string,
  scope?: 'own' | 'all',
): Spend | undefined {
  if (!rows) return undefined
  // Only the engine's word `all` makes a figure everyone's; anything else is the caller's own.
  const own = scope !== 'all'
  const row = rows.find((r) => r.key === key)
  if (!row) return { runs: 0, microUsd: null, own }
  if (row.cost_micro_usd === undefined) return undefined
  return { runs: row.runs, microUsd: row.cost_micro_usd, own }
}
