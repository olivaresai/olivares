// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createContext, useContext } from 'react'

/**
 * Where a floating part (a select, a menu, a popover, a tooltip, a sheet) is portalled. A modal
 * `<dialog>` is in the top layer and makes everything outside it inert, so a part opened inside one
 * must live inside it; `DialogContent` provides its own layer here. Outside a dialog there is none,
 * and Radix portals to the body as before.
 */
const PortalContainer = createContext<HTMLElement | null>(null)

export const PortalContainerProvider = PortalContainer.Provider

export function usePortalContainer(): HTMLElement | undefined {
  return useContext(PortalContainer) ?? undefined
}
