// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What a profile or an API key spent in the last 30 days, from the engine's totals
// (`GET /v1/m/sessions/usage`): the window is whole UTC days, a key with no run says so,
// a cost no run reported is not 0, and a cost the engine left out is not shown at all.
import { describe, expect, it } from 'vitest'
import { SPEND_DAYS, spendOf, spendSince } from './use-spend'

const row = (over: Record<string, unknown>) => ({
  runs: 1,
  input_tokens: null,
  output_tokens: null,
  runs_without_tokens: 1,
  runs_without_cost: 0,
  ...over,
})

describe('spendSince', () => {
  it('opens the window at 00:00 UTC, 29 days before today: 30 whole UTC days', () => {
    expect(SPEND_DAYS).toBe(30)
    expect(spendSince(new Date('2026-11-16T10:00:00Z'))).toBe(
      '2026-10-18T00:00:00Z',
    )
    // The cache key holds still across the day.
    expect(spendSince(new Date('2026-11-16T23:59:59Z'))).toBe(
      '2026-10-18T00:00:00Z',
    )
    expect(spendSince(new Date('2026-11-17T00:00:00Z'))).toBe(
      '2026-10-19T00:00:00Z',
    )
  })
})

describe('spendOf', () => {
  const items = [
    row({ key: 'prv_a', runs: 3, cost_micro_usd: 4_200_000 }),
    row({ key: 'prv_b', runs: 2, cost_micro_usd: null, runs_without_cost: 2 }),
    row({ key: 'prv_free', runs: 1, cost_micro_usd: 0 }),
    row({ key: 'prv_hidden', runs: 1 }),
  ]

  it('is the total of the row the key names', () => {
    expect(spendOf(items, 'prv_a', 'all')).toEqual({
      runs: 3,
      microUsd: 4_200_000,
      own: false,
    })
  })

  it('keeps a cost no run reported apart from a free one', () => {
    expect(spendOf(items, 'prv_b', 'all')).toEqual({
      runs: 2,
      microUsd: null,
      own: false,
    })
    expect(spendOf(items, 'prv_free', 'all')).toEqual({
      runs: 1,
      microUsd: 0,
      own: false,
    })
  })

  it('says a key with no run in the window had none, which is not a cost', () => {
    expect(spendOf(items, 'prv_unused', 'all')).toEqual({
      runs: 0,
      microUsd: null,
      own: false,
    })
  })

  it('shows nothing when the engine left the cost out for this caller', () => {
    expect(spendOf(items, 'prv_hidden', 'all')).toBeUndefined()
  })

  it('shows nothing while the read is out or when it failed', () => {
    expect(spendOf(undefined, 'prv_a')).toBeUndefined()
  })
})

// Below Engineer the read totals the caller's own runs only, and says so (`scope: own`): a key
// the team used but the caller did not is not «unused», and a figure is the caller's own.
describe('spendOf and the scope of the totals', () => {
  const items = [row({ key: 'prv_a', runs: 3, cost_micro_usd: 4_200_000 })]

  it('marks the figure as the caller’s own when the engine says own', () => {
    expect(spendOf(items, 'prv_a', 'own')).toEqual({
      runs: 3,
      microUsd: 4_200_000,
      own: true,
    })
    // A key with no row of their own: they ran no sessions with it, which says nothing of
    // anyone else's.
    expect(spendOf(items, 'prv_team', 'own')).toEqual({
      runs: 0,
      microUsd: null,
      own: true,
    })
  })

  it('takes a read that names no scope as own: it never claims more than it knows', () => {
    expect(spendOf(items, 'prv_a')?.own).toBe(true)
    expect(spendOf(items, 'prv_team')?.own).toBe(true)
  })

  it('marks a figure as everyone’s only when the engine says all', () => {
    expect(spendOf(items, 'prv_a', 'all')?.own).toBe(false)
  })
})
