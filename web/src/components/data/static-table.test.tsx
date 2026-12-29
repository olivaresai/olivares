// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
/// <reference types="node" />
import { readFileSync, readdirSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { EmptyState } from '@/components/ui/empty-state'
import { DENSITY_ROW, densityHeightToken } from '@/stores/preferences'
import { DataTable, type TableColumn } from './data-table'
import { StaticTable } from './static-table'

/**
 * The console has TWO table primitives, and a reader cannot tell them apart on
 * screen: `/models` and `/platforms` paint static tables beside data tables. So they
 * owe the reader one row height. A browser probe measured the static one at 39 px
 * against the data one's 36 px — the 3 px came from `py-2` with no height token at
 * all, and it applied to all 39 files that render a static table.
 *
 * These tests pin the AGREEMENT rather than the number: the static table's height
 * class is read back out of the rendered markup and compared against the token
 * `DENSITY_ROW.comfortable` declares. Changing either primitive alone fails here.
 */
function body() {
  render(
    <StaticTable>
      <tbody>
        <tr>
          <th scope="row">Family</th>
          <td>claude-opus</td>
        </tr>
      </tbody>
    </StaticTable>,
  )
  return screen.getByRole('table')
}

describe('StaticTable density', () => {
  it('gives its body cells the height the data table calls comfortable', () => {
    const classes = body().className.split(/\s+/)
    const token = densityHeightToken('comfortable')
    expect(classes).toContain(`[&_tbody_td]:${token}`)
    expect(classes).toContain(`[&_tbody_th]:${token}`)
  })

  it('gives its header the strip height the data table paints', () => {
    // The two headers are one header, and until this was pinned they differed by a
    // pixel: `py-2` plus an 18 px caption line is 34, plus the rule 35, while the data
    // table's header carried the ROW token and measured 36. One pixel on `/audit`'s
    // first ledger row is the whole of a 136 px budget met or missed.
    const classes = body().className.split(/\s+/)
    expect(classes).toContain(
      `[&_thead_th]:${DENSITY_ROW.comfortable.headClassName}`,
    )
  })

  it('pads to that height instead of past it', () => {
    // `py-2` is what made the row 39: 16 px of padding on top of a 22 px line box
    // overshoots a 36 px row, and a height token cannot pull a cell back DOWN.
    const classes = body().className.split(/\s+/)
    expect(classes).toContain('[&_tbody_td]:py-1')
    expect(classes).not.toContain('[&_tbody_td]:py-2')
  })
})

/**
 * A ROW THAT HOLDS A CONTROL IS STILL A 36 PX ROW.
 *
 * Measured in a real browser against the seeded estate: `/residency` 36.5 px,
 * `/console` 36.5, `/reporting` 37, `/security` 37, `/backups` 40.5 — and every one of
 * them came back to exactly 36 when the cell holding the button was emptied, while
 * emptying any text cell beside it changed nothing. The cell is 36 px with `py-1`,
 * which leaves 28 px of content box, and a 28 px button plus the half-leading of its
 * line does not fit in 28. The padding is the part with no work to do.
 *
 * jsdom has no layout engine, so what is pinned here is the RULE, not the pixel: the
 * pixel is measured by the browser probe in the assessment directory.
 */
describe('StaticTable rows that hold a control', () => {
  it('takes the vertical padding off a cell that holds one', () => {
    const classes = body().className.split(/\s+/)
    expect(classes).toContain('[&_tbody_td:has(button)]:py-0')
    expect(classes).toContain('[&_tbody_td:has(a)]:py-0')
  })

  it('covers the other two controls a row can hold', () => {
    const classes = body().className.split(/\s+/)
    expect(classes).toContain('[&_tbody_td:has(input)]:py-0')
    expect(classes).toContain('[&_tbody_td:has(select)]:py-0')
  })

  it('offers the same escape to a cell that holds a drawn box', () => {
    // `/team-costs` paints a 32 px sparkline in a cell and measured 40.5 px a row. It
    // is an attribute rather than a class because this primitive styles its cells by
    // descendant selector: `className="py-0"` on the cell has lower specificity than
    // `[&_tbody_td]:py-1` and loses without saying so.
    const classes = body().className.split(/\s+/)
    expect(classes).toContain('[&_tbody_td[data-cell="box"]]:py-0')
  })

  it('leaves the padding on a cell that holds only text', () => {
    // The rule is conditional on the control, and that is the half of it that keeps
    // ordinary rows looking like rows: `[&_tbody_td]:py-1` is still there.
    const classes = body().className.split(/\s+/)
    expect(classes).toContain('[&_tbody_td]:py-1')
  })
})

describe('StaticTable look (A2)', () => {
  it('heads its columns at 12/500 in the third ink and lets a row, never a group row, take the hover layer', () => {
    const classes = body().className.split(/\s+/)
    expect(classes).toEqual(
      expect.arrayContaining([
        '[&_thead_th]:text-overline',
        '[&_thead_th]:font-medium',
        '[&_thead_th]:text-text-3',
      ]),
    )
    expect(classes).toContain('[&_tbody_tr]:hover:bg-hover')
    expect(classes).not.toContain('[&_tbody_tr]:hover:bg-surface')
    // A group row (one cell across the table) is a heading, not something to press.
    expect(classes).toContain(
      '[&_tbody_tr:has(>td[colspan])]:hover:bg-transparent',
    )
    // The rows are the caller's, so the TABLE carries the class the tertiary rule reads
    // (index.css): it is hovered whenever one of its rows is, and gives them the second ink.
    expect(screen.getByRole('table').matches("[class*=':bg-hover']")).toBe(true)
  })

  it('heads its columns as the data table does: no strip behind them, the same step and ink', () => {
    const columns: TableColumn<{ id: string; name: string }, string>[] = [
      { accessorKey: 'name', header: 'Name' },
    ]
    render(
      <DataTable
        columns={columns}
        data={[{ id: '1', name: 'claude-opus' }]}
        getRowId={(r) => r.id}
        empty={<EmptyState title="None" description="No rows." />}
      />,
    )
    const header = screen.getByRole('columnheader').className.split(/\s+/)
    const classes = body().className.split(/\s+/)
    for (const look of ['text-overline', 'font-medium', 'text-text-3']) {
      expect(header, look).toContain(look)
      expect(classes, look).toContain(`[&_thead_th]:${look}`)
    }
    // The data table's header stays put over its rows, so it is the panel's own opaque fill;
    // a static table lies on whatever its page gives it and paints none.
    expect(header.filter((c) => c.startsWith('bg-'))).toEqual(['bg-surface'])
    expect(
      classes.filter((c) => /^\[&_thead(?:_\w+)?\]:(?:bg-|\[--)/.test(c)),
    ).toEqual([])
  })

  it('a head that stays put over its rows brings its own opaque fill (a census)', () => {
    // Without one the rows scroll through the column names.
    const bare = readdirSync('src', { recursive: true, encoding: 'utf8' })
      .filter((f) => f.endsWith('.tsx') && !f.endsWith('.test.tsx'))
      .flatMap((f) =>
        [
          ...readFileSync(`src/${f}`, 'utf8').matchAll(
            /<thead[^>]*className="([^"]*\bsticky\b[^"]*)"/g,
          ),
        ]
          .filter(
            (m) => !/\bbg-(?:surface|canvas|raised|background)\b/.test(m[1]),
          )
          .map((m) => `src/${f}: ${m[1]}`),
      )
    expect(bare).toEqual([])
  })

  it('pads its cells 16 px at the sides, as the drawing does', () => {
    const classes = body().className.split(/\s+/)
    for (const cell of ['thead_th', 'tbody_td', 'tbody_th']) {
      expect(classes).toContain(`[&_${cell}]:px-4`)
      expect(classes).not.toContain(`[&_${cell}]:px-3`)
    }
  })
})
