// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE BLOCKS OF TODAY ( V5): how many tool calls the policy refused since the person's
// midnight. The engine counts them without recording the read, so the Overview may ask on
// every open and every minute. Only a person the ledger opens for asks (audit:read, as every
// ledger read); a count that cannot be read is `null`, which the Today column leaves out,
// never a zero that says nothing was blocked.
import { useQuery } from '@tanstack/react-query'
import { useAuth } from '@/lib/auth/context'
import { auditApi } from '@/lib/api/endpoints'
import { currentAnswer } from '@/features/shared/current-answer'

/** The count of blocked calls since the local midnight of `now`, or null. */
export function useBlocksToday(now: number): number | null {
  const { activeTenant, can } = useAuth()
  const permitted = can('audit:read')
  const midnight = new Date(now)
  midnight.setHours(0, 0, 0, 0)
  const since = midnight.toISOString()
  const query = useQuery({
    queryKey: ['home', 'blocks-today', activeTenant, since],
    queryFn: () => auditApi.blocks({ since }),
    enabled: permitted,
    refetchInterval: 60_000,
  })
  return currentAnswer(permitted, query)?.count ?? null
}
