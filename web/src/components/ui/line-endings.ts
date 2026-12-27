// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// CodeMirror holds a document as lines and joins them with "\n". A file may end its lines
// with "\r\n" or "\r", or mix them, and saving must not rewrite a line nobody touched. So
// the editor remembers the ending most lines of the file have, and marks each line break
// that differs. The marks move with the text; a break the person makes is a usual one.
import { invertedEffects } from '@codemirror/commands'
import {
  RangeSet,
  RangeValue,
  StateEffect,
  StateField,
  type EditorState,
  type Extension,
  type Range,
  type Transaction,
} from '@codemirror/state'

/** A line break that is not the file's usual one. Text typed beside it stays outside it. */
class Ending extends RangeValue {
  startSide = 1
  endSide = -1
  readonly text: string
  constructor(text: string) {
    super()
    this.text = text
  }
  override eq(other: RangeValue): boolean {
    return other instanceof Ending && other.text === this.text
  }
}

interface Endings {
  usual: string
  others: RangeSet<Ending>
}

function endingsOf(text: string): Endings {
  const breaks = [...text.matchAll(/\r\n?|\n/g)]
  const count = new Map<string, number>()
  for (const [ending] of breaks) count.set(ending, (count.get(ending) ?? 0) + 1)
  let usual = '\n'
  for (const [ending, n] of count)
    if (n > (count.get(usual) ?? 0)) usual = ending
  const others: Range<Ending>[] = []
  // The document has one character for each break, "\r\n" included.
  let shorter = 0
  for (const { 0: ending, index } of breaks) {
    const at = index - shorter
    if (ending !== usual) others.push(new Ending(ending).range(at, at + 1))
    shorter += ending.length - 1
  }
  return { usual, others: RangeSet.of(others) }
}

/** The endings after a change. A change that starts at the end of a line leaves that line
 * its own ending: what it removes is the lines after it, and what it adds are new ones. */
function changed({ usual, others }: Endings, tr: Transaction): Endings {
  const before = tr.startState.doc
  const set = new Map<number, string>()
  tr.changes.iterChanges((fromA, toA, fromB, toB, inserted) => {
    const line = before.lineAt(fromA)
    if (fromA !== line.to || line.number === before.lines) return
    let own = usual
    others.between(fromA, fromA + 1, (from, _, ending) => {
      if (from === fromA) own = ending.text
    })
    // New lines after it: the old break now ends the last of them.
    if (fromA === toA && inserted.lines > 1) set.set(toB, usual)
    const now = tr.newDoc.lineAt(fromB)
    if (now.number < tr.newDoc.lines) set.set(now.to, own)
  })
  return {
    usual,
    others: others.map(tr.changes).update({
      filter: (from) => !set.has(from),
      add: [...set]
        .filter(([, ending]) => ending !== usual)
        .map(([at, ending]) => new Ending(ending).range(at, at + 1)),
      sort: true,
    }),
  }
}

const setEndings = StateEffect.define<Endings>()

const endings = StateField.define<Endings>({
  create: () => endingsOf(''),
  update(value, tr) {
    let next = tr.docChanged ? changed(value, tr) : value
    for (const effect of tr.effects)
      if (effect.is(setEndings)) next = effect.value
    return next
  },
})

/** Keeps the endings of `text`, the document the editor opens with. Undo brings a line
 * back with the ending it had. */
export const lineEndings = (text: string): Extension => [
  endings.init(() => endingsOf(text)),
  invertedEffects.of((tr) =>
    tr.docChanged ? [setEndings.of(tr.startState.field(endings))] : [],
  ),
]

/** For the transaction that replaces the whole document with `text`. */
export const endingsFor = (text: string) => setEndings.of(endingsOf(text))

/** The document as the file has it, each line with its own ending. */
export function fileText(state: EditorState): string {
  const { usual, others } = state.field(endings)
  if (others.size === 0) return state.doc.sliceString(0, undefined, usual)
  const mark = others.iter()
  let text = ''
  let last = ''
  for (let n = 1; n <= state.doc.lines; n++) {
    const line = state.doc.line(n)
    text += line.text
    if (n === state.doc.lines) break
    while (mark.value && mark.from < line.to) mark.next()
    let ending = mark.value && mark.from === line.to ? mark.value.text : usual
    // An emptied line after a lone "\r" must not turn the two breaks into one "\r\n".
    if (last === '\r' && !line.length && ending === '\n') ending = '\r\n'
    text += ending
    last = ending
  }
  return text
}
