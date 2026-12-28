// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { createContext, useContext } from 'react'

/** Whether the engine's tool table (./engine-tools) is still on its way. The shell says it
 * (AppLayout), and paints meanwhile: a tool is called by its key and none is listed. In a
 * module of its own, since the routes read it and the table is not part of the first load. */
export const EngineToolsComing = createContext(false)

/** True until the table is here or could not be read. An empty list means «no tool» only
 * once this is false. Whoever calls it is drawn again when the table arrives. */
export function useEngineToolsComing(): boolean {
  return useContext(EngineToolsComing)
}
