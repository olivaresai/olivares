// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState } from 'react'

/** What a save carries from its press: the stored version the person had been told of, and
 * what their form held. */
export interface HeldPress {
  seen: string
  draft: string
  owner: string | null
}

/** The save found a version the person has not been told of, and wrote nothing. */
class NewerVersionError extends Error {}

/**
 * A form over one stored thing that more than one person edits, for a write that the server
 * takes without asking which version it replaces. The form follows the stored version while
 * the person changed nothing. Once they did, their fields stay: `newer` says that somebody
 * else saved meanwhile, and the form offers to `load` that version or to save over it.
 *
 * A save carries `now` from its press and calls `check` before it writes, so a version saved
 * behind the open page, or during a step-up, is never replaced unsaid; `refused` tells that
 * refusal from any other error. `saved` says which version the person's own save made.
 *
 * `latest` is the newest read. `draft` is what the fields hold and `draftOf` what they hold
 * when `fill` puts a stored value in them. `owner` is the organization the thing belongs to:
 * another one's opens as it is stored, so what was typed for one is never shown or saved in
 * the other, and the form stays mounted, so a save of the first that still waits is sent.
 */
export function useHeldVersion<T>({
  latest,
  versionOf,
  draft,
  draftOf,
  fill,
  stored,
  reread,
  owner = null,
}: {
  latest: T
  versionOf: (value: T) => string
  draft: string
  draftOf: (value: T) => string
  fill: (value: T) => void
  /** Reads which version is stored now, in the tenant the save was pressed in. */
  stored: (tenant: string | null) => Promise<string>
  /** Reads the page's own data again. */
  reread: () => unknown
  owner?: string | null
}) {
  const [held, setHeld] = useState({ owner, value: latest })
  const [sent, setSent] = useState<{
    draft: string
    version: string
    owner: string | null
  } | null>(null)
  const mine = sent?.owner === owner ? sent : null
  const seen = versionOf(latest)
  const moved = seen !== versionOf(held.value)
  const another = held.owner !== owner
  const unsaved =
    !another &&
    draft !== draftOf(held.value) &&
    draft !== draftOf(latest) &&
    draft !== mine?.draft
  // Their own save is what is stored: the fields take it as the server wrote it, unless they
  // went on typing while it was sent.
  if (another || mine?.version === seen || (moved && !unsaved)) {
    setHeld({ owner, value: latest })
    setSent(null)
    if (!unsaved) fill(latest)
  }
  return {
    /** Somebody else saved while the person was changing the form. */
    newer: moved && unsaved,
    /** The form holds something the stored version does not. */
    changed: draft !== draftOf(latest),
    now: { seen, draft, owner } satisfies HeldPress,
    load: () => {
      setHeld({ owner, value: latest })
      fill(latest)
    },
    check: async (press: HeldPress, tenant: string | null) => {
      const version = await stored(tenant)
      if (version !== press.seen && version !== mine?.version)
        throw new NewerVersionError('a newer version is stored')
    },
    refused: (error: unknown): boolean => {
      if (!(error instanceof NewerVersionError)) return false
      void reread()
      return true
    },
    saved: (press: HeldPress, version: string) =>
      setSent({ draft: press.draft, version, owner: press.owner }),
  }
}
