// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT A LISTED FOLDER IS TO THE PERSON. The engine's folder listing keeps every folder the
// person may see: an administrator still finds each person's «My files» there, to manage or
// deregister it. Each row says what the person may do with it (`access`) and whose it is
// (`owner_name`, `personal_kind`), so the pickers offer only the folders a session can start
// in, open on the person's own «My files», and never show two rows of one name without telling
// them apart.
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'
import type { WorkspaceDTO } from '@/lib/api/sessions/types'
import './i18n'

type Listed = Pick<
  WorkspaceDTO,
  | 'workspace_ref'
  | 'name'
  | 'root_path'
  | 'access'
  | 'owner_name'
  | 'personal_kind'
>

/** Whether a session of the person may start in the folder, as the listing says. A folder
 * they only read, or only manage (another person's own), is not one to start in. A row
 * without `access` (a single folder's read) is left to the launch, which the engine decides. */
export function mayWorkIn(folder: Pick<WorkspaceDTO, 'access'>): boolean {
  return folder.access === undefined || folder.access === 'work'
}

/** Whether the person may open the folder's files: every folder but one they only manage. */
export function mayOpen(folder: Pick<WorkspaceDTO, 'access'>): boolean {
  return folder.access !== 'manage'
}

/** The person's own «My files» among the folders, when the list holds it. */
export function ownFolder<T extends Pick<WorkspaceDTO, 'personal_kind'>>(
  folders: readonly T[],
): T | undefined {
  return folders.find((w) => w.personal_kind === 'own')
}

/** The class of a folder's row in a select menu: the label's span may shrink, so a long
 * label (PathText) is cut in its middle inside a menu bounded by the screen. */
export const FOLDER_MENU_ITEM =
  '[&>span:last-child]:min-w-0 [&>span:last-child]:overflow-hidden [&>span:last-child]:whitespace-nowrap'

/** The name a folder is shown by: the one it was registered under, else its path. */
export function folderTitle(folder: Pick<WorkspaceDTO, 'name' | 'root_path'>) {
  return folder.name || folder.root_path
}

/** Joins a folder's name and what tells it apart (`shared:folders.distinct`). */
export type DistinctLabel = (folder: string, detail: string) => string

/** The person's language's way of joining a folder's name and what tells it apart. */
export function useDistinctLabel(): DistinctLabel {
  const { t } = useTranslation('shared')
  return useCallback(
    (folder: string, detail: string) =>
      t('folders.distinct', { folder, detail }),
    [t],
  )
}

/** Each folder's label in one list, by ref: its name, and where two folders in the list
 * share it, what tells them apart: the owner's name when that does, else the path. */
export function folderLabels(
  folders: readonly Listed[],
  distinct: DistinctLabel,
  title: (folder: Listed) => string = folderTitle,
): Map<string, string> {
  const byTitle = new Map<string, Listed[]>()
  for (const folder of folders) {
    const same = byTitle.get(title(folder)) ?? []
    same.push(folder)
    byTitle.set(title(folder), same)
  }
  const labels = new Map<string, string>()
  for (const [name, same] of byTitle) {
    const owners = same.map((w) => w.owner_name ?? '')
    const ownersTell =
      owners.every((o) => o !== '') && new Set(owners).size === same.length
    for (const folder of same)
      labels.set(
        folder.workspace_ref,
        same.length === 1
          ? name
          : distinct(
              name,
              ownersTell ? (folder.owner_name as string) : folder.root_path,
            ),
      )
  }
  return labels
}
