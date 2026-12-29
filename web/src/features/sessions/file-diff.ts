// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LINES A FILE CHANGED, from its two texts: what the Changes list shows under a row.
// The same library compares them as in the large view (components/ui/code-diff.tsx), so the
// two never disagree on what changed.
import { Chunk } from '@codemirror/merge'
import { Text } from '@codemirror/state'
import type { ConversationItem } from './conversation-frames'

/** The unchanged lines kept before and after each change. */
const CONTEXT = 3
/** How far the library looks for the shortest diff, as the large view's own default. */
const SCAN_LIMIT = 500

/** The lines a change covers in one text, numbered from 1; `end` is the line after the last. */
function linesAt(doc: Text, from: number, to: number) {
  if (doc.length === 0) return { start: 1, end: 1 }
  const start = doc.lineAt(Math.min(from, doc.length)).number
  if (from === to) return { start, end: start }
  return { start, end: doc.lineAt(Math.min(to - 1, doc.length)).number + 1 }
}

/** The last line of a text: the empty one a final newline leaves is not one of the file's. */
function lastLine(doc: Text): number {
  const empty = doc.line(doc.lines).length === 0
  return empty ? doc.lines - 1 : doc.lines
}

/**
 * One file before and after as one list of lines, each marked `+`, `-` or ` ` and numbered in
 * its own text; `@` stands where unchanged lines were left out. No line for equal texts.
 */
export function fileDiff(
  original: string,
  modified: string,
): NonNullable<ConversationItem['toolDiff']> {
  const before = Text.of(original.split('\n'))
  const after = Text.of(modified.split('\n'))
  const changes = Chunk.build(before, after, { scanLimit: SCAN_LIMIT }).map(
    (chunk) => {
      const old = linesAt(before, chunk.fromA, chunk.toA)
      const now = linesAt(after, chunk.fromB, chunk.toB)
      const both = () => old.start < old.end && now.start < now.end
      // The library also takes the line beside a change at the end of a file: a line that is
      // the same in both texts did not change.
      while (
        both() &&
        before.line(old.start).text === after.line(now.start).text
      ) {
        old.start++
        now.start++
      }
      while (
        both() &&
        before.line(old.end - 1).text === after.line(now.end - 1).text
      ) {
        old.end--
        now.end--
      }
      // The empty line a final newline leaves counts only when it is all that changed.
      if (now.end - 1 > lastLine(after) && now.end - now.start > 1) now.end--
      if (old.end - 1 > lastLine(before) && old.end - old.start > 1) old.end--
      return { old, now }
    },
  )
  const lines: string[] = []
  const numbers: number[] = []
  const put = (sign: string, doc: Text, start: number, end: number) => {
    for (let n = start; n < end; n++) {
      lines.push(sign + doc.line(n).text)
      numbers.push(n)
    }
  }
  // The first line of the changed text not yet put in the list.
  let next = 1
  changes.forEach(({ old, now }, i) => {
    const start = Math.max(next, now.start - CONTEXT)
    if (lines.length > 0 && start > next) {
      lines.push('@')
      numbers.push(Number.NaN)
    }
    put(' ', after, start, now.start)
    put('-', before, old.start, old.end)
    put('+', after, now.start, now.end)
    next = Math.max(
      now.end,
      Math.min(
        now.end + CONTEXT,
        lastLine(after) + 1,
        changes[i + 1]?.now.start ?? Infinity,
      ),
    )
    put(' ', after, now.end, next)
  })
  return {
    added: lines.filter((line) => line[0] === '+').length,
    removed: lines.filter((line) => line[0] === '-').length,
    lines,
    numbers,
  }
}
