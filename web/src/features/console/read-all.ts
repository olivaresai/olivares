// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ListResponse } from '@/lib/api/types'

/** The most pages a list is read through before the read is refused, to protect the server:
 * at a hundred rows a page, a hundred thousand rows. */
export const READ_ALL_PAGES = 1000

/** A list longer than the console reads at once. It is refused by name, never cut. */
export class ListTooLongError extends Error {
  readonly list: string

  constructor(list: string) {
    super(
      `The ${list} list is longer than the console reads at once (${READ_ALL_PAGES} pages).`,
    )
    this.name = 'ListTooLongError'
    this.list = list
  }
}

/**
 * Reads a list through its cursor until it ends. A list whose cursor does not advance is an
 * error, and one longer than `maxPages` pages is refused with ListTooLongError: nothing is
 * silently left out.
 */
export async function readAllPages<T>(
  list: string,
  read: (cursor?: string) => Promise<ListResponse<T>>,
  maxPages = READ_ALL_PAGES,
): Promise<T[]> {
  const all: T[] = []
  const seen = new Set<string>()
  let cursor: string | undefined
  for (let page = 0; ; page++) {
    if (page >= maxPages) throw new ListTooLongError(list)
    const answer = await read(cursor)
    all.push(...answer.items)
    if (!answer.has_more) return all
    if (!answer.cursor || seen.has(answer.cursor))
      throw new Error(`The ${list} list did not advance its cursor.`)
    seen.add(answer.cursor)
    cursor = answer.cursor
  }
}
