// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useMemo } from 'react'
import { useAuth } from '@/lib/auth/context'
import {
  forgetSessionDrafts,
  readSessionDraft,
  sessionDraftKey,
  writeSessionDraft,
} from '@/lib/session-drafts'

/** The first message of a new session: the start form and its advanced dialog hold the same one. */
export const START_SESSION_TEXT = 'start-session'

/** The unsent text of one field: this person's, in this organization and this tab. */
export interface KeptText {
  key: string | null
  read: () => string
  write: (text: string) => void
}

/**
 * What a person typed in a form and has not sent, kept as the session prompt's draft is
 * (lib/session-drafts: this tab only, one day, gone at sign-out), so a reload, a renewed
 * sign-in or a closed dialog does not lose it. A field takes it with
 * `<Textarea kept={kept.field('reason')}>`, which offers it back; the form calls `forget`
 * once the server took the text. `name` says which form and, where it edits one thing,
 * which thing. Never for a field that holds a secret, a key or a credential.
 */
export function useKeptForm(name: string): {
  field: (id: string) => KeptText
  forget: () => void
} {
  const { activeTenant, principal } = useAuth()
  const kind = principal?.kind
  const actor = principal?.actor
  const user = principal?.user_id
  return useMemo(() => {
    const address = (id: string) =>
      sessionDraftKey(
        activeTenant,
        kind && actor && user ? { kind, actor, user_id: user } : null,
        `text:${name}:${id}`,
      )
    return {
      field: (id) => {
        const key = address(id)
        return {
          key,
          read: () => readSessionDraft(key),
          write: (text) => void writeSessionDraft(key, text),
        }
      },
      forget: () => forgetSessionDrafts(address('')),
    }
  }, [activeTenant, kind, actor, user, name])
}
