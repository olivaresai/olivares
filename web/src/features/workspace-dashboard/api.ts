// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { http } from '@/lib/api'
import type { TenantRequestOptions } from '@/lib/api/client'
import type { components, paths } from '@/lib/api/openapi.gen'

/** A workspace's counts (GET /v1/workspaces/{id}/summary). Each `*_capped` says the count
 * beside it is a floor ("at least N"), never a total: the engine's count stops at its cap. */
export type WorkspaceSummaryDTO = components['schemas']['WorkspaceSummary']

/** Every kind that declares workspace lineage, counted by the engine's one contents read. */
export type WorkspaceContentsDTO = components['schemas']['WorkspaceContents']

/** One kind a workspace holds; `capped` says `count` is a floor, never a total. */
export type WorkspaceKindCountDTO = WorkspaceContentsDTO['kinds'][number]

/** One agent of a workspace, as GET /v1/agents lists it. */
export type AgentBriefDTO = components['schemas']['Agent']

type AgentPageDTO =
  paths['/v1/agents']['get']['responses'][200]['content']['application/json']

type WorkspaceDTO = components['schemas']['Workspace']

/** Where a session folder is served over SFTP and SCP, from GET .../workspaces/{ref}/sftp. */
export type FolderSftpDTO =
  paths['/v1/m/sessions/workspaces/{ref}/sftp']['get']['responses'][200]['content']['application/json']

/** The short-lived credential of POST .../workspaces/{ref}/sftp. The private key is shown
 * once; `read_only` says the person lacks write, create or erase on the folder. */
export type FolderSftpCredentialDTO =
  paths['/v1/m/sessions/workspaces/{ref}/sftp']['post']['responses'][201]['content']['application/json']

const DASHBOARD_LIST_CEILING = 10

const folderSftpPath = (folderRef: string) =>
  `/v1/m/sessions/workspaces/${encodeURIComponent(folderRef)}/sftp`

export const workspaceDashboardApi = {
  summary: (workspaceId: string) =>
    http.get<WorkspaceSummaryDTO>(`/v1/workspaces/${workspaceId}/summary`),

  agents: (workspaceId: string) =>
    http.get<AgentPageDTO>('/v1/agents', {
      query: { workspace_id: workspaceId, limit: DASHBOARD_LIST_CEILING },
    }),

  workspace: (workspaceId: string) =>
    http.get<WorkspaceDTO>(`/v1/workspaces/${workspaceId}`),

  contents: (
    workspaceId: string,
    scope: TenantRequestOptions & { signal?: AbortSignal },
  ) =>
    http.get<WorkspaceContentsDTO>(
      `/v1/workspaces/${encodeURIComponent(workspaceId)}/contents`,
      scope,
    ),

  /** 404 where this server does not serve SFTP for the folder. */
  folderSftp: (
    folderRef: string,
    scope: TenantRequestOptions & { signal?: AbortSignal },
  ) => http.get<FolderSftpDTO>(folderSftpPath(folderRef), scope),

  folderSftpConnect: (folderRef: string, scope: TenantRequestOptions) =>
    http.post<FolderSftpCredentialDTO>(
      folderSftpPath(folderRef),
      undefined,
      scope,
    ),
}

export const workspaceDashboardKeys = {
  summary: (tenant: string | null, wsId: string) =>
    ['workspace-dashboard', 'summary', tenant, wsId] as const,
  agents: (tenant: string | null, wsId: string) =>
    ['workspace-dashboard', 'agents', tenant, wsId] as const,
  groups: (tenant: string | null, wsId: string) =>
    ['workspace-dashboard', 'groups', tenant, wsId] as const,
  workspace: (tenant: string | null, wsId: string) =>
    ['workspace-dashboard', 'workspace', tenant, wsId] as const,
  contents: (tenant: string, wsId: string) =>
    ['workspace-dashboard', 'contents', tenant, wsId] as const,
  folderSftp: (tenant: string, folderRef: string) =>
    ['workspace-dashboard', 'folder-sftp', tenant, folderRef] as const,
}
