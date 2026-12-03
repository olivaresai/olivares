// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useEffect } from 'react'
import { infiniteQueryOptions, useInfiniteQuery } from '@tanstack/react-query'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'

/** One page of the traversal. The same read, with the same key, as Files and its search:
 * a complete walk in ID order (`pagination: 'cursor'`), 200 folders at a time. The recency
 * page of the engine ignores the cursor, so it can never reach the 201st folder. */
const FOLDER_PAGE = {
  state: 'active',
  limit: 200,
  pagination: 'cursor',
} as const

/** Whether a session started in a folder of this mount mode writes there, as the
 * engine grants it: only a read-only mount keeps it to reading, and write_no_delete
 * writes and creates without erasing. */
export function sessionWrites(mountMode: string): boolean {
  return mountMode !== 'ro'
}

/** The folders read so far, once each and newest first (the order the recency page had,
 * which the traversal's ID order does not keep), and whether the engine still says there
 * are more beyond the last page read. */
function folderList(data: {
  pages: { items: WorkspaceDTO[]; has_more?: boolean }[]
}): { items: WorkspaceDTO[]; has_more: boolean } {
  const seen = new Set<string>()
  const items = data.pages
    .flatMap((page) => page.items)
    .filter((w) => !seen.has(w.workspace_ref) && !!seen.add(w.workspace_ref))
  // Array.sort is stable: folders without a creation time keep the order they came in.
  items.sort((a, b) =>
    a.created_at && b.created_at ? b.created_at.localeCompare(a.created_at) : 0,
  )
  return { items, has_more: data.pages.at(-1)?.has_more === true }
}

/** The registered folders a session can start in, for one sign-in and organization. One
 * cache entry: the New session form's folder field and Home's list of a person's folders
 * ask the same question, and Files' search keeps the same entry. */
export function registeredFoldersQuery(tenant: string | null, epoch: number) {
  return infiniteQueryOptions({
    queryKey: [
      ...agentOpsKeys.boundaryScope(tenant, epoch),
      'workspaces',
      FOLDER_PAGE,
    ],
    queryFn: ({ pageParam, signal }) =>
      agentOpsApi.listWorkspaces(
        { ...FOLDER_PAGE, cursor: pageParam },
        { tenant: tenant as string, signal },
      ),
    initialPageParam: undefined as string | undefined,
    // A page that offers more with no cursor, or one already read, ends the walk: the
    // list then says it is cut instead of asking again for ever.
    getNextPageParam: (last, _pages, _param, params) =>
      last.has_more && last.cursor && !params.includes(last.cursor)
        ? last.cursor
        : undefined,
    select: folderList,
    enabled: !!tenant,
    staleTime: 0,
  })
}

/** Every registered folder: reads the pages one after the other until the engine has no
 * more, so the picker and the list are complete and the newest is the newest of all. A
 * page that fails stops the walk (the error is the query's) and what was read stays. */
export function useRegisteredFolders(tenant: string | null, epoch: number) {
  const query = useInfiniteQuery(registeredFoldersQuery(tenant, epoch))
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError } = query
  const { fetchNextPage } = query
  useEffect(() => {
    if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError)
      void fetchNextPage()
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage])
  return query
}
