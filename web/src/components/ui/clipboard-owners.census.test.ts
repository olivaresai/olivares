// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE PATH TO THE CLIPBOARD. Twelve console files wrote to
// `navigator.clipboard` themselves, each with its own idea of a refused write: some said
// nothing, some toasted «copied» before the write resolved, and the eventing view left a
// signing secret there for good. A copy goes through `components/ui/use-copy.ts`
// (`useCopy`, `copyText`, `copyPendingText`), a secret through the vault's `copySecret`,
// which takes it back off the clipboard, and a terminal's selection and OSC 52 through its
// store. This census fails when any other console file (tests aside) touches the clipboard.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { walk } from '@/test/empty-state-census'

const SRC = resolve(__dirname, '../..')
const OWNERS = [
  'components/ui/use-copy.ts',
  'features/sessions/terminal-store.ts',
  'features/vault/clipboard.ts',
]

const SOURCES = walk(SRC, ['.ts', '.tsx'])
  .map((file) => relative(SRC, file))
  .filter((file) => !/\.test\.tsx?$/.test(file))

describe('the clipboard has three owners', () => {
  it('no console file but the owners calls navigator.clipboard', () => {
    const callers = SOURCES.filter(
      (file) =>
        !OWNERS.includes(file) &&
        /\bnavigator\s*\.\s*clipboard\b/.test(
          readFileSync(resolve(SRC, file), 'utf8'),
        ),
    )
    expect(callers).toEqual([])
  })

  it('each owner is where the census expects it', () => {
    for (const file of OWNERS) expect(SOURCES, file).toContain(file)
  })
})
