// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// TEXT IS NEVER DIMMED WITH OPACITY (WCAG 1.4.3).
//
// `text-muted-foreground/60` paints the muted ink at 60% over whatever is behind it: 3.14:1
// on the light canvas, 2.72:1 on black. The static pair check cannot see a class held in a
// lookup table, so this reads the sources instead. No file dims text: the baseline is empty,
// so a new dimmed class is a failure, not a count to raise.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { stripComments, walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')

/** An ink token with an opacity suffix, as a class: `text-muted-foreground/60`, `md:text-text-2/70`. */
const DIMMED =
  /(?<![\w-])text-(?:muted-foreground|text-[123]|foreground|text)\/\d+/g

/** Files that still dim text, with how many times. None: the count only falls, and it is zero. */
const BASELINE: Readonly<Record<string, number>> = {}

/** The text of `@keyframes <name>` with its frames, or null when the stylesheet has none. */
function keyframes(css: string, name: string): string | null {
  const source = css.replace(/\/\*[\s\S]*?\*\//g, '')
  const start = source.search(new RegExp(`@keyframes\\s+${name}\\s*\\{`))
  if (start === -1) return null
  let depth = 0
  for (let i = source.indexOf('{', start); i < source.length; i++) {
    if (source[i] === '{') depth++
    else if (source[i] === '}' && --depth === 0)
      return source.slice(start, i + 1)
  }
  return null
}

describe('text dimmed with opacity', () => {
  it('is only in the committed baseline, which only falls', () => {
    const wrong: string[] = []
    for (const file of walk(SRC, ['.ts', '.tsx'])) {
      if (/\.test\.tsx?$/.test(file)) continue
      const rel = relative(SRC, file).split('\\').join('/')
      const n = (stripComments(readFileSync(file, 'utf8')).match(DIMMED) ?? [])
        .length
      const allowed = BASELINE[rel] ?? 0
      if (n !== allowed) wrong.push(`${rel}: ${n} found, baseline ${allowed}`)
    }
    expect(wrong).toEqual([])
  })

  it('leaves session text at full ink: a reason, a source and a refetched panel are not faded', () => {
    // `opacity-N` on a span dims its text the same way. The one left in the card is a
    // decorative icon (a graphic, 3:1).
    const dimmed = (rel: string) =>
      stripComments(readFileSync(resolve(SRC, rel), 'utf8')).match(
        /(?<![\w-])opacity-(?!0\b|100\b)\d+/g,
      ) ?? []
    expect(dimmed('features/sessions/session-activity.tsx')).toEqual([])
    expect(dimmed('features/sessions/timeline.tsx')).toEqual([])
    expect(dimmed('features/sessions/session-card.tsx')).toEqual(['opacity-50'])
  })

  it('finds a dimmed class and ignores a plain one (the control positive)', () => {
    const dimmed = "cn('text-muted-foreground/60', 'hover:text-text-2/70')"
    const plain = "cn('text-muted-foreground', 'bg-text/8', 'text-text-3')"
    expect(dimmed.match(DIMMED)).toHaveLength(2)
    expect(plain.match(DIMMED)).toBeNull()
  })

  it('lets content enter at full ink: the mount-in keyframes move it and never fade it', () => {
    // A fade from opacity 0 shows every word of a section below its contrast until the fade
    // ends: axe on /dashboards measured the sections' captions at 2.04 to 4.11 against 4.5:1
    // while they entered. `.animate-enter` (the dashboard sections) and `.feed-enter` (new
    // ledger rows) carry text, so their keyframes are a transform alone.
    const css = readFileSync(resolve(SRC, 'index.css'), 'utf8')
    for (const name of ['enter', 'feed-enter']) {
      const frames = keyframes(css, name)
      expect(frames, `@keyframes ${name} in src/index.css`).not.toBeNull()
      expect(frames, `@keyframes ${name}`).toMatch(/transform\s*:/)
      expect(frames, `@keyframes ${name}`).not.toMatch(/opacity\s*:/)
    }
    // The control: a fade is read where there is one, and a comment is not a frame.
    const planted =
      '/* opacity: 0 */ @keyframes enter { from { opacity: 0; } to { opacity: 1; } }'
    expect(keyframes(planted, 'enter')).toMatch(/opacity\s*:/)
    expect(
      keyframes('/* @keyframes enter { opacity: 0 } */', 'enter'),
    ).toBeNull()
  })
})
