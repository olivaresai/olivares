// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// The Reviewed mark ( S2): a plain string by path and revision, kept in a preference
// of its own, with no hash, no count cap and no silent drop.
import { act, renderHook } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { preferenceStorage } from '@/lib/preference-storage'
import {
  REVIEWED_MAX_BYTES,
  reviewedMark,
  useReviewed,
  useReviewedStore,
} from './reviewed'

afterEach(() => {
  useReviewedStore.setState({ marks: [] })
  preferenceStorage.removeItem('olivares.reviewed')
})

describe('the Reviewed mark', () => {
  it('is a plain string that holds the path and the revision', () => {
    const mark = reviewedMark('src/a.ts', 'rev-1')
    expect(mark).toContain('src/a.ts')
    expect(mark).toContain('rev-1')
    expect(JSON.parse(mark)).toEqual(['src/a.ts', 'rev-1'])
  })

  it('goes through a real storage round trip and comes back', async () => {
    const mark = reviewedMark('src/a.ts', 'rev-1')
    expect(useReviewedStore.getState().mark(mark, true)).toBe(true)
    const saved = preferenceStorage.getItem('olivares.reviewed')
    expect(saved).toContain('src/a.ts')
    expect(saved).toContain('rev-1')
    // A new load of the page: the store forgets, then reads what was saved. Forgetting
    // through setState writes [] back, so the saved value is put back as a reload finds it.
    useReviewedStore.setState({ marks: [] })
    preferenceStorage.setItem('olivares.reviewed', saved!)
    await useReviewedStore.persist.rehydrate()
    expect(useReviewedStore.getState().marks).toEqual([mark])
  })

  it('is no longer marked once the revision moves on, and each path is its own', () => {
    const { result, rerender } = renderHook(
      ({ path, revision }) => useReviewed(path, revision),
      { initialProps: { path: 'run_1:session:a.ts', revision: 'one' } },
    )
    act(() => result.current[1](true))
    expect(result.current[0]).toBe(true)
    rerender({ path: 'run_1:session:a.ts', revision: 'two' })
    expect(result.current[0]).toBe(false)
    rerender({ path: 'run_1:session:b.ts', revision: 'one' })
    expect(result.current[0]).toBe(false)
    rerender({ path: 'run_1:session:a.ts', revision: 'one' })
    expect(result.current[0]).toBe(true)
    act(() => result.current[1](false))
    expect(result.current[0]).toBe(false)
  })

  it('keeps every mark past 500, oldest included', () => {
    const marks = Array.from({ length: 600 }, (_, i) =>
      reviewedMark(`dir/file-${i}.ts`, `rev-${i}`),
    )
    for (const mark of marks)
      expect(useReviewedStore.getState().mark(mark, true)).toBe(true)
    expect(useReviewedStore.getState().marks).toEqual(marks)
  })

  it('refuses a mark that would pass the server limit, and drops none the person made', () => {
    const long = 'x'.repeat(20_000)
    const kept: string[] = []
    let refused = false
    for (let i = 0; i < 40 && !refused; i++) {
      const mark = reviewedMark(`${long}-${i}`, 'rev')
      if (useReviewedStore.getState().mark(mark, true)) kept.push(mark)
      else refused = true
    }
    expect(refused).toBe(true)
    expect(useReviewedStore.getState().marks).toEqual(kept)
    expect(kept.length).toBeGreaterThan(10)
    const saved = preferenceStorage.getItem('olivares.reviewed')!
    expect(new TextEncoder().encode(saved).length).toBeLessThanOrEqual(
      REVIEWED_MAX_BYTES,
    )
    // Taking a mark off makes room again.
    expect(useReviewedStore.getState().mark(kept[0], false)).toBe(true)
    expect(
      useReviewedStore
        .getState()
        .mark(reviewedMark(`${long}-new`, 'rev'), true),
    ).toBe(true)
  })

  it('takes nothing from a stored value that is not a list of strings', async () => {
    preferenceStorage.setItem(
      'olivares.reviewed',
      JSON.stringify({ state: { marks: ['["a","1"]', 7, null] }, version: 0 }),
    )
    await useReviewedStore.persist.rehydrate()
    expect(useReviewedStore.getState().marks).toEqual(['["a","1"]'])
  })
})
