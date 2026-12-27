// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { readSessionDraft, writeSessionDraft } from '@/lib/session-drafts'

/** The text a person typed over a file and has not saved, and what it started from: the
 * file's version, which ends with the server's process, and the hash of its bytes, which
 * does not. */
export interface FileDraft {
  value: string
  version?: string
  sha256?: string
}

/*
 * An edit is kept under the session prompt's own rules (lib/session-drafts): this person,
 * this organization, this tab, one day, gone at sign-out. The address names the folder and
 * the file; `sessionDraftKey` makes it, with `fileDraftName` as the thing drafted.
 */
export const fileDraftName = (workspace: string, path: string) =>
  `file:${workspace}:${path}`

export function parseFileDraft(text: string): FileDraft | null {
  if (!text) return null
  try {
    const draft = JSON.parse(text) as Partial<FileDraft> | null
    return typeof draft?.value === 'string'
      ? {
          value: draft.value,
          version:
            typeof draft.version === 'string' ? draft.version : undefined,
          sha256: typeof draft.sha256 === 'string' ? draft.sha256 : undefined,
        }
      : null
  } catch {
    return null
  }
}

export const readFileDraft = (key: string | null) =>
  parseFileDraft(readSessionDraft(key))

export function keepFileDraft(key: string | null, draft: FileDraft): void {
  writeSessionDraft(
    key,
    JSON.stringify({
      value: draft.value,
      version: draft.version,
      sha256: draft.sha256,
    }),
  )
}

export function forgetFileDraft(key: string | null): void {
  writeSessionDraft(key, '')
}

/** After a save: what it wrote is no longer unsaved, and text typed while it ran starts
 * from the version it made. */
export function settleFileDraft(
  key: string | null,
  saved: FileDraft,
  written: { etag?: string; sha256: string },
): void {
  const kept = readFileDraft(key)
  if (!kept) return
  if (kept.value === saved.value) forgetFileDraft(key)
  else if (kept.version === saved.version)
    keepFileDraft(key, {
      value: kept.value,
      version: written.etag ?? kept.version,
      sha256: written.sha256,
    })
}
