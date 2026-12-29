// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION BY ITS TOOL'S MARK: the tool's own mark (ToolMark: Claude Code, Codex, Antigravity,
// OpenCode, Ollama, Cursor...), whole. In a line of text it is bare; in a row and at the head of a
// card it stands in its tile. The state has its own place, a shape beside its word.
//
// ⛔ ONLY A RAIL WITH NO ROOM FOR A WORD puts the state on the mark's corner, where it covers part
//    of it: a caller that holds the status passes it (decoration, or named by its word with
//    `labelled`), and a view that draws its state through an adapter of its own (the cockpit's
//    RailGlyph of runRailState) passes that glyph as the children.
import type { ReactNode } from 'react'
import { TILE_SIZE } from '@/components/ui/tile'
import { cn } from '@/lib/utils'
import { ToolMark } from '@/features/agentops/tool-mark'
import { SessionStatusMark } from './session-status'
import type { SessionStatus } from './session-display-state'

const SIZE = { sm: 'size-5', base: TILE_SIZE.row, lg: TILE_SIZE.card } as const

/** The shapes of session-status.tsx, drawn to the badge's size. */
const BADGE_SHAPES = '[&_svg]:size-3'

export function SessionToolMark({
  driver,
  status,
  size = 'sm',
  labelled = false,
  className,
  children,
}: {
  /** The tool's driver ("claude", "codex", "opencode"). With null the badge stands alone, and
   * with no badge there is nothing to draw. */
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
  if (!driver && !badge) return null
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
      <ToolMark driver={driver} size={size} className={SIZE[size]} />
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
