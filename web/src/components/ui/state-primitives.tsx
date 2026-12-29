// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { Tile } from './tile'
/**
 * THE STATE PAGE: a 56 px icon tile, a real title at 22/600, one sentence at 15 px, one
 * action. One source for every state that draws it: EmptyState, ErrorState, ForbiddenState,
 * StateBlock, the module-off page and the page that names the edition.
 */
export const STATE_PAGE =
  'mx-auto flex w-full max-w-120 flex-col items-center justify-center gap-2 px-6 pt-26 pb-24 text-center'
export const STATE_TITLE =
  'm-0 font-display text-[1.375rem]/7 font-extrabold tracking-[-0.02em] text-balance text-text'
export const STATE_SENTENCE =
  'm-0 max-w-[42ch] text-body-l text-pretty text-text-2'
export const STATE_ACTIONS =
  'mt-5 flex flex-wrap items-center justify-center gap-2'

/**
 * `panel` is the same page inside a side panel, a sheet, a card or a table body: 32 px
 * above and below, the 38 px tile and the title at the heading step.
 */
export type StateSize = 'page' | 'panel'
export const STATE_PANEL = {
  page: 'py-8',
  title: 'text-heading tracking-[-0.015em]',
} as const

/**
 * The face of a state page: the tile that holds the place's own icon, or the lock of a page the
 * person may not open. Quiet for what is not wrong, red-tinted for a failure. Decoration: the
 * title says it.
 */
export function StateTile({
  icon,
  tone = 'quiet',
  size = 'page',
  className,
}: {
  icon: ReactNode
  tone?: 'quiet' | 'bad'
  size?: StateSize
  className?: string
}) {
  return (
    <Tile
      size={size === 'panel' ? 'card' : 'page'}
      data-slot={tone === 'bad' ? 'state-icon' : 'state-tile'}
      className={cn(
        'mb-[18px]',
        tone === 'bad' && 'border-transparent bg-bad-soft text-bad',
        className,
      )}
    >
      {icon}
    </Tile>
  )
}
