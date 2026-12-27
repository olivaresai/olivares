// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useState, useSyncExternalStore } from 'react'
import {
  readSessionDraft,
  subscribeSessionDrafts,
  writeSessionDraft,
} from '@/lib/session-drafts'

/** The words of the message being written, kept outside React: only what shows them is
 * drawn again with every key. What acts on them reads them when it acts. */
export interface DraftWords {
  read: () => string
  write: (next: string) => void
  subscribe: (heard: () => void) => () => void
}

/** The words saved under the draft's address. */
function savedWords(draftKey: string): DraftWords {
  return {
    read: () => readSessionDraft(draftKey),
    write: (next) => void writeSessionDraft(draftKey, next),
    subscribe: subscribeSessionDrafts,
  }
}

/** Without a scoped address there is nowhere to save: this composer holds its own text only. */
function unsavedWords(): DraftWords {
  let text = ''
  const listeners = new Set<() => void>()
  return {
    read: () => text,
    write: (next) => {
      text = next
      listeners.forEach((heard) => heard())
    },
    subscribe: (heard) => {
      listeners.add(heard)
      return () => listeners.delete(heard)
    },
  }
}

/** The words of one composer, which is replaced whole when its draft's address changes. */
export function useDraftWords(draftKey: string | null): DraftWords {
  const [words] = useState(() =>
    draftKey === null ? unsavedWords() : savedWords(draftKey),
  )
  return words
}

/** What `of` makes of the words. The caller is drawn again only when that changes, so it
 * answers a plain value: a string, a boolean or null. */
export function useOfWords<T extends string | boolean | null>(
  words: DraftWords,
  of: (text: string) => T,
): T {
  return useSyncExternalStore(words.subscribe, () => of(words.read()))
}
