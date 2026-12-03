// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION BY ITS TOOL AND ITS STATUS IN ONE MARK: the tool's own mark (ToolMark: Claude
// Code, Codex, Antigravity, OpenCode, Ollama, Cursor...) with the session's status as a badge on
// its corner, in the shape and color the status has everywhere (session-status.tsx). Where a
// list of sessions drew the same green dot on every row, each row now says which tool runs it
// at a glance, and the badge still says whether it works, waits for the person or is over.
//
// The badge is the status's own glyph: a caller that holds the status passes it (decoration,
// or named by its word with `labelled`), and a view that draws its state through an adapter of
// its own (the cockpit's RailGlyph of runRailState) passes that glyph as the children. With
// neither, the mark is the tool's alone, for a place that says the status beside it.
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { ToolMark } from '@/features/agentops/tool-mark'
import { SessionStatusMark } from './session-status'
import type { SessionStatus } from './session-display-state'

const SIZE = {
  sm: 'size-5 rounded-[5px]',
  base: 'size-6 rounded-[6px]',
  lg: 'size-8 rounded-[8px]',
} as const

/** The shapes of session-status.tsx, drawn to the badge's size. */
const BADGE_SHAPES =
  '[&_[data-shape=disc]]:m-0 [&_[data-shape=disc]]:size-2 [&_[data-shape=diamond]]:m-0 [&_[data-shape=diamond]]:size-[7px] [&_svg]:size-3'

export function SessionToolMark({
  driver,
  status,
  size = 'sm',
  labelled = false,
  className,
  children,
}: {
  /** The tool's driver ("claude", "codex", "opencode"); null draws the status alone. */
  driver: string | null
  /** The session's status, drawn as the badge. */
  status?: SessionStatus
  size?: keyof typeof SIZE
  /** The status badge is an image named by the status's word (the row does not say it). */
  labelled?: boolean
  className?: string
  /** The badge, drawn by the caller's own state glyph, in place of `status`. */
  children?: ReactNode
}) {
  const badge =
    children ??
    (status ? (
      <SessionStatusMark status={status} decorative={!labelled} />
    ) : null)
  const named = labelled || children != null
  if (!driver)
    return (
      <span
        data-slot="session-tool-mark"
        data-session-status={status}
        aria-hidden={!named || undefined}
        className={cn(
          'inline-grid shrink-0 place-items-center',
          SIZE[size],
          className,
        )}
      >
        {badge}
      </span>
    )
  return (
    <span
      data-slot="session-tool-mark"
      data-session-status={status}
      data-driver={driver}
      aria-hidden={!named || undefined}
      className={cn('relative inline-flex shrink-0', className)}
    >
      <ToolMark driver={driver} className={SIZE[size]} />
      {badge ? (
        <span
          data-slot="session-tool-mark-status"
          className={cn(
            'absolute -right-1 -bottom-1 grid place-items-center rounded-full bg-surface ring-2 ring-surface',
            size === 'lg' ? 'size-4' : 'size-3.5',
            BADGE_SHAPES,
          )}
        >
          {badge}
        </span>
      ) : null}
    </span>
  )
}
