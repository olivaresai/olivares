// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { launchedByAnother } from '@/features/agentops/run-state-word'
import type { RunDTO } from '@/lib/api/sessions/types'
import { namedRunFolder, type FolderNames } from './folder'

/**
 * ANOTHER PERSON'S SESSION IS CALLED BY THEM AND ITS FOLDER («Liam Foster, storefront-web»)
 * when nobody typed a name for it. Its words are theirs, so a phrase cut from its first
 * message is never its name, whatever an engine sends. The person's own runs, and the ones no
 * person launched, are the same objects.
 */
export function namedByTheirPerson(
  runs: readonly RunDTO[],
  viewer: string | undefined,
  names?: FolderNames,
): RunDTO[] {
  return runs.map((run) => {
    if (!launchedByAnother(run, viewer)) return run
    if (run.name?.trim())
      return run.title !== undefined ? { ...run, title: undefined } : run
    const title = [run.acts_for?.name?.trim(), namedRunFolder(run, names)]
      .filter(Boolean)
      .join(', ')
    return { ...run, title: title || undefined }
  })
}
