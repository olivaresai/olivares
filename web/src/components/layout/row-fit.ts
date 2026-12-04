// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE ROW'S FIT: how many of a place's pages its row draws inline (destination-sections.tsx).
// A page that does not fit whole goes into More, never cut to a glyph at the row's end.

/**
 * How many of the row's pages, in order, fit inline in `room` px: all of them when they fit
 * whole (and no More is drawn anyway), else as many as fit beside the More pill. A page that
 * does not fit whole goes into More, never cut.
 */
export function pagesThatFit(
  widths: readonly number[],
  room: number,
  more: number,
  gap: number,
  moreDrawn: boolean,
): number {
  const total = widths.reduce((sum, w, i) => sum + w + (i ? gap : 0), 0)
  if (!moreDrawn && total <= room) return widths.length
  const left = room - more - gap
  let used = 0
  for (let i = 0; i < widths.length; i++) {
    used += widths[i] + (i ? gap : 0)
    if (used > left) return i
  }
  return widths.length
}
