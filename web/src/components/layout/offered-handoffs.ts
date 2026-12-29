// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE HANDOFFS OFFERED TO A PERSON, AS A SEAM. Handoffs between agents and people are Olivares AI
// Engineer: their console feature, web/src/features/communications, is not
// in the Community export. The session rail and Now's queue list the handoffs offered to the person
// beside their sessions, so they read them through this seam: the feature, where the build holds
// it, provides the reader (features/communications/offered-handoffs.ts, found by the glob below as
// the registry finds a feature's edition-views.tsx); a build without it has none, and the rail and
// Now list sessions only.

/** What the rail reads of one offered handoff: its carrier, its work item, who offered it, when. */
export interface RailHandoff {
  carrier: { delivery_id: string }
  work_item: { id: string }
  handoff: {
    from: { ref: string }
    /** The name of who offered it, and of the person who started that session, when known. */
    from_name?: string
    from_person?: string
    created_at: string
    state?: string
  }
}

/** The reader a build that holds handoffs provides. */
export interface OfferedHandoffsReader {
  /** The query key the reads of one workspace live under, so the feature's writes refresh it. */
  key: (
    tenant: string | null,
    epoch: number,
    workspace: string,
  ) => readonly unknown[]
  /** The handoffs offered to this person in the workspace, newest first, at most `limit`. */
  list: (
    args: { workspace: string; limit: number; tenant: string | null },
    signal?: AbortSignal,
  ) => Promise<{ items: RailHandoff[] }>
}

const provided = import.meta.glob<OfferedHandoffsReader>(
  '../../features/*/offered-handoffs.ts',
  { eager: true, import: 'offeredHandoffs' },
)

/** The build's reader, or null where the build holds no handoffs (the Community export). */
export const offeredHandoffsReader: OfferedHandoffsReader | null =
  Object.values(provided)[0] ?? null
