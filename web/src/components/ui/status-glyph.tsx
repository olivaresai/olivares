// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import type { HTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'
import { cn } from '@/lib/utils'
import {
  StatusChip,
  StatusShape,
  type Status as ShapeStatus,
} from './status-chip'

/** The states of any work. Only a session sleeps, and its own chip says so (session-status.tsx). */
export type Status = Exclude<ShapeStatus, 'asleep'>

/**
 * StatusGlyph — a state of work with its localized word, drawn by the shared shape.
 *
 * ⛔ IT ALWAYS RENDERS ITS WORD. Beside the shape by default; with `showLabel={false}` the
 *    shape is an image whose accessible name is the word. Color never carries a status
 *    alone. A blank word, or a status the component has no word for, throws at render.
 */
const WORD_KEY: Record<Status, string> = {
  working: 'ui.status.working',
  'needs-you': 'ui.status.needsYou',
  done: 'ui.status.done',
  failed: 'ui.status.failed',
  paused: 'ui.status.paused',
  idle: 'ui.status.idle',
}

export interface StatusGlyphProps extends Omit<
  HTMLAttributes<HTMLSpanElement>,
  'children'
> {
  status: Status
  /** The word. Defaults to the localized word of the status; a blank word throws. */
  label?: string
  /** Show the word beside the shape (default), or carry it only as the accessible name. */
  showLabel?: boolean
  /** A detail after the word, such as the elapsed time: "Working · 6m 12s". */
  detail?: string
}

export function StatusGlyph({
  status,
  label,
  showLabel = true,
  detail,
  className,
  ...props
}: StatusGlyphProps) {
  const { t } = useTranslation('common')
  const key = WORD_KEY[status] as string | undefined
  const word = label ?? (key ? t(key) : undefined)
  if (!word || word.trim() === '') {
    throw new Error(
      `StatusGlyph needs its word: status "${String(status)}" has none.`,
    )
  }
  const name = detail ? `${word} · ${detail}` : word

  if (!showLabel) {
    return (
      <span
        role="img"
        aria-label={name}
        data-slot="status-glyph"
        data-status={status}
        className={cn('inline-flex shrink-0 items-center', className)}
        {...props}
      >
        <StatusShape status={status} />
      </span>
    )
  }

  return (
    <StatusChip
      status={status}
      data-slot="status-glyph"
      data-status={status}
      className={className}
      {...props}
    >
      <span>{word}</span>
      {detail ? ' ' : null}
      {detail ? (
        <span className="text-text-3 tabular-nums">· {detail}</span>
      ) : null}
    </StatusChip>
  )
}
