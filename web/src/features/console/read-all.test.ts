// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it, vi } from 'vitest'
import { ListTooLongError, readAllPages } from './read-all'

const pages = (n: number) =>
  vi.fn(async (cursor?: string) => {
    const page = cursor ? Number(cursor) : 0
    return {
      items: [`row-${page}`],
      has_more: page + 1 < n,
      cursor: page + 1 < n ? String(page + 1) : undefined,
    }
  })

describe('readAllPages', () => {
  it('reads every page through the cursor until the list ends', async () => {
    const read = pages(3)
    expect(await readAllPages('folders', read)).toEqual([
      'row-0',
      'row-1',
      'row-2',
    ])
    expect(read).toHaveBeenCalledTimes(3)
    expect(read).toHaveBeenLastCalledWith('2')
  })

  it('refuses a list past its bound by name instead of cutting it', async () => {
    const read = pages(10)
    await expect(readAllPages('folders', read, 4)).rejects.toBeInstanceOf(
      ListTooLongError,
    )
    await expect(readAllPages('folders', pages(10), 4)).rejects.toThrow(
      /The folders list is longer than the console reads at once/,
    )
  })

  it('refuses a cursor that does not advance', async () => {
    const read = vi.fn(async () => ({
      items: [1],
      has_more: true,
      cursor: 'same',
    }))
    await expect(readAllPages('people', read)).rejects.toThrow(
      /did not advance its cursor/,
    )
  })
})
