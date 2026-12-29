// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OPEN A SUBAGENT ON ITS OWN PAGE. The conversation's Agent row opens the agent's page
// where the conversation is (agent-page.tsx, `?panel=agent:<call id>`), and the side panel's
// Agents tab says what that agent holds. Elsewhere (a session beside another, the session's
// sheet, a test) no opener is provided and the row only unfolds in place.
import { createContext, useContext } from 'react'

export const OpenAgentContext = createContext<
  ((toolUseId: string) => void) | null
>(null)

export function useOpenAgent(): ((toolUseId: string) => void) | null {
  return useContext(OpenAgentContext)
}

/** The agent whose conversation this is, by the tool's id: an opened call reads what the
 * agent's own record holds of it. None in the session's own conversation. */
export const ReadsAgentContext = createContext<string | undefined>(undefined)
