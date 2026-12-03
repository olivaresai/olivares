// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
/**
 * THE STATE PAGE, as direction A2 draws it (a status page): a 48 px icon tile or a large
 * symbolic icon, a real title at 22/800, one sentence at 15 px, one action. One source
 * for every state that draws it: EmptyState, ErrorState, ForbiddenState, StateBlock, the
 * module-off page and the page that names the edition.
 */
export const STATE_PAGE =
  'mx-auto flex w-full max-w-120 flex-col items-center justify-center gap-2 px-6 pt-26 pb-24 text-center'
/** The large symbolic icon: 72 px with a 2.6 px stroke; its color is the state's. */
export const STATE_ICON =
  'mb-[18px] flex [&_svg]:size-18 [&_svg]:shrink-0 [&_svg]:stroke-[0.875]'
export const STATE_TITLE =
  'm-0 text-[1.375rem]/7 font-extrabold tracking-[-0.006em] text-balance text-text'
export const STATE_SENTENCE =
  'm-0 max-w-[42ch] text-body-l text-pretty text-text-2'
export const STATE_ACTIONS =
  'mt-5 flex flex-wrap items-center justify-center gap-2'

/**
 * `panel` is the same page inside a side panel, a sheet, a card or a table body: 32 px
 * above and below, a 40 px face (the icon or the mark) and the title at the heading step.
 */
export type StateSize = 'page' | 'panel'
export const STATE_PANEL = {
  page: 'py-8',
  icon: '[&_svg]:size-10',
  title: 'text-heading',
} as const

/**
 * The face of an empty page, of a failed read and of the page that names the edition: a
 * 48 px rounded tile (40 px in a panel) that holds the place's own icon. Quiet for what is
 * not wrong, red-tinted for a failure. Decoration: the title says it.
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
  const panel = size === 'panel'
  return (
    <span
      data-slot={tone === 'bad' ? 'state-icon' : 'state-tile'}
      aria-hidden="true"
      className={cn(
        'mb-[18px] flex shrink-0 items-center justify-center',
        panel
          ? 'size-10 rounded-xl [&_svg]:size-5'
          : 'size-12 rounded-[14px] [&_svg]:size-6',
        '[&_svg]:shrink-0',
        tone === 'bad' ? 'bg-bad-soft text-bad' : 'bg-active text-text-2',
        className,
      )}
    >
      {icon}
    </span>
  )
}
