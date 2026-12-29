// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useRef, type HTMLAttributes } from 'react'
import { useOverflows } from '@/lib/hooks/use-scroll-edges'
import { cn } from '@/lib/utils'

/**
 * Well: the recess machine text stands in, a command's result or a record as it came. A flat
 * fill below the panel with 10 px corners, in the mono face at 12 on 19, with its lines and its
 * spaces as they were written. Its border paints nothing, so forced colors still draw its edge.
 *
 * It scrolls inside itself, never the page: the caller says how tall it may grow. While it holds
 * more than it shows, the keyboard can reach it and scroll it, by its `label`; a well that shows
 * everything is no stop on the way.
 *
 * `tone="bad"` is what a command that failed wrote; the words beside the well say that it failed.
 */
export function Well({
  label,
  tone,
  className,
  children,
  ...props
}: HTMLAttributes<HTMLDivElement> & { label: string; tone?: 'bad' }) {
  const ref = useRef<HTMLDivElement>(null)
  const scrolls = useOverflows(ref, children)
  return (
    <div
      ref={ref}
      data-slot="well"
      role={scrolls ? 'group' : undefined}
      aria-label={scrolls ? label : undefined}
      tabIndex={scrolls ? 0 : undefined}
      className={cn(
        'max-w-full overflow-auto rounded-well border border-transparent bg-well px-2.75 pt-2 pb-2.25 font-mono text-mono-s whitespace-pre outline-none',
        tone === 'bad' ? 'text-bad' : 'text-text-2',
        scrolls && 'focus-ring',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  )
}
