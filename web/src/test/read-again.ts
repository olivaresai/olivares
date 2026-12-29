// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { QueryClient, QueryKey } from '@tanstack/react-query'
import { act } from '@testing-library/react'

/**
 * Asks the reads on the page again, as a return to the window does, and comes back when the
 * page has drawn the answers. TanStack Query tells its observers in a timer of its own, after
 * the promise has settled: a check made before it looks at the page as it was, and passes
 * whatever the page does with a failed read.
 */
export async function readAgain(client: QueryClient, queryKey?: QueryKey) {
  await act(async () => {
    await client.refetchQueries({ queryKey })
    await new Promise((told) => setTimeout(told, 0))
  })
}
