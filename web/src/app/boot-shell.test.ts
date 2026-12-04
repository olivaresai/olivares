// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
// @vitest-environment jsdom
//
// THE DOCUMENT PAINTS ITS OWN SHELL (a first contentful paint under 300 ms on a
// cold load; the browser check is e2e/first-paint-budget.spec.ts). index.html draws the canvas
// and the Olivares AI mark before any bundle runs, and React replaces it. This holds what the
// shell may be: decoration only (aria-hidden), the real mark and no word of any language, on
// the canvas colours the design tokens give each theme, so the paint before the console is
// the paint of the console.
/// <reference types="node" />
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

// vitest runs with cwd = web/
const html = readFileSync('index.html', 'utf8')
const tokens = readFileSync('src/styles/tokens.css', 'utf8')

/** The --canvas of the first block whose selector is exactly `selector`. */
function canvasOf(selector: string): string {
  const at = tokens.indexOf(`\n${selector} {`)
  expect(at, `${selector} in tokens.css`).toBeGreaterThan(-1)
  const block = tokens.slice(at, tokens.indexOf('}', at))
  return /--canvas:\s*(#[0-9a-f]{3,8})/i.exec(block)![1].toLowerCase()
}

/** The background the shell's style gives `selector`. */
function backgroundOf(selector: string): string {
  const m = new RegExp(
    `\\n\\s*${selector.replace(/\./g, '\\.')} \\{\\s*background:\\s*(#[0-9a-f]{3,8});`,
    'i',
  ).exec(html)
  expect(m, `${selector} background in index.html`).not.toBeNull()
  return m![1].toLowerCase()
}

describe('the boot shell of index.html', () => {
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const root = doc.getElementById('root')!

  it('sits in #root, hidden from assistive technology, with no word in it', () => {
    const shell = root.querySelector('[data-boot-shell]')
    expect(shell).not.toBeNull()
    expect(root.children).toHaveLength(1)
    expect(shell!.getAttribute('aria-hidden')).toBe('true')
    expect(root.textContent?.trim()).toBe('')
  })

  it('draws the Olivares AI mark, nothing else', () => {
    const images = root.querySelectorAll('img')
    expect(images).toHaveLength(1)
    expect(images[0].getAttribute('src')).toBe('/favicon.svg')
    expect(images[0].getAttribute('alt')).toBe('')
    expect(root.querySelectorAll('svg, canvas, video, picture')).toHaveLength(0)
  })

  it('paints the canvas of each theme the tokens give it', () => {
    expect(backgroundOf('html')).toBe(canvasOf(':root'))
    expect(backgroundOf('html.dark')).toBe(canvasOf('.dark'))
    expect(backgroundOf('html.dark.black')).toBe(canvasOf('.dark.black'))
  })
})
