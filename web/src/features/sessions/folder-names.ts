// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE REGISTERED FOLDERS' NAMES, BY WORKSPACE REF: what every surface that names a session by
// its folder (the Sessions table, the sidebar, Overview, the cockpit) calls the folder. One
// rule, so a folder is never «My files» on one screen and its owner's account id on the next.
//
// A person's own folder lives in a directory named by their account id; the engine registers
// it as «My files» in English. The console says it in the reader's language, and only to its
// owner: an administrator who sees another person's session reads «Personal folder», never
// «My files» for a folder that is not theirs, and never the id.
//
// ⛔ ONLY THE FOLDERS ON SCREEN ARE READ. The sidebar is on every page and an organization
//    may register hundreds of folders: a surface asks for the folders its own sessions name,
//    one read each, under the same key the session's header reads its folder with
//    (thread-header.tsx), so a folder read once is named everywhere without asking again.
import { useQueries, useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'
import { folderName, PERSONAL_FOLDER, type FolderNames } from './folder'
import type { UnifiedSession } from './provenance'
import './i18n'

export type { FolderNames } from './folder'

/** The permission that reads a registered folder: without it nothing is asked. */
export const FOLDER_READ = 'sessions:workspace:read'

/** The words a folder's name may be said in, in the reader's language. */
export interface FolderWords {
  myFiles: string
  personal: string
}

/** A folder's name as a person reads it, by the rule above. `owner` is the reader's account id. */
export function registeredFolderName(
  w: Pick<WorkspaceDTO, 'name' | 'personal' | 'root_path' | 'workspace_ref'>,
  owner: string | null | undefined,
  words: FolderWords,
): string {
  if (w.personal)
    return owner && folderName(w.root_path) === owner
      ? words.myFiles
      : words.personal
  // A folder registered under its own path has no name of its own: its directory says it.
  const name = w.name?.trim()
  return (
    (name && name !== w.root_path ? name : null) ||
    folderName(w.root_path) ||
    w.workspace_ref
  )
}

/** The names of the folders `items` lists, keyed by workspace ref, and the words for a
 * person's own folder, which name one that `items` does not hold. */
export function folderNamesOf(
  items: readonly WorkspaceDTO[],
  owner: string | null | undefined,
  words: FolderWords,
): FolderNames {
  return new Map([
    [PERSONAL_FOLDER, words.personal],
    ...(owner ? [[owner, words.myFiles] as const] : []),
    ...items.map(
      (w) => [w.workspace_ref, registeredFolderName(w, owner, words)] as const,
    ),
  ])
}

/** The workspace refs the runs of `sessions` work in, each once. */
export function sessionFolderRefs(
  sessions: readonly UnifiedSession[],
): string[] {
  return [
    ...new Set(
      sessions.flatMap((s) =>
        s.runs.flatMap((r) => (r.workspace_ref ? [r.workspace_ref] : [])),
      ),
    ),
  ]
}

/** The reader's account id and the words a folder's name may be said in, for
 * `registeredFolderName`. */
export function useFolderWords(): {
  owner: string | undefined
  words: FolderWords
} {
  const { t } = useTranslation('sessions')
  const { principal } = useAuth()
  const myFiles = t('folder.myFiles')
  const personal = t('folder.personal')
  const words = useMemo(() => ({ myFiles, personal }), [myFiles, personal])
  return { owner: principal?.user_id, words }
}

/**
 * The names of the folders `refs` name. A folder whose read is on its way, failed, or that
 * the person may not read has no name here: every caller then says the directory's last name,
 * as it did before the names were read.
 */
export function useFolderNames(
  refs: readonly (string | null | undefined)[],
): FolderNames {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const { owner, words } = useFolderWords()
  const readable = !!activeTenant && can(FOLDER_READ)
  const wanted = [...new Set(refs.filter((r): r is string => !!r))].sort()
  const reads = useQueries({
    queries: wanted.map((ref) => ({
      queryKey: [
        ...agentOpsKeys.boundaryScope(activeTenant, boundary.epoch),
        'workspace',
        ref,
      ],
      queryFn: ({ signal }: { signal: AbortSignal }) =>
        agentOpsApi.getWorkspace(ref, { tenant: activeTenant!, signal }),
      enabled: readable,
      // A folder is named once per visit: the name changes only when an administrator
      // renames it, and the next page read carries it.
      staleTime: 60_000,
    })),
  })
  const found = reads.flatMap((read) => (read.data ? [read.data] : []))
  // `found` is a new array each render; what the names depend on is each folder's ref, name,
  // kind and directory, so the map (and every memo that reads it) changes only with those.
  const key = found
    .map((w) =>
      [w.workspace_ref, w.name ?? '', w.personal ? 1 : 0, w.root_path].join(
        '\u0001',
      ),
    )
    .join('\u0000')
  return useMemo(
    () => folderNamesOf(found, owner, words),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, owner, words],
  )
}

/**
 * The names of the folders one page of the folder list holds: the Sessions page names every
 * row's folder from the list it already reads for its rail's folder headings.
 */
export function useListedFolderNames(limit: number): FolderNames {
  const { activeTenant, can } = useAuth()
  const { owner, words } = useFolderWords()
  const readable = !!activeTenant && can(FOLDER_READ)
  const { data } = useQuery({
    queryKey: agentOpsKeys.workspaces(activeTenant, { limit }),
    queryFn: ({ signal }) =>
      agentOpsApi.listWorkspaces({ limit }, { tenant: activeTenant!, signal }),
    enabled: readable,
  })
  return useMemo(
    () => folderNamesOf(readable ? (data?.items ?? []) : [], owner, words),
    [readable, data, owner, words],
  )
}
