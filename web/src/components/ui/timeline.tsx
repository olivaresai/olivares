// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '@/lib/utils'

/**
 * Timeline — events on one vertical rule, newest first (CONCEPT §3, the prototype's
 * `.timeline`): a hollow 9 px dot in the event's tone, a title, a caption.
 *
 * The tone is decoration: the dot is hidden from assistive technology and the title says
 * what happened in words. Callers order the events; the timeline only draws them.
 */
export type TimelineTone = 'neutral' | 'ok' | 'warn' | 'bad'

const DOT: Record<TimelineTone, string> = {
  neutral: 'border-text-3',
  ok: 'border-ok',
  warn: 'border-warn',
  bad: 'border-bad',
}

export function Timeline({
  className,
  children,
  ...props
}: ComponentProps<'ul'>) {
  return (
    <div className={cn('relative pl-[22px]', className)}>
      <span
        aria-hidden
        data-slot="timeline-rule"
        className="absolute top-1.5 bottom-1.5 left-1.5 w-px bg-line-strong"
      />
      <ul data-slot="timeline" className="flex flex-col" {...props}>
        {children}
      </ul>
    </div>
  )
}

export function TimelineEvent({
  tone = 'neutral',
  title,
  caption,
  className,
  ...props
}: Omit<ComponentProps<'li'>, 'title'> & {
  tone?: TimelineTone
  title: ReactNode
  caption?: ReactNode
}) {
  return (
    <li
      data-slot="timeline-event"
      className={cn('relative pt-1.5 pb-3.5', className)}
      {...props}
    >
      <span
        aria-hidden="true"
        data-slot="timeline-dot"
        className={cn(
          'absolute top-[11px] -left-5 size-[9px] rounded-full border-2 bg-canvas',
          DOT[tone],
        )}
      />
      <div className="font-medium text-text">{title}</div>
      {caption ? (
        <div className="text-caption text-text-3">{caption}</div>
      ) : null}
    </li>
  )
}
