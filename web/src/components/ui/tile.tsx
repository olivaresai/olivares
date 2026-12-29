// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes } from 'react'
import { cn } from '@/lib/utils'

/** The square alone, for a mark that is its own square (MonoMark). Its line is a border, which
 * forced colors keep. */
export const TILE =
  'inline-grid shrink-0 place-items-center border border-line bg-tile'

export const TILE_SIZE = {
  row: 'size-7 rounded-[8px]',
  card: 'size-9.5 rounded-tile',
  page: 'size-14 rounded-card',
} as const

export type TileSize = keyof typeof TILE_SIZE

const ICON: Record<TileSize, string> = {
  row: '[&_svg]:size-[15px]',
  card: '[&_svg]:size-4.5',
  page: '[&_svg]:size-6.5',
}

/**
 * Tile: the square one icon stands in, 28 px in a row, 38 px at the head of a card and 56 px on
 * an empty page. It is quiet, the tile fill with one line, so a row of them reads as one column.
 * A state is never drawn on it: the state has its own place and its word. Decoration, since the
 * words beside it name what it shows. A tool's or a provider's mark takes the same square through
 * MonoMark.
 */
export function Tile({
  size = 'card',
  className,
  ...props
}: HTMLAttributes<HTMLSpanElement> & { size?: TileSize }) {
  return (
    <span
      data-slot="tile"
      aria-hidden="true"
      className={cn(
        TILE,
        TILE_SIZE[size],
        ICON[size],
        'text-text-2 [&_svg]:shrink-0',
        className,
      )}
      {...props}
    />
  )
}
