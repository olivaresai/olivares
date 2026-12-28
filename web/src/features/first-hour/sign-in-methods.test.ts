// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The sign-in dialog names each way to sign in from this namespace and falls back to the
// engine's English label. A method the engine gains without its words here would stand in
// English in every language, so the engine's own table says which words must exist.
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import en from './i18n/en.json'

describe('sign-in methods', () => {
  it('names every method the engine offers', () => {
    const facts = readFileSync('../core/driverfacts/facts.go', 'utf8')
    const ids = [...facts.matchAll(/\{ID: "([^"]+)", Label: "/g)].map(
      (row) => row[1],
    )
    // The table was found: an empty list would pass without reading anything.
    expect(ids).toContain('oauth-personal')
    expect(Object.keys(en.signIn.methods)).toEqual(expect.arrayContaining(ids))
  })
})
