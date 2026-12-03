// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Test stand-in for the engine's folder list (GET /v1/m/sessions/workspaces). It answers
// as the engine does: the recency page (newest first, `limit` widens it, `cursor` is
// ignored) and, with `pagination=cursor`, a complete traversal in ID order. Folder 1 is the
// newest and folder N the oldest, so the recency page of 200 leaves out the last of 201.
import type { WorkspaceListParams } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'

export function registeredFolders(total: number): WorkspaceDTO[] {
  return Array.from({ length: total }, (_, i) => {
    const n = i + 1
    return {
      workspace_ref: `ws_${n}`,
      name: `Folder ${n}`,
      root_path: `/srv/work/folder-${n}`,
      mount_mode: 'rw',
      max_read_bytes: 0,
      dlp_mode: 'off',
      state: 'active',
      created_at: new Date(Date.UTC(2026, 0, 1) - n * 60_000).toISOString(),
    }
  })
}

export function engineListWorkspaces(all: WorkspaceDTO[]) {
  return async (params?: WorkspaceListParams) => {
    const limit = params?.limit ?? 50
    if (params?.pagination !== 'cursor')
      return { items: all.slice(0, limit), has_more: all.length > limit }
    const from = params.cursor ? Number(params.cursor.slice(1)) : 0
    const to = Math.min(from + limit, all.length)
    return {
      items: all.slice(from, to),
      has_more: to < all.length,
      ...(to < all.length ? { cursor: `c${to}` } : {}),
    } as never
  }
}
