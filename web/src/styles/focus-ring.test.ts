// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// KEYBOARD FOCUS PAINTS THE RING A COMPONENT DRAWS.
//
// A component hides the browser's outline with `outline-none` and draws its own with
// `focus-visible:outline-2`. In Tailwind 4, `outline-none` also sets `--tw-outline-style: none`
// on the element, and `outline-<n>` paints `outline-style: var(--tw-outline-style)`: on one
// element the ring resolved to `none`, so keyboard focus showed nothing (WCAG 2.2 SC 2.4.7).
// index.css sets the variable back to `solid` under `:focus-visible` OUTSIDE every layer: an
// unlayered declaration beats every layered one, whatever the specificity or the order. Inside
// `@layer base` it would lose to the utility, so this test holds the rule at the top level.
// The unit environment does not run Tailwind (vite.config.ts `css: false`); the browser check
// is e2e-visual/focus-ring.spec.ts.
/// <reference types="node" />
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

// vitest runs with cwd = web/; comments first, so prose cannot hold a brace.
const COMMENT = /\/\*[\s\S]*?\*\//g
const css = readFileSync('src/index.css', 'utf8').replace(COMMENT, '')

/** The `prelude { body }` blocks at brace depth 0, in source order. */
function topLevelRules(source: string): Array<[string, string]> {
  const rules: Array<[string, string]> = []
  let depth = 0
  let start = 0
  let open = 0
  for (let i = 0; i < source.length; i++) {
    const c = source[i]
    if (c === '{') {
      if (depth === 0) open = i
      depth++
    } else if (c === '}') {
      depth--
      if (depth === 0) {
        const prelude = source.slice(start, open).trim()
        rules.push([prelude, source.slice(open + 1, i)])
        start = i + 1
      }
    } else if (c === ';' && depth === 0) {
      start = i + 1
    }
  }
  return rules
}

describe('the focus ring', () => {
  it('sets --tw-outline-style back to solid under :focus-visible, unlayered', () => {
    // Control: a rule inside a layer is not top level.
    const layered = topLevelRules('@layer base { :focus-visible { a: b; } }')
    expect(layered.map(([prelude]) => prelude)).toEqual(['@layer base'])

    const bodies = topLevelRules(css)
      .filter(([prelude]) => prelude === ':focus-visible')
      .map(([, body]) => body)
    expect(bodies).toHaveLength(1)
    expect(bodies[0]).toMatch(/--tw-outline-style:\s*solid\s*;/)
  })
})

// THE RING IS BUILT ONCE (CONCEPT.md, Accessibility, 2.4.7: «2 px --focus outline
// with 2 px offset on every interactive element»). The global rule and the utilities a
// component takes after hiding the browser's outline are the only places that say how the ring
// looks, so no row, tab or field pulls it inside and no component paints a box-shadow instead.
const RING =
  /outline:\s*2px solid var\(--focus-tone, var\(--focus\)\);\s*outline-offset:\s*2px;/

/** The body of `@utility <name> { … }` (one nested rule inside). */
function utility(name: string): string {
  const rule = topLevelRules(css).find(
    ([prelude]) => prelude === `@utility ${name}`,
  )
  expect(rule, `@utility ${name} in src/index.css`).toBeDefined()
  return rule![1]
}

// A focus variant that draws or moves a ring of its own: a box-shadow ring, an outline width,
// style, colour or offset. `--focus-tone` is how a surface changes the tone, not the shape.
const OWN_RING =
  /(?:^|[\s'"`])(?:[\w[\]=().%-]+:)*(?:focus|focus-visible|focus-within|has-focus-visible|group-focus-visible|peer-focus-visible):(?:ring(?:-[\w[\]().%-]+)?|-?outline(?:-[\w[\]().%-]+)?|shadow-[\w[\]().%-]+)(?=$|[\s'"`])/m

function sources(dir: string): string[] {
  return readdirSync(dir, { recursive: true, encoding: 'utf8' })
    .filter((f) => /\.(tsx?|css)$/.test(f) && !/\.(test|spec)\.tsx?$/.test(f))
    .map((f) => join(dir, f))
}

describe('the one focus ring', () => {
  it('draws 2 px of the focus tone, 2 px off the element, in the global rule and every utility', () => {
    const base = topLevelRules(css).find(
      ([prelude]) => prelude === '@layer base',
    )![1]
    expect(base.replace(/\s+/g, ' ')).toMatch(
      /:focus-visible \{ outline: 2px solid var\(--focus-tone, var\(--focus\)\); outline-offset: 2px; \}/,
    )
    expect(utility('focus-ring')).toMatch(/&:focus-visible\s*\{/)
    expect(utility('focus-ring')).toMatch(RING)
    expect(utility('focus-ring-any')).toMatch(/&:focus\s*\{/)
    expect(utility('focus-ring-any')).toMatch(RING)
    expect(utility('focus-within-ring')).toMatch(/&:has\(:focus-visible\)\s*\{/)
    expect(utility('focus-within-ring')).toMatch(RING)
  })

  it('finds a ring a component draws itself (control)', () => {
    for (const own of [
      "'focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus'",
      '"rounded focus-visible:ring-2 focus-visible:ring-ring"',
      "'focus-within:ring-2'",
      "'has-focus-visible:-outline-offset-3'",
      "'aria-[invalid=true]:focus-visible:outline-bad'",
    ]) {
      expect(own).toMatch(OWN_RING)
    }
    for (const fine of [
      "'outline-none focus-ring'",
      "'focus-within:border-focus focus-within-ring'",
      "'focus-visible:bg-muted focus-visible:not-sr-only'",
      "'aria-[invalid=true]:[--focus-tone:var(--bad)]'",
    ]) {
      expect(fine).not.toMatch(OWN_RING)
    }
  })

  it('leaves no component drawing a ring of its own', () => {
    const own = sources('src').flatMap((file) =>
      readFileSync(file, 'utf8')
        .split('\n')
        .flatMap((line, i) =>
          OWN_RING.test(line) ? [`${file}:${i + 1}: ${line.trim()}`] : [],
        ),
    )
    expect(own).toEqual([])
  })
})
