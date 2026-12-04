// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createContext, useContext, useMemo } from 'react'
import { toast } from './toast'

/**
 * While the engine cannot be reached (or the browser is offline) the shell provides this, and
 * everything that can change something (Button, Switch, Checkbox, the menu items) turns itself
 * off with `reason` as its tooltip and `lineId`, the one line at the top of the sheet, as its
 * description. The one opt-out is the `offlineOk` prop, put by the caller on a
 * dismissal, a way back or a view-only control: no word is ever matched. `null` outside the
 * shell and while the engine answers.
 */
export type OfflineActions = { reason: string; lineId: string } | null

export const OfflineActionsContext = createContext<OfflineActions>(null)

export function useOfflineActions(): OfflineActions {
  return useContext(OfflineActionsContext)
}

/** What a primitive spreads onto its element while it is off, and the handler that refuses the
 * activation. The element stays focusable (`aria-disabled`, not `disabled`) so the reason is
 * read on arrival; the line's id joins the caller's own `aria-describedby` (a DisabledReason's
 * reason stays), and a caller's own `title` wins over the hover duplicate. */
export interface OfflineGate {
  attrs: {
    'aria-disabled': true
    'aria-describedby': string
    title: string
  }
  refuse: (event: { preventDefault(): void; stopPropagation(): void }) => void
}

function refuse(event: { preventDefault(): void; stopPropagation(): void }) {
  event.preventDefault()
  event.stopPropagation()
}

/** The gate of one control, or null while it may act: the engine answers, or the caller put
 * `offlineOk` on it. */
export function useOfflineGate(
  offlineOk: boolean | undefined,
  own: { 'aria-describedby'?: string; title?: string } = {},
): OfflineGate | null {
  const offline = useOfflineActions()
  if (!offline || offlineOk) return null
  return {
    attrs: {
      'aria-disabled': true,
      'aria-describedby': [own['aria-describedby'], offline.lineId]
        .filter(Boolean)
        .join(' '),
      title: own.title ?? offline.reason,
    },
    refuse,
  }
}

/** For a handler that writes without clicking a gated control: a key that sends, saves or
 * submits a form (`requestSubmit()` runs the form's submit without clicking its Button). Call
 * it in the component, and early-return in the handler when it is not null:
 *
 *     const offline = useOfflineGuard()
 *     const onKeyDown = (e) => { if (offline) { e.preventDefault(); offline.refuse(); return } … }
 *
 * `refuse()` says why in one toast. Null while the engine answers. */
export interface OfflineGuard {
  reason: string
  refuse: () => void
}

export function useOfflineGuard(): OfflineGuard | null {
  const offline = useOfflineActions()
  return useMemo(
    () =>
      offline
        ? {
            reason: offline.reason,
            refuse: () => void toast.info(offline.reason),
          }
        : null,
    [offline],
  )
}
