// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A date or number is formatted in the language the person chose, never the browser's. The
// `locale/chosen` lint rule skips the Engineer and Business folders, so this sweep is the
// "Done when" grep of over all of `src`, those folders included.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { stripComments, walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '..')
const BROWSER_LOCALE =
  /toLocale(?:Date|Time)?String\(\)|NumberFormat\(undefined/

describe('browser-default formatting', () => {
  it('is called nowhere in src, Engineer and Business folders included', () => {
    const hits: string[] = []
    for (const file of walk(SRC, ['.tsx'])) {
      // Only test files are skipped: a *.test.tsx, or a file under src/test/. A source
      // whose name or folder merely contains «test» is swept like any other.
      const rel = relative(SRC, file).split('\\').join('/')
      if (/\.test\.tsx$/.test(rel) || rel.startsWith('test/')) continue
      if (BROWSER_LOCALE.test(stripComments(readFileSync(file, 'utf8'))))
        hits.push(relative(SRC, file).split('\\').join('/'))
    }
    expect(hits).toEqual([])
  })
})
