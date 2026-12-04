// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE MENU IS 220 PX ( V30). The primitive sets `min-w-[220px]`, and `cn()` is
// tailwind-merge, so a caller that writes its own `min-w-*` or `w-*` on a menu's content
// replaces it: the theme menu on the sign-in page stayed 160 px. The primitive owns the width
// (a menu with a longer label still grows to fit it); this scan reads every shipped source and
// fails on a `DropdownMenuContent` or `DropdownMenuSubContent` that sets one. `max-w-*` is a cap,
// not a width, and stays allowed. It reads the files that exist: a file an edition withholds is
// absent from the exported Community tree and is skipped, as in `app-link.test.tsx`.
/// <reference types="node" />
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { describe, expect, it } from 'vitest'

const SRC = join(__dirname, '..', '..')

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return sources(path)
    return /\.tsx$/.test(name) && !/\.(?:test|spec)\./.test(name) ? [path] : []
  })
}

/** An opening tag of a menu's content, through its closing `>` (an arrow's `=>` is not it). */
const CONTENT = /<DropdownMenu(?:Sub)?Content\b((?:=>|[^>])*)>/g

/** A width utility with no variant in front: `min-w-56`, `w-64`, `min-w-[18rem]`. */
const WIDTH = /(?<![\w:[-])(?:min-w|w)-(?:\d+(?:\.\d+)?|\[[^\]]+\])(?![\w-])/g

describe('a menu is as wide as the primitive makes it', () => {
  it('has no caller that sets its own width', () => {
    const widths: string[] = []
    for (const file of sources(SRC)) {
      const text = readFileSync(file, 'utf8')
      for (const tag of text.matchAll(CONTENT)) {
        const line = text.slice(0, tag.index).split('\n').length
        for (const width of tag[1]!.matchAll(WIDTH))
          widths.push(`${relative(SRC, file)}:${line} ${width[0]}`)
      }
    }
    expect(widths).toEqual([])
  })

  it('reads the sources: it finds the menus the console has', () => {
    let menus = 0
    for (const file of sources(SRC))
      menus += [...readFileSync(file, 'utf8').matchAll(CONTENT)].length
    expect(menus).toBeGreaterThan(5)
  })
})
