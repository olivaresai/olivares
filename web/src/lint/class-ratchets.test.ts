// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// TWO COUNTS THAT ONLY FALL: TONE BOXES AND `text-[Npx]`.
//
// A tone box is a hand-made `bg-*-soft` + `border-*-line` string where `Notice` or
// `Badge` exists. A `text-[Npx]` is a size outside the type scale. Each baseline
// lists, per file of web/src, how many the file holds today. This file holds the
// baselines exact against the tree: a file over its count (a new site) fails, and
// so does a file under it (lower the number). That the baselines only fall across
// commits is scripts/check-class-ratchets.sh, which compares them with the merge
// base, so a pull request cannot raise a number in the diff that adds the site.
//
// The scanner runs on source with its comments blanked and counts what a person
// would: one tone box per string literal that holds both halves, one size per
// `text-[Npx]` token. `components/ui` defines the tone boxes, so it is not counted
// for them.
/// <reference types="node" />
import { existsSync, readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { HOLDS_EDITION_FOLDERS } from '@/test/edition-folders'
import { stripComments, walk } from '@/test/empty-state-census'
import toneBaseline from './tone-box-baseline.json'
import pxBaseline from './text-px-baseline.json'

type Counts = Record<string, number>

const SRC = resolve(__dirname, '..')

// prettier-ignore
const TONE_LINE = /(?<![\w-])border-[a-z]+(?:-[a-z]+)*-line(?![\w-])/
// prettier-ignore
const TONE_SOFT = /(?<![\w-])bg-[a-z]+(?:-[a-z]+)*-soft(?![\w-])/
// prettier-ignore
const LITERAL = /'[^'\\\n]*(?:\\.[^'\\\n]*)*'|"[^"\\\n]*(?:\\.[^"\\\n]*)*"|`[^`\\]*(?:\\.[^`\\]*)*`/g
const TEXT_PX = /(?<![\w-])text-\[\d+px\]/g

/** How many string literals of `source` carry both halves of a tone box. */
export function toneBoxes(source: string): number {
  let n = 0
  for (const [literal] of stripComments(source).matchAll(LITERAL))
    if (TONE_LINE.test(literal) && TONE_SOFT.test(literal)) n++
  return n
}

/** How many `text-[Npx]` tokens `source` names. */
export function textPx(source: string): number {
  return (stripComments(source).match(TEXT_PX) ?? []).length
}

const rel = (path: string) => relative(SRC, path).split('\\').join('/')
const isUi = (file: string) => rel(file).startsWith('components/ui/')

/** The files a count is taken from: product source, not tests or helpers. */
function product(): string[] {
  return walk(SRC, ['.ts', '.tsx']).filter((file) => {
    const path = rel(file)
    return !/\.test\.tsx?$/.test(path) && !path.startsWith('test/')
  })
}

/** Per file of web/src (as `src/...`), the files with a positive count. */
function census(files: string[], count: (source: string) => number): Counts {
  const out: Counts = {}
  for (const file of files) {
    const n = count(readFileSync(file, 'utf8'))
    if (n > 0) out[`src/${rel(file)}`] = n
  }
  return out
}

/** Every file whose count differs from the baseline, said both ways. */
function differences(now: Counts, baseline: Counts): string[] {
  const out: string[] = []
  const files = new Set([...Object.keys(now), ...Object.keys(baseline)])
  for (const file of files) {
    const was = baseline[file] ?? 0
    const is = now[file] ?? 0
    if (is > was) out.push(`${file}: ${was} -> ${is} (a new site)`)
    if (is < was) out.push(`${file}: ${was} -> ${is} (lower the baseline)`)
  }
  return out.sort()
}

/**
 * The baseline rows this tree is held to. The Community export withholds the Engineer and
 * Business folders and keeps the baselines whole, so there a row whose file is absent is
 * skipped; where the tree holds those folders, a row whose file is gone is stale.
 */
export function heldCounts(
  baseline: Counts,
  exists: (file: string) => boolean,
  holdsEditionFolders: boolean,
): Counts {
  if (holdsEditionFolders) return baseline
  const rows = Object.entries(baseline).filter(([file]) => exists(file))
  return Object.fromEntries(rows)
}

/** The baseline as this tree is held to it, a file being named `src/...` from web/. */
const held = (baseline: Counts): Counts =>
  heldCounts(
    baseline,
    (file) => existsSync(resolve(SRC, '..', file)),
    HOLDS_EDITION_FOLDERS,
  )

describe('the tone-box scanner (mutants first)', () => {
  it('counts a literal with both halves, in any order, with a variant prefix', () => {
    for (const src of [
      `const a = 'rounded border border-danger-line bg-danger-soft p-2'`,
      `<div className="bg-ok-soft hover:border-ok-line" />`,
      'const a = `p-2 border-warn-line ${x} bg-warn-soft`',
    ])
      expect(toneBoxes(src), src).toBe(1)
  })

  it('counts each literal once, not each token', () => {
    const src = `const a = 'border-bad-line bg-bad-soft'
const b = "border-ok-line bg-ok-soft"`
    expect(toneBoxes(src)).toBe(2)
  })

  it('does not count one half, a similar name or a comment', () => {
    for (const src of [
      `const a = 'border-danger-line p-2'`,
      `const a = 'bg-danger-soft p-2'`,
      `const a = 'border-danger-line'; const b = 'bg-danger-soft'`,
      `const a = 'x-border-danger-line bg-danger-soft-x'`,
      `// 'border-danger-line bg-danger-soft'\nconst a = 1`,
    ])
      expect(toneBoxes(src), src).toBe(0)
  })
})

describe('the text-px scanner (mutants first)', () => {
  it('counts each text-[Npx] token', () => {
    expect(textPx(`const a = 'text-[11px] hover:text-[12px]'`)).toBe(2)
    expect(textPx('const a = `text-[10px] ${x} text-[0px]`')).toBe(2)
  })

  it('does not count a rem size, a similar name or a comment', () => {
    for (const src of [
      `const a = 'text-[1.375rem]/7 text-body-l text-[var(--x)]'`,
      `const a = 'context-text-[11px] text-[11pt]'`,
      `// text-[11px]\nconst a = 1`,
    ])
      expect(textPx(src), src).toBe(0)
  })
})

describe('baseline rows of folders this tree withholds', () => {
  const baseline: Counts = { 'src/a.tsx': 2, 'src/features/withheld/b.tsx': 3 }
  const here = (file: string) => file === 'src/a.tsx'

  it('skips a row whose file is absent where the edition folders are withheld', () => {
    const held = heldCounts(baseline, here, false)
    expect(differences({ 'src/a.tsx': 2 }, held)).toEqual([])
  })

  it('keeps every row where the tree holds the edition folders', () => {
    expect(heldCounts(baseline, here, true)).toEqual(baseline)
  })

  it('keeps a present row, so a present stale one still fails', () => {
    const held = heldCounts(baseline, here, false)
    expect(differences({}, held)).toEqual([
      'src/a.tsx: 2 -> 0 (lower the baseline)',
    ])
  })
})

describe('the baselines only fall', () => {
  it('lists their files sorted, as src paths, with positive whole counts', () => {
    const baselines: Counts[] = [toneBaseline, pxBaseline]
    for (const baseline of baselines) {
      const files = Object.keys(baseline)
      expect(files).toEqual([...files].sort())
      for (const file of files) {
        const n = baseline[file]
        expect(file.startsWith('src/'), file).toBe(true)
        expect(Number.isInteger(n) && n > 0, file).toBe(true)
      }
    }
  })

  it('holds the hand-made tone boxes exact, outside components/ui', () => {
    const files = product().filter((file) => !isUi(file))
    const now = census(files, toneBoxes)
    expect(differences(now, held(toneBaseline))).toEqual([])
  })

  it('holds the text-[Npx] sizes exact, across the product source', () => {
    const now = census(product(), textPx)
    expect(differences(now, held(pxBaseline))).toEqual([])
  })
})
