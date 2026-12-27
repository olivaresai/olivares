// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PAGE OPEN BELOW ITS EDITION SHOWS WHAT IS STORED, AND LETS IT BE REMOVED. The route gate
// (RequirePermission) opens a `readsBelow` view for its stored data and says the edition line
// above it. The engine then refuses every create and change of that page for its edition and
// keeps its reads and its removals, so the page offers exactly those: a control that creates
// or changes asks `useMayAuthor`, one that removes asks `can`.
import { createContext, useContext } from 'react'
import { useAuth } from '@/lib/auth/context'

/** Set by the route gate, around the page it opened for its stored data only. */
export const StoredOnlyContext = createContext(false)

/** Whether this page is open only for what it stores: its edition is not held here. */
export function useStoredOnly(): boolean {
  return useContext(StoredOnlyContext)
}

/** `can` for a control that creates or changes something of this page. A plain closure, so the
 * check of the console's permissions reads through it to the one each caller names. */
export function useMayAuthor(): (permission: string) => boolean {
  const { can } = useAuth()
  const storedOnly = useStoredOnly()
  return (permission) => !storedOnly && can(permission)
}
