// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import {
  Check,
  CirclePause,
  Hand,
  LoaderCircle,
  Moon,
  Pause,
  X,
  type LucideProps,
} from 'lucide-react'
import type { HTMLAttributes, ReactNode } from 'react'
import { cn } from '@/lib/utils'

/** What a session, an agent or a task is doing, as a person reads it. */
export type Status =
  'working' | 'needs-you' | 'done' | 'failed' | 'paused' | 'asleep' | 'idle'

/** THE ONE DRAWING OF EACH STATE. Seven shapes, so a color never says a state alone: green is right
 * or at work, amber waits for a person, red failed, grey is at rest. None of them ever moves:
 * working is an open ring that stands still. */
const SHAPE = {
  working: { Icon: LoaderCircle, shape: 'ring', ink: 'text-ok' },
  'needs-you': { Icon: Hand, shape: 'hand', ink: 'text-warn' },
  done: { Icon: Check, shape: 'check', ink: 'text-ok' },
  failed: { Icon: X, shape: 'cross', ink: 'text-bad' },
  paused: { Icon: CirclePause, shape: 'circled-pause', ink: 'text-text-3' },
  asleep: { Icon: Moon, shape: 'moon', ink: 'text-text-3' },
  idle: { Icon: Pause, shape: 'pause', ink: 'text-text-3' },
} as const

/** Decoration beside its word; an image where the caller names it with `aria-label`. */
export function StatusShape({
  status,
  className,
  ...props
}: LucideProps & { status: Status }) {
  const { Icon, shape, ink } = SHAPE[status]
  return (
    <Icon
      aria-hidden={props['aria-label'] ? undefined : true}
      data-slot="status-shape"
      data-shape={shape}
      className={cn('size-3.5 shrink-0', ink, className)}
      {...props}
    />
  )
}

const DOT = {
  neutral: 'bg-text-3',
  ok: 'bg-ok',
  warn: 'bg-warn',
  bad: 'bg-bad',
  info: 'bg-info',
} as const

/** `need` is what waits for the person: a hand in place of the dot, and the word heavier. */
export type StatusTone = keyof typeof DOT | 'need'

/** The word: calm in the second tone; a need is warm and bold, a failure in its ink. */
const WORD: Record<StatusTone, string> = {
  neutral: 'text-text-2',
  ok: 'text-text-2',
  warn: 'text-text-2',
  need: 'font-bold text-warn',
  bad: 'text-bad',
  info: 'text-text-2',
}

const TONE: Record<Status, StatusTone> = {
  working: 'ok',
  'needs-you': 'need',
  done: 'ok',
  failed: 'bad',
  paused: 'neutral',
  asleep: 'neutral',
  idle: 'neutral',
}

/** A fact's mark: decoration only, its chip or icon-only wrapper carries the word. */
export function StatusDot({
  tone = 'neutral',
  ring = false,
  className,
}: {
  tone?: StatusTone
  /** Live work: the working shape in place of the dot. */
  ring?: boolean
  className?: string
}) {
  if (ring) return <StatusShape status="working" className={className} />
  if (tone === 'need')
    return <StatusShape status="needs-you" className={className} />
  return (
    <span
      aria-hidden="true"
      data-slot="status-dot"
      className={cn(
        'size-2 shrink-0 rounded-full',
        'forced-colors:[background-color:CanvasText] forced-colors:[forced-color-adjust:none]',
        DOT[tone],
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
  /** What a piece of work is doing: its shape and its ink. */
  status?: Status
  /** The tone of any other fact (valid, off, out of date): a dot. */
  tone?: StatusTone
  /** Live work, for a fact that is not one of these states. */
  ring?: boolean
}

/** State = shape + word. Boxed Tag/Badge components are for facts. */
export function StatusChip({
  children,
  status,
  tone = status ? TONE[status] : 'neutral',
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
        'inline-flex min-w-0 items-center gap-2 text-caption font-medium whitespace-nowrap',
        WORD[tone],
        className,
      )}
      {...props}
    >
      {status ? (
        <StatusShape status={status} />
      ) : (
        <StatusDot tone={tone} ring={ring} />
      )}
      {children}
    </span>
  )
}
