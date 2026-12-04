// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SELECTION STAYS NEUTRAL ( V15). Orange is the primary action, the focus ring, the brand
// mark's flagged row and the unread dot. A selected row, node, card, filter, option, starred
// item, checked box or switch that is on, and the text a person selects, is told apart by the
// neutral fill (`bg-active`, the ink) and the strong line, as the selected tab is.
//
// The test does not name the places that once painted a selection. It scans every shipped
// source of web/src (`@/test/accent-census`) for the orange and fails on any use that sits on a
// selection (a selected, checked, pressed, starred or current state, `::selection`, the browser
// accent of a native control) and is not one the row keeps. jsdom has no cascade to measure, so
// like the in-app link census (`app-link.test.tsx`) it reads the sources; a file an edition
// withholds is not in the tree it reads and is skipped, not required.
import { describe, expect, it } from 'vitest'
import { accentUses, isKept, KEPT } from '@/test/accent-census'

/** A state that is the person's choice, or the text they select. */
const SELECTION =
  /(?<![\w-])(?:selected|isSelected|checked|isChecked|indeterminate|pressed|starred|chosen|current|isCurrent)(?![\w:-])|(?<![\w-])(?:active|isActive|on)\s*\?|aria-(?:selected|checked|pressed|current)|data-\[state=(?:checked|on|active|selected|indeterminate)\]|::selection|selection/

const COMMENT = /^\s*(?:\/\/|\/\*|\*|\{\/\*)/

describe('one orange: selection stays neutral', () => {
  const uses = accentUses()

  it('reads the sources: the census finds the uses the row keeps', () => {
    for (const kept of KEPT)
      expect(
        uses.some((u) => u.file === kept.file && u.text.includes(kept.snippet)),
        `${kept.file}: ${kept.why}`,
      ).toBe(true)
  })

  it('paints no selection in the accent: not a row, node, chip, star, box, switch or the text a person selects', () => {
    const selections = uses
      .filter((u) => !isKept(u))
      .filter(
        (u) =>
          // The browser's accent-color on a native checkbox or radio is its checked fill.
          u.use.startsWith('accent-') ||
          SELECTION.test(
            u.context
              .split('\n')
              .filter((line) => !COMMENT.test(line))
              .join('\n'),
          ),
      )
      .map((u) => `${u.file}:${u.line} ${u.use}`)
    expect(selections).toEqual([])
  })
})
