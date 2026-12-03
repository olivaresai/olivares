// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'

// Area 4949, V10 (WCAG 1.4.10, reflow at 320 px; 2.1.1, keyboard): a table wider than its pane scrolls
// inside its own container, never the page and never clipped, and that container is the shared one. A bare
// `overflow-x-auto` box scrolls, but when a table holds no link or button (the reach table is plain text) a
// keyboard cannot reach it in Firefox or Safari, and axe reports `scrollable-region-focusable`. `XScroll`
// (components/data/scroll-edges.tsx) gives the box a region role, a name and a tab stop when it overflows,
// and draws the edge fades. So jsdom, which has no layout, reads what holds a table: the element that opens
// closest before each `<StaticTable`, in every source file, must be `XScroll` (with a name) or the filling
// table's own region.
// The sweep reads every source of the console, so no folder can fall outside it.
const sources = import.meta.glob<string>(
  ['/src/**/*.tsx', '!/src/**/*.test.tsx'],
  {
    eager: true,
    query: '?raw',
    import: 'default',
  },
)

const OPENING = /<(div|section|details|XScroll|TableRegion)(?=[\s>/])/g

/** The whole opening tag at `from`, past a `>` inside an attribute expression. */
function tagAt(source: string, from: number): string {
  let depth = 0
  let quote: string | null = null
  for (let i = from; i < source.length; i++) {
    const c = source[i]
    if (quote) {
      if (c === '\\') i++
      else if (c === quote) quote = null
    } else if (c === '"' || c === "'" || c === '`') quote = c
    else if (c === '{') depth++
    else if (c === '}') depth--
    else if (c === '>' && depth === 0) return source.slice(from, i + 1)
  }
  return source.slice(from, from + 120)
}

describe('a StaticTable scrolls inside its own container (V10)', () => {
  const holders: { file: string; line: number; opening: string }[] = []
  for (const [file, source] of Object.entries(sources)) {
    for (const table of source.matchAll(/<StaticTable\b/g)) {
      const before = source.slice(0, table.index)
      const last = Array.from(before.matchAll(OPENING)).at(-1)
      holders.push({
        file: file.replace(/^\/src\//, ''),
        line: before.split('\n').length,
        opening: last ? tagAt(source, last.index).replace(/\s+/g, ' ') : '',
      })
    }
  }
  const where = (h: (typeof holders)[number]) =>
    `${h.file}:${h.line} ${h.opening.slice(0, 90)}`

  it('finds the callers, so an empty glob cannot pass', () => {
    // Held to the tree it runs in, not to a count: the Community export withholds the folders
    // ci/edition-paths.tsv places above Community and the tables they draw, so the number of
    // callers moves with every placement. The sweep must read StaticTable's own module and the
    // filling table that wraps it, and find callers of it in the features of this tree.
    const files = Object.keys(sources)
    expect(files).toContain('/src/components/data/static-table.tsx')
    expect(sources['/src/components/data/static-table.tsx']).toMatch(
      /export function StaticTable\b/,
    )
    expect(holders.map(({ file }) => file)).toContain(
      'components/data/filling-table.tsx',
    )
    expect(
      holders.filter(({ file }) => file.startsWith('features/')).length,
    ).toBeGreaterThan(0)
  })

  it('holds every one in the shared XScroll or the filling table region, never a bare box', () => {
    const bare = holders.filter(
      ({ opening }) =>
        !opening.startsWith('<XScroll') && !opening.startsWith('<TableRegion'),
    )
    expect(bare.map(where)).toEqual([])
  })

  it('names the scroll region of every XScroll that holds a table', () => {
    const unnamed = holders.filter(
      ({ opening }) =>
        opening.startsWith('<XScroll') && !/\baccessibleLabel=/.test(opening),
    )
    expect(unnamed.map(where)).toEqual([])
  })

  it('has a table region that scrolls across rather than clipping', () => {
    const region = Object.entries(sources).find(([file]) =>
      file.endsWith('/filling-table.tsx'),
    )?.[1]
    expect(region).toBeDefined()
    expect(region).toMatch(/data-slot="table-region"[^]*?overflow-x-auto/)
    expect(region).not.toMatch(/'overflow-hidden rounded-card/)
  })
})
