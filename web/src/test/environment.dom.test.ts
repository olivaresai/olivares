// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'

// A *.test.ts file that needs the DOM says so on the line above. It gets jsdom and
// the whole browser setup, exactly as a *.test.tsx file does.
describe('a *.test.ts file that asks for jsdom', () => {
  it('has a document, the browser stubs and the jest-dom matchers', () => {
    expect(typeof window).toBe('object')
    expect(window.matchMedia('(min-width: 1px)').matches).toBe(false)
    expect(typeof ResizeObserver).toBe('function')
    expect(document.body).toBeInTheDocument()
  })
})
