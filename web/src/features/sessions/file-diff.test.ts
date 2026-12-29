// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import { fileDiff } from './file-diff'

const drawn = (before: string, after: string) => {
  const { lines, numbers } = fileDiff(before, after)
  return lines.map((line, i) =>
    line === '@' ? line : `${numbers?.[i]}${line}`,
  )
}
const text = (lines: string[]) => `${lines.join('\n')}\n`
const thirty = Array.from({ length: 30 }, (_, i) => `l${i + 1}`)

describe('fileDiff', () => {
  it('numbers a removed line in the old text and an added one in the new', () => {
    expect(drawn('a\nb\nc\n', 'a\nB\nB2\nc\n')).toEqual([
      '1 a',
      '2-b',
      '2+B',
      '3+B2',
      '4 c',
    ])
    expect(fileDiff('a\nb\nc\n', 'a\nB\nB2\nc\n')).toMatchObject({
      added: 2,
      removed: 1,
    })
  })

  it('keeps three unchanged lines around each change and marks what it leaves out', () => {
    const changed = [...thirty]
    changed[4] = 'five'
    changed[24] = 'twenty-five'
    expect(drawn(text(thirty), text(changed))).toEqual([
      ...['2 l2', '3 l3', '4 l4', '5-l5', '5+five', '6 l6', '7 l7', '8 l8'],
      '@',
      ...['22 l22', '23 l23', '24 l24', '25-l25', '25+twenty-five'],
      ...['26 l26', '27 l27', '28 l28'],
    ])
  })

  it('draws the lines between two near changes once', () => {
    const changed = [...thirty]
    changed[4] = 'A'
    changed[7] = 'B'
    expect(drawn(text(thirty), text(changed))).toEqual([
      ...['2 l2', '3 l3', '4 l4', '5-l5', '5+A', '6 l6', '7 l7'],
      ...['8-l8', '8+B', '9 l9', '10 l10', '11 l11'],
    ])
  })

  it('says a new file is all added and an emptied one all removed', () => {
    expect(drawn('', 'a\nb\n')).toEqual(['1+a', '2+b'])
    expect(drawn('a\nb\n', '')).toEqual(['1-a', '2-b'])
  })

  it('takes a line added at the end for that line alone, with or without a final newline', () => {
    expect(drawn('a\n', 'a\nb\n')).toEqual(['1 a', '2+b'])
    expect(drawn('a', 'a\nb')).toEqual(['1 a', '2+b'])
    // Only the final newline changed: the empty line it leaves is what changed.
    expect(drawn('a', 'a\n')).toEqual(['1 a', '2+'])
  })

  it('has no line for equal texts', () => {
    expect(fileDiff('a\n', 'a\n')).toEqual({
      added: 0,
      removed: 0,
      lines: [],
      numbers: [],
    })
  })
})
