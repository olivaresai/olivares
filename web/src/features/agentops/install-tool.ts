// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createContext, useContext } from 'react'

/** The AI tools page's own install, offered on a row whose tool says it is not installed: it
 * plans the tool's default release for review, as the page's Install menu does. Only the
 * deployment administrator's AI tools page provides it; anywhere else the row names the
 * command instead. */
export type InstallToolAction = {
  review: (driver: string) => void
  /** Why no install can be planned now (the inventory is read-only, an install runs). */
  disabledReason?: string
}

export const InstallToolContext = createContext<InstallToolAction | null>(null)

export const useInstallTool = (): InstallToolAction | null =>
  useContext(InstallToolContext)
