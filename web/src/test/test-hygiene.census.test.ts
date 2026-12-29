// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// FALLING RATCHETS ON TEST PLUMBING. Test files built their own
// QueryClient on 516 lines and replaced the app's own auth module 420 times (main
// 0d92c5b4), each with its own retry policy or its own partial principal, beside
// `renderWithProviders` and `mockAuth` (src/test/intel.tsx). A file that is touched
// adopts them; these ceilings only fall. Lower a ceiling to the new count in the
// change that lowers the count. This file names the needles, so it is not counted.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

/** The ceilings, measured with this change on main c65ba5f7. The first ceiling had to be below
 * 485; main's tests since the first measure (484) had raised it to 520, and main's tests that this
 * change moves to the shared helpers bring it to 481. The merge of main a74939ff brought ten more
 * hand-built clients and ten more auth mocks; eighteen clients of eight files move to
 * `createTestQueryClient`, so the count is 473. The auth mock count is main's (470). Each only
 * falls: a new test takes `renderWithProviders` and `createTestQueryClient`.
 *
 * Main reached 477 and 472 when tests merged beside this census met it (cc1994f2); the four
 * session and passage-notes test files now take createTestQueryClient (27 hand-built clients
 * fewer: 451, and 450 once approval-detail's case renders through renderWithProviders), and two
 * files sign in through renderIntel's auth (470). The Cockpit's page does too (469). */
const CEILING = {
  queryClient: 447,
  authModuleMock: 469,
}

const TESTS = walk(SRC, ['.test.ts', '.test.tsx'])
  .filter((file) => file !== __filename)
  .map((file) => ({
    file: relative(SRC, file),
    src: readFileSync(file, 'utf8'),
  }))

/** Lines that contain the needle, the way `grep -rn` counts them. */
function lines(needle: string, ext = '.test.'): number {
  let n = 0
  for (const { file, src } of TESTS)
    if (file.includes(ext))
      n += src.split('\n').filter((l) => l.includes(needle)).length
  return n
}

describe('test plumbing only falls', () => {
  it('builds a QueryClient by hand in no more test lines than the ceiling', () => {
    // The first ceiling's measure: grep -rn "new QueryClient(" web/src --include='*.test.tsx'
    expect(lines('new QueryClient(', '.test.tsx')).toBeLessThanOrEqual(
      CEILING.queryClient,
    )
    expect(CEILING.queryClient).toBeLessThan(485)
  })

  it('replaces the app’s own auth module in no more test files than the ceiling', () => {
    expect(lines("vi.mock('@/lib/auth/context'")).toBeLessThanOrEqual(
      CEILING.authModuleMock,
    )
  })
})
