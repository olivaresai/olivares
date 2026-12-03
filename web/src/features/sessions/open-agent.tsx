// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OPEN A SUBAGENT TO ITS OWN VIEW. The conversation's Agent row opens the agent's
// own tab in the session's side panel (`?panel=agent:<call id>`), where the place that
// shows the conversation also holds that panel. Elsewhere (a pane of the cockpit, a test) no
// opener is provided and the row only unfolds in place.
import { createContext, useContext } from 'react'

export const OpenAgentContext = createContext<
  ((toolUseId: string) => void) | null
>(null)

export function useOpenAgent(): ((toolUseId: string) => void) | null {
  return useContext(OpenAgentContext)
}
