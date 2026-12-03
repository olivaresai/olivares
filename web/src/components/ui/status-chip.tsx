// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes, ReactNode } from 'react'
import { cn } from '@/lib/utils'

const DOT = {
  neutral: 'bg-text-3',
  ok: 'bg-ok',
  warn: 'bg-warn',
  /** What waits for the person: the warm dot, and the word bold in the same ink. */
  need: 'bg-warn',
  bad: 'bg-bad',
  info: 'bg-info',
} as const

/** The word: calm in the second tone; a need is warm and bold, a failure in its ink. */
const WORD: Record<keyof typeof DOT, string> = {
  neutral: 'text-text-2',
  ok: 'text-text-2',
  warn: 'text-text-2',
  need: 'font-bold text-warn',
  bad: 'font-medium text-bad',
  info: 'text-text-2',
}

export type StatusTone = keyof typeof DOT

/** The ring of live work ( V10): a fixed 3 px halo of the dot's own green, a shadow and
 * never an animation. The ONE drawing: the session mark, the run badge, the glyph and the
 * state dot all take it from here. */
export const LIVE_RING =
  'shadow-[0_0_0_3px_color-mix(in_srgb,var(--ok)_28%,transparent)]'

/** Decoration only: its chip or icon-only wrapper carries the state word. */
export function StatusDot({
  tone = 'neutral',
  ring = false,
  className,
}: {
  tone?: StatusTone
  /** Live work: the static ring around a green dot. */
  ring?: boolean
  className?: string
}) {
  return (
    <span
      aria-hidden="true"
      data-slot="status-dot"
      data-shape="dot"
      data-ring={ring ? 'static' : undefined}
      className={cn(
        'size-2 shrink-0 rounded-full',
        'forced-colors:[background-color:CanvasText] forced-colors:[forced-color-adjust:none]',
        DOT[tone],
        ring && LIVE_RING,
        className,
      )}
    />
  )
}

export interface StatusChipProps extends Omit<
  HTMLAttributes<HTMLSpanElement>,
  'children'
> {
  children: ReactNode
  tone?: StatusTone
  /** Live work: the dot carries the static ring. */
  ring?: boolean
}

/** State = dot + word. Boxed Tag/Badge components are for facts. */
export function StatusChip({
  children,
  tone = 'neutral',
  ring = false,
  className,
  ...props
}: StatusChipProps) {
  if (typeof children === 'string' && !children.trim())
    throw new Error('StatusChip needs its state word.')
  return (
    <span
      data-slot="status-chip"
      className={cn(
        'inline-flex min-w-0 items-center gap-2 text-caption whitespace-nowrap',
        WORD[tone],
        className,
      )}
      {...props}
    >
      <StatusDot tone={tone} ring={ring} />
      {children}
    </span>
  )
}
