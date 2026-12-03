// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// OPEN A WORKSPACE FILE SIDE-BY-SIDE FROM A CONVERSATION CHIP OR LINK.
// Provided by WorkSurface for the active session so clicking a PathChip or
// Markdown file link opens WorkspaceFileViewer directly in the right pane at
// the exact line or line range, while preserving external editor links in the
// chip's context menu and in standalone contexts.
import { createContext, useContext } from 'react'

export interface OpenFileTarget {
  /** Path relative to the session workspace root. */
  relativePath: string
  /** Optional 1-based start line to reveal and highlight. */
  line?: number
  /** Optional 1-based inclusive end line for range highlighting. */
  endLine?: number
}

export type OpenFileHandler = (target: OpenFileTarget) => void

export const OpenFileContext = createContext<OpenFileHandler | null>(null)

export function useOpenFile(): OpenFileHandler | null {
  return useContext(OpenFileContext)
}

/** Parses a URL `line` search parameter ("73" or "73-78") into start and optional end line. */
export function parseLineRangeParam(raw: string | undefined): {
  line?: number
  endLine?: number
} {
  if (!raw) return {}
  const m = /^(\d+)(?:-(\d+))?$/.exec(raw.trim())
  if (!m) return {}
  const line = Number(m[1])
  if (!Number.isFinite(line) || line < 1) return {}
  const end = m[2] ? Number(m[2]) : undefined
  if (end !== undefined && Number.isFinite(end) && end > line) {
    return { line, endLine: end }
  }
  return { line }
}

/** Formats a line or line range into the canonical URL search parameter value. */
export function formatLineRangeParam(
  line?: number,
  endLine?: number,
): string | undefined {
  if (line === undefined || !Number.isFinite(line) || line < 1) return undefined
  const start = Math.floor(line)
  if (endLine !== undefined && Number.isFinite(endLine) && endLine > start) {
    return `${start}-${Math.floor(endLine)}`
  }
  return String(start)
}
