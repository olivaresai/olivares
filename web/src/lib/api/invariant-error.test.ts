// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A THROWN SENTENCE IS ENGLISH ON THE SCREEN (COURSE journey 6).
//
// Several console reads throw when a list stops answering (a cursor that repeats, a page that does not
// advance, a response with no session). The skills install showed `error.message` as the reason of a
// failed step, so «The assignment list could not be completed» reached a member in every language. An
// `InvariantError` carries a code, never a sentence, and `reasonOf` says it in the person's language;
// any other Error is shown as it came. This holds the class, the helper, and that no product source
// throws an English sentence again (the two dev-only invariants are listed with their reason).
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { relative, resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { stripComments, walk } from '@/test/empty-state-census'
import { InvariantError, reasonOf } from './invariant-error'

const SRC = resolve(__dirname, '..', '..')

/** Files that may throw a sentence: a developer mistake that never reaches a person. */
const MAY_THROW_A_SENTENCE: Readonly<Record<string, string>> = {
  'components/ui/status-chip.tsx':
    'a developer error: the chip was built without its word',
  'components/ui/disabled-reason.tsx':
    'a developer error: the wrapper got more than one control',
  'components/ui/segmented.tsx':
    'a developer error: a disabled option was built without its reason',
  'components/ui/code-line.tsx':
    'a developer error: the line was built without its command',
}

describe('InvariantError', () => {
  it('carries a code, not a sentence', () => {
    const error = new InvariantError('list_not_advancing')
    expect(error).toBeInstanceOf(Error)
    expect(error.name).toBe('InvariantError')
    expect(error.code).toBe('list_not_advancing')
    expect(error.message).toBe('list_not_advancing')
    expect(error.message).not.toMatch(/\s/)
  })
})

describe('reasonOf', () => {
  const t = (key: string) => `T(${key})`
  it('says an invariant in the person’s language', () => {
    expect(reasonOf(new InvariantError('x'), t, 'fallback')).toBe(
      'T(common:errors.incomplete)',
    )
  })
  it('shows any other Error as it came, and a non-error as the fallback', () => {
    expect(reasonOf(new Error('The engine said no.'), t, 'fallback')).toBe(
      'The engine said no.',
    )
    expect(reasonOf('boom', t, 'fallback')).toBe('fallback')
  })
})

describe('what the console throws', () => {
  // `throw new Error('A sentence …')`: a capital letter, then words. Templates and codes are not.
  const SENTENCE = /throw new Error\(\s*(['"])([A-Z][^'"$]*\s[^'"$]*)\1/g

  it('is no English sentence, except the developer errors listed', () => {
    const found: string[] = []
    for (const file of walk(SRC, ['.ts', '.tsx'])) {
      if (/\.test\.tsx?$/.test(file)) continue
      const rel = relative(SRC, file).split('\\').join('/')
      const source = stripComments(readFileSync(file, 'utf8'))
      for (const m of source.matchAll(SENTENCE))
        if (!(rel in MAY_THROW_A_SENTENCE)) found.push(`${rel}: ${m[2]}`)
    }
    expect(found).toEqual([])
  })

  it('lists only files that still throw one, so a row cannot outlive its use', () => {
    const gone = Object.keys(MAY_THROW_A_SENTENCE).filter(
      (rel) =>
        !new RegExp(SENTENCE.source).test(
          stripComments(readFileSync(resolve(SRC, rel), 'utf8')),
        ),
    )
    expect(gone).toEqual([])
  })

  it('finds a sentence and ignores a code and a template (the control positive)', () => {
    const hit = "throw new Error('The list did not advance')"
    expect(hit.match(SENTENCE)).toHaveLength(1)
    const code = "throw new Error('list_not_advancing')"
    const template = 'throw new Error(`HTTP ${status}: ${text}`)'
    expect(code.match(SENTENCE)).toBeNull()
    expect(template.match(SENTENCE)).toBeNull()
  })
})
