// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'

// Every *.test.tsx file runs in jsdom with the whole browser setup.
describe('the jsdom project (every *.test.tsx file)', () => {
  it('has a document, the browser stubs and the jest-dom matchers', () => {
    expect(typeof window).toBe('object')
    expect(window.matchMedia('(min-width: 1px)').matches).toBe(false)
    expect(document.body).toBeInTheDocument()
  })
})
