// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A SCROLLABLE AREA THAT TAKES A TAB STOP HAS A NAME (WCAG 4.1.2, 2.1.1).
//
// A region a keyboard can scroll is focusable (`tabIndex={0}`), and a focusable element with no name
// is announced as «group» or nothing. found five such areas (the markdown table, the code
// line, ...); each now has an `aria-label`. This reads every product file for an element that is
// focusable and scrolls (`overflow-auto`, `-x-auto`, `-y-auto`, `-scroll`) and asks for its name.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')
const SCROLL = /overflow-(?:auto|x-auto|y-auto|scroll|x-scroll|y-scroll)/
const NAMED = /aria-label=|aria-labelledby=/
const NATIVE = new Set(['button', 'a', 'input', 'textarea', 'select'])

interface Tag {
  name: string
  text: string
  line: number
}

/** The opening tags of a source, each with its attributes, keeping braces and quotes in step. */
function openingTags(source: string): Tag[] {
  const tags: Tag[] = []
  const start = /<([a-z][\w-]*)(?=[\s/>])/g
  for (let m = start.exec(source); m; m = start.exec(source)) {
    let depth = 0
    let quote = ''
    let i = m.index + m[0].length
    for (; i < source.length; i++) {
      const c = source[i]
      if (quote) {
        if (c === '\\') i++
        else if (c === quote) quote = ''
      } else if (depth === 0 && (c === '"' || c === "'")) quote = c
      else if (c === '{') depth++
      else if (c === '}') depth--
      else if (c === '>' && depth === 0 && source[i - 1] !== '=') break
    }
    tags.push({
      name: m[1],
      text: source.slice(m.index, i + 1),
      line: source.slice(0, m.index).split('\n').length,
    })
  }
  return tags
}

/** The scrollable tab stops of a source, with whether each has a name. */
function scrollers(source: string): Array<Tag & { named: boolean }> {
  return openingTags(source)
    .filter(
      (tag) =>
        !NATIVE.has(tag.name) &&
        /tabIndex=\{0\}/.test(tag.text) &&
        SCROLL.test(tag.text),
    )
    .map((tag) => ({ ...tag, named: NAMED.test(tag.text) }))
}

describe('scrollable areas that take a tab stop', () => {
  it('are all named', () => {
    const unnamed: string[] = []
    let found = 0
    for (const file of walk(SRC, ['.tsx'])) {
      if (/\.test\.tsx$/.test(file)) continue
      const rel = relative(SRC, file).split('\\').join('/')
      for (const area of scrollers(readFileSync(file, 'utf8'))) {
        found++
        if (!area.named) unnamed.push(`${rel}:${area.line} <${area.name}>`)
      }
    }
    // A scan that finds nothing reads as clean: there are at least the logs, the table region and
    // the code lines.
    expect(found).toBeGreaterThanOrEqual(8)
    expect(unnamed).toEqual([])
  })

  it('are found when unnamed and when named (the control positive)', () => {
    const bare = '<div tabIndex={0} className="overflow-auto">x</div>'
    const named =
      '<div tabIndex={0} className="overflow-x-auto" aria-label="Table">x</div>'
    const native = '<button tabIndex={0} className="overflow-auto">x</button>'
    expect(scrollers(bare).map((a) => a.named)).toEqual([false])
    expect(scrollers(named).map((a) => a.named)).toEqual([true])
    expect(scrollers(native)).toEqual([])
  })
})
