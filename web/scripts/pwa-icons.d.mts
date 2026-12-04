// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The types of what pwa-icons.mjs exports, for the test that draws the mark with it.

/** An RGB color, 0-255 per channel. */
export type Color = readonly [number, number, number]

/** One round-capped row of the mark, in the units of favicon.svg. */
export interface Row {
  x1: number
  x2: number
  y: number
  w: number
  color: Color
}

export const INK: Color
export const ORANGE: Color
/** The four rows of the Ledger O, the second one orange. */
export const ROWS: readonly Row[]

export function faviconPlacement(size: number): {
  scale: number
  x: number
  y: number
}

/** The favicon tile with the mark drawn from `rows` (the four rows by default), as an RGBA PNG. */
export function drawFavicon(size: number, rows?: readonly Row[]): Buffer
