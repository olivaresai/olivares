// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { notifyUnauthorized } from '@/lib/api/client'
import { useSessionStore } from '@/stores/session'
import { currentBrowserSession } from './browser-session'

/** The channel and the storage key every tab of the console shares. */
export const PRINCIPAL_CHANNEL = 'olivares.principal'
/** The storage key that carries a check where the browser has no channel. */
const CHECK_KEY = 'olivares.principal.check'

/** The one message tabs exchange: "the principal changed", and an opaque random epoch that
 * names that change. Nothing else: no session id, CSRF token, person or tenant. */
export interface PrincipalChanged {
  type: 'principal-changed'
  epoch: string
}

/** "Ask the engine whose session the cookie holds": sent by a tab whose page load installed a
 * session. Page-load recovery cannot tell a sign-in (single sign-on returns by a full page
 * load) from a new tab, so it announces no change; every other tab checks instead, and ends
 * its principal only when the cookie's session is not the one it holds. It carries nothing. */
export interface PrincipalCheck {
  type: 'principal-check'
}

// The check this tab is waiting on, if any (one per module graph, as each tab has its own).
let settling: Promise<void> | null = null

/** The check in flight, or null. The API client holds an answer until it settles: a read
 * answered for the cookie's new person must not be painted in the previous person's console
 * while the engine has not yet said that the cookie changed (lib/api/client). */
export function principalSettling(): Promise<void> | null {
  return settling
}

function opaqueEpoch(): string {
  // getRandomValues, not randomUUID: the console may be served over plain HTTP on a LAN,
  // where randomUUID does not exist.
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  return Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
}

function readMark(): string | null {
  try {
    return localStorage.getItem(PRINCIPAL_CHANNEL)
  } catch {
    return null
  }
}

function writeMark(epoch: string): void {
  try {
    localStorage.setItem(PRINCIPAL_CHANNEL, epoch)
  } catch {
    // Storage disabled: the channel still carries the change to tabs that are awake.
  }
}

/** Where the browser has no channel: a fresh value under the check key is a storage event in
 * every other tab. */
function writeCheck(): void {
  try {
    localStorage.setItem(CHECK_KEY, opaqueEpoch())
  } catch {
    // Storage disabled: the other tabs check when they wake.
  }
}

/** The shared channel, or null where the browser has none or refuses to open one (a privacy
 * setting can make the constructor throw): the console then mounts and the `storage` event
 * carries the change. */
function openChannel(): BroadcastChannel | null {
  if (typeof BroadcastChannel !== 'function') return null
  try {
    return new BroadcastChannel(PRINCIPAL_CHANNEL)
  } catch {
    return null
  }
}

/**
 * Who is signed in is one fact for every tab of the console, not one per tab.
 *
 * The session cookie is the browser's, shared by every tab, and a GET needs no CSRF token.
 * When one tab signs out, or another person signs in there, every other tab still held the
 * previous person's screen and cache, and its next reads were answered for the new person
 * and painted inside the previous person's shell.
 *
 * A tab whose principal changes (stores/session `principalEpoch` moves: sign-out, expiry, a
 * terminal 401, another session, whoami naming someone else) says so on a BroadcastChannel,
 * or through a `storage` event where BroadcastChannel does not exist, and leaves the same
 * opaque epoch in localStorage. A tab that hears it, or finds on waking (bfcache, a frozen or
 * throttled background tab) an epoch it does not know, ends its own principal the way a 401
 * does (`notifyUnauthorized`), so's isolation empties its cache and the routed tree
 * remounts. Then it asks the engine whose cookie the browser now holds and installs that
 * session: the tab lands on the new person's console, or stays on the sign-in page.
 */
export function syncPrincipalAcrossTabs(): () => void {
  // Every change this tab announced or heard of, not only the last: two changes that cross
  // (two tabs ending at the same moment) leave each tab having heard the other's, while the
  // mark keeps only the one written last. A tab that knew only its last epoch found its own
  // earlier one in the mark on its next wake and ended the console it held since. A handful
  // of 32-character strings per sign-in, gone with the page.
  const known = new Set<string>()
  const initial = readMark()
  if (initial) known.add(initial)
  // True while this tab applies a change it heard of: that change is not announced again.
  let applying = false
  // A later change supersedes an earlier re-check still in flight.
  let recheck = 0
  let recheckAbort: AbortController | null = null

  const channel = openChannel()

  const changedElsewhere = (epoch: string) => {
    if (known.has(epoch)) return
    known.add(epoch)
    endAndInstallCurrent()
  }

  // End this tab's principal, then install the session the browser's cookie carries now.
  function endAndInstallCurrent() {
    applying = true
    try {
      notifyUnauthorized()
    } finally {
      applying = false
    }
    recheckAbort?.abort()
    const controller = new AbortController()
    recheckAbort = controller
    const sequence = ++recheck
    const generation = useSessionStore.getState().credentialGeneration
    // Only the latest re-check installs, and only into a tab nobody signed in since.
    const isCurrent = () => {
      const s = useSessionStore.getState()
      return (
        sequence === recheck &&
        s.credentialGeneration === generation &&
        s.sessionId === null
      )
    }
    void currentBrowserSession(controller.signal)
      .then((session) => {
        if (session && isCurrent())
          useSessionStore.getState().setSession(session)
      })
      .catch(() => {
        // Unreachable or refused: the tab stays signed out, on the sign-in page.
      })
  }

  if (channel)
    channel.onmessage = (e: MessageEvent<unknown>) => {
      const m = e.data as { type?: unknown; epoch?: unknown } | null
      if (m?.type === 'principal-changed' && typeof m.epoch === 'string')
        changedElsewhere(m.epoch)
      else if (m?.type === 'principal-check') askEngine()
    }
  const onStorage = (e: StorageEvent) => {
    if (e.key === PRINCIPAL_CHANNEL && e.newValue) changedElsewhere(e.newValue)
    else if (e.key === CHECK_KEY && e.newValue) askEngine()
  }
  // With a channel the storage event would deliver every change twice.
  if (!channel) window.addEventListener('storage', onStorage)

  // A sign-in that completed by a full page load (single sign-on) is installed by page-load
  // recovery, which announces nothing: it cannot tell a sign-in from a new tab. And a browser
  // that keeps no mark leaves nothing to read. So a tab that wakes with no new mark asks the
  // engine whose session the cookie carries, and ends its principal when it is not the one
  // this tab holds. Not before page-load recovery is done, and never on a guess: an answer that
  // arrives after this tab's own credential changed, or no answer, changes nothing.
  let wakeCheck: AbortController | null = null
  const askEngine = () => {
    const s = useSessionStore.getState()
    if (!s.ready || s.engineUnreachable) return
    wakeCheck?.abort()
    const controller = new AbortController()
    wakeCheck = controller
    const { sessionId, credentialGeneration } = s
    const check = currentBrowserSession(controller.signal)
      .then((cookie) => {
        const now = useSessionStore.getState()
        if (
          controller.signal.aborted ||
          now.credentialGeneration !== credentialGeneration ||
          now.sessionId !== sessionId
        )
          return
        if ((cookie?.sessionId ?? null) !== sessionId) endAndInstallCurrent()
      })
      .catch(() => {
        // Unreachable or no answer: nothing can be told, and nothing is ended.
      })
      .finally(() => {
        if (settling === check) settling = null
      })
    settling = check
  }

  // A tab that slept may have missed the message. It reads the mark when it wakes, in the
  // same task, before the restored page is painted again; with no new mark it asks the engine.
  const onWake = () => {
    const mark = readMark()
    if (mark && !known.has(mark)) changedElsewhere(mark)
    else askEngine()
  }
  const onVisible = () => {
    if (document.visibilityState === 'visible') onWake()
  }
  window.addEventListener('pageshow', onWake)
  document.addEventListener('visibilitychange', onVisible)

  // The principal ended or changed here, or a person signed in here (from a tab that held no
  // session too): either is a change of person for every other tab. One store update, one
  // message.
  let epoch = useSessionStore.getState().principalEpoch
  let signIns = useSessionStore.getState().signInEpoch
  // Page-load recovery is done once the store is ready. When it installed a session, every
  // other tab checks whose session the cookie holds (see PrincipalCheck).
  let ready = useSessionStore.getState().ready
  const unsubscribe = useSessionStore.subscribe((s) => {
    if (!ready && s.ready) {
      ready = true
      if (s.sessionId !== null) {
        const check: PrincipalCheck = { type: 'principal-check' }
        if (channel) channel.postMessage(check)
        else writeCheck()
      }
    }
    if (s.principalEpoch === epoch && s.signInEpoch === signIns) return
    epoch = s.principalEpoch
    signIns = s.signInEpoch
    if (applying) return
    const message: PrincipalChanged = {
      type: 'principal-changed',
      epoch: opaqueEpoch(),
    }
    known.add(message.epoch)
    writeMark(message.epoch)
    channel?.postMessage(message)
  })

  return () => {
    unsubscribe()
    recheckAbort?.abort()
    wakeCheck?.abort()
    channel?.close()
    window.removeEventListener('storage', onStorage)
    window.removeEventListener('pageshow', onWake)
    document.removeEventListener('visibilitychange', onVisible)
  }
}
