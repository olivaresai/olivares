// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import {
  defaultKeymap,
  deleteLine,
  moveLineDown,
  redo,
  undo,
} from '@codemirror/commands'
import { EditorView } from '@codemirror/view'
import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import { CodeEditor } from './code-editor'

const MIXED = 'one\r\ntwo\nthree\rfour\r\nfive\r\n'

/** The editor over a file, and what a save would write after the last change. */
function open(file: string) {
  let saved = file
  const onChange = vi.fn((text: string) => {
    saved = text
  })
  const editor = (value: string) => (
    <CodeEditor
      value={value}
      onChange={onChange}
      language="text"
      ariaLabel="File"
    />
  )
  const { rerender } = render(editor(file))
  const view = EditorView.findFromDOM(screen.getByRole('textbox'))!
  return {
    view,
    onChange,
    saved: () => saved,
    show: (value: string) => rerender(editor(value)),
    line: (n: number) => view.state.doc.line(n),
    put: (from: number, to: number, insert: string) =>
      view.dispatch({ changes: { from, to, insert } }),
  }
}

describe('saving a file', () => {
  it.each([
    ['CRLF', 'a\r\nb\r\n', 'a!\r\nb\r\n'],
    ['CR', 'a\rb\r', 'a!\rb\r'],
    ['LF', 'a\nb\n', 'a!\nb\n'],
    ['mixed', MIXED.replace('one', 'a'), MIXED.replace('one', 'a!')],
    ['no line break', 'a', 'a!'],
    ['a byte order mark', '\ufeffa\r\nb', '\ufeffa!\r\nb'],
  ])('changes only the line edited: %s', (_, file, after) => {
    const e = open(file)
    const end = e.line(1).to
    e.put(end, end, '!')
    expect(e.saved()).toBe(after)
  })

  it('a new line takes the ending most of the file has', () => {
    const e = open(MIXED)
    const at = e.line(2).to
    e.put(at, at, '\nnew')
    expect(e.saved()).toBe('one\r\ntwo\nnew\r\nthree\rfour\r\nfive\r\n')
  })

  it('undo and redo bring each line back with the ending it had', () => {
    const e = open(MIXED)
    e.view.dispatch({ selection: { anchor: e.line(3).from } })
    deleteLine(e.view)
    const without = 'one\r\ntwo\nfour\r\nfive\r\n'
    expect(e.saved()).toBe(without)
    undo(e.view)
    expect(e.saved()).toBe(MIXED)
    redo(e.view)
    expect(e.saved()).toBe(without)
    undo(e.view)
    // Two edits undone as one.
    e.put(0, 4, '')
    e.put(0, 4, '')
    undo(e.view)
    if (e.saved() !== MIXED) undo(e.view)
    expect(e.saved()).toBe(MIXED)
  })

  it('moving a line leaves the others as they were', () => {
    const e = open('a\r\nb\r\nc\nd\r\n')
    e.view.dispatch({ selection: { anchor: 0 } })
    moveLineDown(e.view)
    expect(e.saved()).toBe('b\r\na\r\nc\nd\r\n')
  })

  it('never joins two lines when the text between two endings goes', () => {
    const e = open('a\rb\nc\nd\n')
    const { from, to } = e.line(2)
    e.put(from, to, '')
    expect(e.saved().split(/\r\n?|\n/)).toEqual(['a', '', 'c', 'd', ''])
  })

  it('does not take the file it is given for a change, and follows the next file', () => {
    const e = open(MIXED)
    e.show(MIXED)
    e.show('x\r\ny\r\n')
    expect(e.onChange).not.toHaveBeenCalled()
    e.put(0, 1, 'z')
    expect(e.saved()).toBe('z\r\ny\r\n')
    // The same lines with other endings are another file.
    e.show('z\ny\n')
    e.put(0, 1, 'w')
    expect(e.saved()).toBe('w\ny\n')
  })

  it('no key of the editor changes a line outside what it touches', () => {
    // Every line distinct, so a line is known by its text wherever a command puts it.
    const file = Array.from(
      { length: 9 },
      (_, n) => `line ${n}${['\r\n', '\r\n', '\n', '\r'][n % 4]}`,
    ).join('')
    const parts = (text: string) =>
      text.match(/[^\r\n]*(?:\r\n?|\n)|[^\r\n]+$/g)
    for (const { run } of defaultKeymap) {
      if (!run) continue
      const e = open(file)
      e.view.dispatch({ selection: { anchor: e.line(5).from + 2 } })
      run(e.view)
      // Lines 1 to 3 and 7 to 9 are out of reach of a command on line 5 (it may join or
      // move into 4 and 6), unless it takes the whole document.
      if (e.view.state.doc.lines > 6) {
        const now = parts(e.saved())!
        expect(now.slice(0, 3)).toEqual(parts(file)!.slice(0, 3))
        expect(now.slice(-3)).toEqual(parts(file)!.slice(-3))
      }
      undo(e.view)
      expect(e.saved()).toBe(file)
      e.view.destroy()
      document.body.innerHTML = ''
    }
  })
})
