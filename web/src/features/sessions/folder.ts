// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

/** The folder a session works in, by its last name ("repo" for /srv/work/repo); the full
 * path goes on `title`. Null when the run reported no folder. */
export function folderName(path: string | undefined | null): string | null {
  const trimmed = path?.replace(/[/\\]+$/, '') ?? ''
  if (!trimmed) return null
  const parts = trimmed.split(/[/\\]/)
  return parts[parts.length - 1] || trimmed
}

/** A run's folder by name, or null when it is the folder Olivares created for the run
 * itself (named by the run's id, which tells a person nothing). */
export function runFolder(
  run: { workspace_path?: string; run_ref: string } | undefined,
): string | null {
  const name = folderName(run?.workspace_path)
  return name && name !== run?.run_ref ? name : null
}

/** The registered folders' names by workspace ref, as `useFolderNames` reads them, and what a
 * person's own folder is called: under `PERSONAL_FOLDER`, and under the reader's account id. */
export type FolderNames = ReadonlyMap<string, string>

/** The key of the word for a person's own folder; no workspace ref is empty. */
export const PERSONAL_FOLDER = ''

/** The account id a run's folder is named by, when it is its person's own folder. */
export function personalFolderOwner(
  run:
    | { workspace_path?: string; acts_for?: { user_id?: string } | null }
    | undefined,
): string | null {
  const owner = run?.acts_for?.user_id
  return owner && folderName(run?.workspace_path) === owner ? owner : null
}

/** A run's folder by the name it was registered under, when the caller holds the names;
 * otherwise by its directory's last name (`runFolder`). A person's own folder lives in a
 * directory named by their account's id, and that id tells a person nothing: it is called a
 * personal folder also where the reader may see the session and not read the folder. */
export function namedRunFolder(
  run:
    | {
        workspace_path?: string
        workspace_ref?: string
        run_ref: string
        acts_for?: { user_id?: string } | null
      }
    | undefined,
  names?: FolderNames,
): string | null {
  const registered = run?.workspace_ref
    ? names?.get(run.workspace_ref)
    : undefined
  const owner = personalFolderOwner(run)
  const personal = owner
    ? (names?.get(owner) ?? names?.get(PERSONAL_FOLDER))
    : undefined
  return registered || personal || runFolder(run)
}
