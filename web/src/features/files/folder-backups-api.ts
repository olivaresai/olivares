// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// The backups of one folder. Every screen derives its types from these two functions.
import { http } from '@/lib/api'
import type { RequestOptions, TenantRequestOptions } from '@/lib/api/client'
import type { paths } from '@/lib/api/openapi.gen'

type FolderBackups =
  paths['/v1/m/sessions/workspaces/{ref}/backups']['get']['responses'][200]['content']['application/json']
type RestoredFolder =
  paths['/v1/m/sessions/workspaces/{ref}/restore']['post']['responses'][201]['content']['application/json']

export const folderBackupsApi = {
  /** The backups that hold the folder, the newest first, and whether this person may restore
   * it. 501 where the server keeps no backups, 403 or 404 where the person may not see them. */
  list: (
    ref: string,
    opts: TenantRequestOptions & Pick<RequestOptions, 'signal'>,
  ) =>
    http.get<FolderBackups>(
      `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}/backups`,
      opts,
    ),

  /** Puts what a backup holds of the folder into a new subfolder of it and answers when the
   * copy is whole. It never writes on top of a file. `links` names the first symbolic links
   * left out, and none of another person's own folder; `links_left_out` counts them all. */
  restore: (
    ref: string,
    body: { backup: string; to?: string; passphrase?: string },
    opts: TenantRequestOptions &
      Pick<RequestOptions, 'signal' | 'dispatchGuard'>,
  ) =>
    http.post<RestoredFolder>(
      `/v1/m/sessions/workspaces/${encodeURIComponent(ref)}/restore`,
      body,
      opts,
    ),
}

export const folderBackupsKey = (tenant: string, ref: string) =>
  ['folder-backups', tenant, ref] as const
