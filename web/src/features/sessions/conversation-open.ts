// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A PERSON OPENED STAYS OPEN. The rows of a conversation are closed by
// default; the ones a person opens (a thought, a call, a subagent, a turn's work) are kept
// by item id for that session, in the tab's own storage, so a reload opens them again.
// Only ids are kept, never what the rows hold. A conversation provides its scope (the
// organization and the session) once; every row reads and sets its own id under it.
import {
  createContext,
  useCallback,
  useContext,
  useSyncExternalStore,
} from 'react'

const PREFIX = 'olivares.open.v1.'
/** The newest ids a session keeps: a long session opens many rows, a page is bounded. */
export const OPEN_ROWS_MAX = 500

/** The conversation's scope: `${tenant}\n${runRef}`; absent outside a conversation. */
export const ConversationOpenScope = createContext<string | undefined>(
  undefined,
)

export function openScope(tenant: string | null, runRef: string): string {
  return `${tenant ?? ''}\n${runRef}`
}

const cache = new Map<string, ReadonlySet<string>>()
const listeners = new Set<() => void>()
const EMPTY: ReadonlySet<string> = new Set()

function storage(): Storage | null {
  try {
    return window.sessionStorage
  } catch {
    return null
  }
}

function read(scope: string): ReadonlySet<string> {
  const known = cache.get(scope)
  if (known) return known
  const ids = new Set<string>()
  try {
    const raw = storage()?.getItem(PREFIX + scope)
    const kept: unknown = raw ? JSON.parse(raw) : []
    if (Array.isArray(kept))
      for (const id of kept) if (typeof id === 'string') ids.add(id)
  } catch {
    // A value this console did not write opens nothing.
  }
  cache.set(scope, ids)
  return ids
}

function write(scope: string, ids: Set<string>): void {
  // A Set keeps the order ids were opened in: the oldest go first.
  for (const id of ids) {
    if (ids.size <= OPEN_ROWS_MAX) break
    ids.delete(id)
  }
  cache.set(scope, ids)
  try {
    if (ids.size) storage()?.setItem(PREFIX + scope, JSON.stringify([...ids]))
    else storage()?.removeItem(PREFIX + scope)
  } catch {
    // A tab that keeps nothing still opens the row until the reload.
  }
  listeners.forEach((listener) => listener())
}

/** Opens or closes rows of one conversation: one row, or a turn's «Expand all» and
 * «Collapse all». */
export function setRowsOpen(
  scope: string,
  ids: readonly string[],
  open: boolean,
): void {
  const next = new Set(read(scope))
  let changed = false
  for (const id of ids) {
    if (open && !next.has(id)) {
      next.add(id)
      changed = true
    } else if (!open && next.delete(id)) changed = true
  }
  if (changed) write(scope, next)
}

export function isRowOpen(scope: string, id: string): boolean {
  return read(scope).has(id)
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

/** One row's open state under the conversation's scope, and its setter. Outside a
 * conversation (a row rendered alone) it is closed and setting it does nothing kept. */
export function useRowOpen(id: string): [boolean, (open: boolean) => void] {
  const scope = useContext(ConversationOpenScope)
  const open = useSyncExternalStore(
    subscribe,
    () => (scope ? read(scope).has(id) : false),
    () => false,
  )
  const set = useCallback(
    (next: boolean) => {
      if (scope) setRowsOpen(scope, [id], next)
    },
    [scope, id],
  )
  return [open, set]
}

/** Every open id of the conversation, for a turn that says whether all its rows are open. */
export function useOpenRows(): ReadonlySet<string> {
  const scope = useContext(ConversationOpenScope)
  return useSyncExternalStore(
    subscribe,
    () => (scope ? read(scope) : EMPTY),
    () => EMPTY,
  )
}

/** Forgets what this tab read, as a reload does; the stored ids stay. Tests only. */
export function forgetOpenRowsForTests(): void {
  cache.clear()
}
