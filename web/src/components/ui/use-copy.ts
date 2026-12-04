// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useCallback, useEffect, useRef, useState } from 'react'

export type CopyState = 'idle' | 'copied' | 'failed'

/**
 * The console's one way onto the clipboard (a secret goes through the vault's
 * copySecret, a terminal's selection through its store). Resolves false when the
 * browser refused the write or the page has no clipboard (an insecure context).
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

/**
 * Copies text that is still being read. THE CLICK'S PERMISSION TO WRITE LASTS A MOMENT:
 * Safari and Firefox refuse a write that comes after the reads, so a ClipboardItem given
 * the pending text is written inside the click and filled when it resolves. A browser
 * without ClipboardItem writes the text once it arrives. Rejects with the browser's
 * reason, so the caller can say why.
 */
export function copyPendingText(text: Promise<string>): Promise<void> {
  try {
    if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write)
      return navigator.clipboard.write([
        new ClipboardItem({
          'text/plain': text.then((t) => new Blob([t], { type: 'text/plain' })),
        }),
      ])
    return text.then((t) => navigator.clipboard.writeText(t))
  } catch (err: unknown) {
    // A browser that throws while building the write still gets its reason said.
    return Promise.reject(err)
  }
}

/** Writes text to the clipboard and remembers, for four seconds, whether it could. */
export function useCopy(): {
  state: CopyState
  copy: (text: string) => Promise<void>
} {
  const [state, setState] = useState<CopyState>('idle')
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current)
    },
    [],
  )
  const copy = useCallback(async (text: string) => {
    setState((await copyText(text)) ? 'copied' : 'failed')
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => setState('idle'), 4000)
  }, [])
  return { state, copy }
}

/**
 * A «copied» mark that turns itself off after `ms`. THE TIMER DIES WITH ITS COMPONENT: a bare
 * `setTimeout(() => setCopied(false))` outlives an unmount and then calls into React with no
 * document left (vitest: «window is not defined» after a test file's environment is torn down,
 * main-suite run 43883289034 from work-panes.test.tsx through RefChip). A second mark restarts it.
 */
export function useBriefFlag(ms: number): [boolean, () => void] {
  const [on, setOn] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(
    () => () => {
      if (timer.current) clearTimeout(timer.current)
    },
    [],
  )
  const mark = useCallback(() => {
    setOn(true)
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => setOn(false), ms)
  }, [ms])
  return [on, mark]
}
