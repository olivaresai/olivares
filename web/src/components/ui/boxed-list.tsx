// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentProps } from 'react'
import { cn } from '@/lib/utils'

/** One group on a surface above the page, inside one line: the only other hairlines are the
 *  ones between rows. Rows keep their native controls and semantics. */
export function BoxedList({ className, ...props }: ComponentProps<'div'>) {
  return (
    <div
      data-slot="boxed-list"
      className={cn(
        'overflow-hidden rounded-card bg-surface shadow-[var(--shadow-card)] [&>[data-slot=boxed-list-row]:first-child]:border-t-0',
        className,
      )}
      {...props}
    />
  )
}

// The shared state layers of a row that opens something: hover and pressed. Over the
// needs-you tint they are drawn as images, so the row stays warm under the pointer. Keyboard
// focus is the 2 px ring of the row's link, not a fill: the rule that gives tertiary text the
// secondary ink on a fill (index.css) reaches :hover and :focus-visible, never :focus-within,
// so a fill there would leave tertiary text weaker on it (tokens.test.ts holds that census).
const LAYERS = 'hover:bg-hover active:bg-[var(--pressed)]'
const LAYERS_OVER_TINT =
  'hover:bg-[linear-gradient(var(--hover),var(--hover))] active:bg-[linear-gradient(var(--pressed),var(--pressed))]'

/**
 * One row of a boxed list. `flush` is for a row whose content brings its own padding and
 * layout (a disclosure whose summary is the row's whole hit area): the row then adds none.
 *
 * `attention` is a row that waits for the person: its ground is 7 % of the needs-you colour,
 * written here and nowhere else. The tint is never the only sign: the caller says it too,
 * with a word or a count. `interactive` is a row that opens something: it takes the hover
 * and pressed layers (focus is its link's own ring), and the caller stretches the row's one
 * main link over it
 * (`after:absolute after:inset-0`) and lifts any other control above it (`relative z-10`).
 * With both, the layers are drawn over the tint rather than in its place.
 *
 * `continues` is a row that says more of the thing the row above names: no line between the two,
 * and only the height of its own content.
 */
export function BoxedListRow({
  flush = false,
  attention = false,
  interactive = false,
  continues = false,
  className,
  ...props
}: ComponentProps<'div'> & {
  flush?: boolean
  attention?: boolean
  interactive?: boolean
  continues?: boolean
}) {
  return (
    <div
      data-slot="boxed-list-row"
      data-attention={attention ? '' : undefined}
      data-interactive={interactive ? '' : undefined}
      className={cn(
        'flex min-h-[var(--density-row-list)] items-center gap-3.5 border-t border-line px-4 py-[9px]',
        flush && 'block p-0',
        continues && 'min-h-0 border-t-0 pt-0',
        attention && 'bg-[color-mix(in_srgb,var(--warn)_7%,transparent)]',
        interactive && 'relative transition-colors duration-fast',
        interactive && (attention ? LAYERS_OVER_TINT : LAYERS),
        className,
      )}
      {...props}
    />
  )
}
