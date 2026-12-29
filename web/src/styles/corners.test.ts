// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A CORNER FOLLOWS THE SIZE OF ITS PART.
//
// A card's corner is 16 px, half of a 32 px box: a mark or a row that takes it is drawn as a
// circle or a pill. A part of 48 px or less takes `rounded-tile`, `rounded-ctl` or a corner of
// its own. The check reads the sizes a class string states; a row that is short only because
// its text is, is for the eye.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { stripComments, walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

const CARD_CORNER = /^rounded-(?:card|panel|lg|\d?xl)$/
const SIZE = /^(?:size|h|min-h)-(?:(\d+(?:\.\d+)?)|\[(\d+(?:\.\d+)?)px\])$/

/** The class strings of a source that state a size of 48 px or less and take the card's corner. */
function tooRound(source: string): string[] {
  const strings = stripComments(source).matchAll(/(["'`])([^"'`]*)\1/g)
  return [...strings]
    .map(([, , text]) => text.trim().split(/\s+/))
    .filter(
      (classes) =>
        classes.some((c) => CARD_CORNER.test(c)) &&
        classes.some((c) => {
          const [, step, px] = SIZE.exec(c) ?? []
          const size = px ? Number(px) : Number(step ?? 0) * 4
          return size > 0 && size <= 48
        }),
    )
    .map((classes) => classes.join(' '))
}

describe('corners follow the size of the part', () => {
  it('finds a small box with the corner of a card, and leaves the rest alone', () => {
    expect(tooRound(`<i className="grid size-7 rounded-lg" />`)).toHaveLength(1)
    expect(tooRound(`cn('min-h-9 w-full rounded-card')`)).toHaveLength(1)
    expect(tooRound(`cn('h-[40px] rounded-2xl')`)).toHaveLength(1)
    expect(
      tooRound(`
        cn('size-7 rounded-[8px]', 'size-10 rounded-tile', 'h-9 rounded-ctl')
        cn('h-28 rounded-card', 'min-h-0 rounded-card p-3 [&_svg]:size-4')
        // className="size-7 rounded-lg"
      `),
    ).toEqual([])
  })

  it('draws no small part with the corner of a card', () => {
    const files = walk(SRC, ['.ts', '.tsx']).filter((f) => !/\.test\./.test(f))
    expect(files.length).toBeGreaterThan(300)
    expect(
      files.flatMap((file) =>
        tooRound(readFileSync(file, 'utf8')).map(
          (classes) => `${relative(SRC, file)}: ${classes}`,
        ),
      ),
    ).toEqual([])
  })
})
