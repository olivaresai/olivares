// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { create } from 'zustand'
import { clearEndedSession } from '@/lib/session-drafts'

/** The browser owns the HttpOnly cookie. JavaScript holds only metadata and a
 * CSRF token, in memory. Nothing in this store can authenticate on its own. */
/** Why the console's session ended without the person signing out: `expired` when its own
 * expiry had passed, `ended` when the engine refused it earlier (signed out elsewhere, a
 * password change). The sign-in page says which. */
export type SessionEndReason = 'expired' | 'ended'

interface SessionState {
  csrfToken: string | null
  sessionId: string | null
  expiresAt: string | null
  ready: boolean
  /** Page-load recovery could not reach the engine (no answer in time, or a 5xx). The browser
   * may still hold a valid session, so this is not "signed out": the shell says so and retries. */
  engineUnreachable: boolean
  credentialGeneration: number
  /** Who the installed credential belongs to (`kind:user_id`, as whoami answered for it), or
   * null while no credential is installed or whoami has not answered for it yet. Not secret. */
  principalKey: string | null
  /** Advances whenever the principal the console acts for changes: the credential ends
   * (sign-out, expiry, revocation, any terminal 401), a different session is installed, or
   * whoami names a different principal for the installed one. A renewal of the same session
   * does not move it. Everything read or started under one value belongs to that principal
   * only: the query client is emptied when it moves (lib/api/principal-cache-isolation.ts),
   * and the API client drops any answer to a request sent under an earlier value. */
  principalEpoch: number
  /** Advances when a person signs in in this tab (`setSession` with `signIn`) and the session
   * is not the one this tab held, whatever it held before, none included. Every other tab of
   * the browser must hear of it (lib/auth/principal-sync). Page-load recovery and a tab that
   * installs what it heard of do not move it: they learn of a sign-in, they do not make one. */
  signInEpoch: number
  endReason: SessionEndReason | null
  setSession: (
    s: {
      csrfToken: string
      sessionId: string
      expiresAt: string
    },
    options?: { signIn?: boolean },
  ) => void
  clear: (reason?: SessionEndReason) => void
  /** The engine refused the session (an authenticated 401). It answers one code for both
   * cases, so the session's own expiry tells an expired session from an ended one. */
  ended: () => void
  /** Record whom whoami named for the installed credential. A different principal than the
   * one already recorded advances `principalEpoch`. */
  setPrincipal: (key: string) => void
}

function forgetLegacySession(): void {
  try {
    localStorage.removeItem('olivares.session')
  } catch {
    // Storage may be disabled; an HttpOnly session still works.
  }
}

export const useSessionStore = create<SessionState>((set, get) => ({
  csrfToken: null,
  sessionId: null,
  expiresAt: null,
  ready: false,
  engineUnreachable: false,
  credentialGeneration: 0,
  principalKey: null,
  principalEpoch: 0,
  signInEpoch: 0,
  endReason: null,
  setSession: (s, options) => {
    forgetLegacySession()
    set((cur) => ({
      csrfToken: s.csrfToken,
      sessionId: s.sessionId,
      expiresAt: s.expiresAt,
      ready: true,
      engineUnreachable: false,
      endReason: null,
      credentialGeneration:
        cur.csrfToken === s.csrfToken && cur.sessionId === s.sessionId
          ? cur.credentialGeneration
          : cur.credentialGeneration + 1,
      // A renewal keeps the session id (core/auth RefreshSession rotates in place). Another
      // session id is another sign-in, possibly by another person: whose it is stays unknown
      // until whoami answers for it, and nothing read for the previous one carries over.
      ...(cur.sessionId !== null && cur.sessionId !== s.sessionId
        ? { principalKey: null, principalEpoch: cur.principalEpoch + 1 }
        : {}),
      ...(options?.signIn && cur.sessionId !== s.sessionId
        ? { signInEpoch: cur.signInEpoch + 1 }
        : {}),
    }))
  },
  clear: (reason) => {
    forgetLegacySession()
    set((cur) => ({
      csrfToken: null,
      sessionId: null,
      expiresAt: null,
      ready: true,
      engineUnreachable: false,
      // Only a live session sets the reason. A repeated notice once it is gone (the
      // refresh's 401, then the request's own) keeps it; a sign-out clears it.
      endReason: reason
        ? cur.sessionId !== null
          ? reason
          : cur.endReason
        : null,
      credentialGeneration:
        cur.csrfToken === null && cur.sessionId === null
          ? cur.credentialGeneration
          : cur.credentialGeneration + 1,
      principalKey: null,
      principalEpoch:
        cur.csrfToken === null &&
        cur.sessionId === null &&
        cur.principalKey === null
          ? cur.principalEpoch
          : cur.principalEpoch + 1,
    }))
  },
  ended: () => {
    const expiresAt = get().expiresAt
    const expired = !!expiresAt && Date.parse(expiresAt) <= Date.now()
    // What the session left in this browser ends with it: a draft set aside or a prompt
    // may hold a pasted secret, and the device may be shared.
    clearEndedSession()
    get().clear(expired ? 'expired' : 'ended')
  },
  setPrincipal: (key) =>
    set((cur) =>
      cur.principalKey === key
        ? cur
        : {
            principalKey: key,
            principalEpoch:
              cur.principalKey === null
                ? cur.principalEpoch
                : cur.principalEpoch + 1,
          },
    ),
}))
