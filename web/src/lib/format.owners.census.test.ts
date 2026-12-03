// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE OWNER FOR THE CONSOLE'S SIZE, AGE AND RANGE HELPERS. The backups
// list, its inspect sheet and the playground's response bar each kept their own byte
// formatter, so one page said «1.5 KB» beside «1.5 GiB»; two dashboards kept the same
// range start, and the playground kept its own «2 min ago». `lib/format` owns them now.
// This census fails when a console file (tests aside) defines one of those helpers again.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')
const OWNER = 'lib/format.ts'
const HELPERS = ['formatBytes', 'sinceFor', 'relativeTime'] as const

/** `function formatBytes(` or `const formatBytes = …`, exported or not. */
function defines(src: string, name: string): boolean {
  return new RegExp(
    `\\bfunction\\s+${name}\\b|\\b(?:const|let|var)\\s+${name}\\s*[=:]`,
  ).test(src)
}

const SOURCES = walk(SRC, ['.ts', '.tsx'])
  .map((file) => relative(SRC, file))
  .filter((file) => !/\.test\.tsx?$/.test(file))

describe('the size, age and range helpers have one owner', () => {
  it.each(HELPERS)('no console file but lib/format defines %s', (name) => {
    const copies = SOURCES.filter(
      (file) =>
        file !== OWNER &&
        defines(readFileSync(resolve(SRC, file), 'utf8'), name),
    )
    expect(copies).toEqual([])
  })

  it('lib/format owns formatBytes, sinceForRange and formatRelativeTime', () => {
    const owner = readFileSync(resolve(SRC, OWNER), 'utf8')
    for (const name of ['formatBytes', 'sinceForRange', 'formatRelativeTime'])
      expect(owner, name).toMatch(new RegExp(`export function ${name}\\b`))
  })
})
