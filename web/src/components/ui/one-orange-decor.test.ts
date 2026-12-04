// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// ONE ORANGE ( V15, N1): the orange is the primary action, the focus ring, the brand
// mark's flagged row and the unread dot; a link is text and a selection is neutral
// (`one-orange.test.ts`). It tints no icon that only decorates, no progress fill, search match,
// log name, chip, note, series, legend, marker, dot, outline, caret or syntax color: those take
// the ink and the neutral fills.
//
// The test does not name the places that once did. It scans every shipped source of web/src
// (`@/test/accent-census`) and fails on any use of the orange that is not on the list of what
// the row keeps (`KEPT`), so a new orange fails wherever it is written. Like the in-app link
// census (`app-link.test.tsx`) it reads the sources, because jsdom has no cascade to measure;
// a file an edition withholds is not in the tree it reads and is skipped, not required.
import { describe, expect, it } from 'vitest'
import { accentUses, isKept } from '@/test/accent-census'

describe('one orange: nothing else is orange', () => {
  const uses = accentUses()

  it('is orange nowhere but the primary action, the focus ring, the brand mark and the unread dot', () => {
    const others = uses
      .filter((u) => !isKept(u))
      .map((u) => `${u.file}:${u.line} ${u.use}`)
    expect(others).toEqual([])
  })
})
