// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A PRIMITIVE'S NAME MEANS THE PRIMITIVE. The work view, the API
// playground and the console's own `StatusBadge` were three different badges; the live
// console and the slash menu each kept a `Notice` beside `components/ui/notice.tsx`. A
// reader who sees `<StatusBadge>` or `<Notice>` in a file cannot tell which one it is
// without reading the imports, and a fix to the shared one misses the local copy.
//
// This census fails when a console file outside `components/ui` and `components/data`
// (tests aside) declares a component with the name a primitive there exports. A local
// variant gets its own name (`WorkStatusBadge`, `HttpStatusBadge`) or uses the primitive.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')
const PRIMITIVE_FILE = /^components\/(ui|data)\/[^/]+\.tsx$/

/** `export function Notice(` or `export const Notice = …` at the top level. */
const EXPORTED =
  /^export\s+(?:function\s+([A-Z][a-z]\w*)|const\s+([A-Z][a-z]\w*)\s*[=:])/gm
/** The same, exported or not. */
const DECLARED =
  /^(?:export\s+)?(?:default\s+)?(?:function\s+([A-Z]\w*)|const\s+([A-Z]\w*)\s*[=:])/gm

function names(src: string, pattern: RegExp): string[] {
  return [...src.matchAll(pattern)].map((m) => m[1] ?? m[2])
}

const SOURCES = walk(SRC, ['.ts', '.tsx'])
  .map((file) => relative(SRC, file))
  .filter((file) => !/\.test\.tsx?$/.test(file))
const read = (file: string) => readFileSync(resolve(SRC, file), 'utf8')

const PRIMITIVES = new Set(
  SOURCES.filter((file) => PRIMITIVE_FILE.test(file)).flatMap((file) =>
    names(read(file), EXPORTED),
  ),
)

describe('no console file shadows a primitive by name', () => {
  it('finds the primitives it guards', () => {
    for (const name of ['StatusBadge', 'Notice', 'Card', 'Field'])
      expect(PRIMITIVES.has(name), name).toBe(true)
  })

  it('declares no component with a primitive name outside components/ui and data', () => {
    const shadows = SOURCES.filter((file) => !PRIMITIVE_FILE.test(file))
      .flatMap((file) =>
        names(read(file), DECLARED)
          .filter((name) => PRIMITIVES.has(name))
          .map((name) => `${file}: ${name}`),
      )
      .sort()
    expect(shadows).toEqual([])
  })

  it('reads a declaration the way the census does', () => {
    const src = [
      'export function Notice() {}',
      'function StatusBadge() {}',
      'const Field = () => null',
      '  function Nested() {}',
      'export { Card } from "./card"',
    ].join('\n')
    expect(names(src, DECLARED)).toEqual(['Notice', 'StatusBadge', 'Field'])
    expect(names(src, EXPORTED)).toEqual(['Notice'])
  })
})
