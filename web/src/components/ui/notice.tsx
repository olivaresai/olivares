// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NOTICE: one sentence inside the pane it concerns, on a soft fill with no border;
// never a permanent banner across a page. Neutral says a fact, warn a reading that may
// be stale, bad a failure; those two carry an inner edge of their color. The error,
// stale and outcome-not-known states draw theirs with it (state-block.tsx).
//
// A failure announces itself: tone="bad" is role="alert" unless the caller names its own
// role. One `action` (a Retry, an Open) sits at the end of the sentence, and under it once
// the notice is narrower than 420 px: the notice is then its own size container, so the
// pane it sits in decides, not the window.
import type { HTMLAttributes, ReactNode } from 'react'
import { cn } from '@/lib/utils'

type Tone = 'neutral' | 'warn' | 'bad'

const FILL: Record<Tone, string> = {
  neutral: 'bg-muted text-text-2',
  warn: 'bg-warn-soft text-text',
  bad: 'bg-bad-soft text-text',
}

const EDGE: Record<Tone, string> = {
  neutral: '',
  warn: 'shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--warn)_32%,transparent)]',
  bad: 'shadow-[inset_0_0_0_1px_color-mix(in_srgb,var(--bad)_32%,transparent)]',
}

const ICON: Record<Tone, string> = {
  neutral: 'text-text-3',
  warn: 'text-warn',
  bad: 'text-bad',
}

export function Notice({
  tone = 'neutral',
  icon,
  action,
  className,
  children,
  ...props
}: HTMLAttributes<HTMLDivElement> & {
  tone?: Tone
  icon: ReactNode
  /** The one thing to do about it, after the sentence. With it the notice is a size
   *  container and takes the width its pane gives it, so it is placed where it stretches. */
  action?: ReactNode
}) {
  return (
    <div
      data-slot="notice"
      data-tone={tone}
      role={tone === 'bad' ? 'alert' : undefined}
      className={cn(
        'flex items-start gap-3 rounded-tile px-3.5 py-3 text-start text-caption leading-5',
        FILL[tone],
        EDGE[tone],
        action != null && '@container/notice',
        className,
      )}
      {...props}
    >
      <span
        aria-hidden="true"
        className={cn('mt-px flex shrink-0 [&_svg]:size-4.5', ICON[tone])}
      >
        {icon}
      </span>
      {action != null ? (
        <div className="flex min-w-0 flex-1 items-start gap-3 @max-[420px]/notice:flex-col @max-[420px]/notice:gap-2">
          <div className="min-w-0 max-w-[72ch]">{children}</div>
          <div
            data-slot="notice-action"
            className="ms-auto shrink-0 self-center @max-[420px]/notice:ms-0 @max-[420px]/notice:self-start"
          >
            {action}
          </div>
        </div>
      ) : (
        <div className="min-w-0 max-w-[72ch]">{children}</div>
      )}
    </div>
  )
}
