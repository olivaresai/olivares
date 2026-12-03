// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { useQuery } from '@tanstack/react-query'
import { ApiError } from '@/lib/api/errors'
import { useAuth } from '@/lib/auth/context'
import { operationsApi, operationsKeys, type HostStatus } from './api'

/** The engine samples once a minute. */
const HOST_REFETCH_MS = 60_000

/** The host read (`GET /v1/system/host`), one cache entry for the figures and the host
 *  section. Only a system administrator asks for it (`enabled`): it is their read. */
export function useHostQuery(enabled = true) {
  const { activeTenant } = useAuth()
  return useQuery({
    queryKey: operationsKeys.host(activeTenant),
    queryFn: ({ signal }) => operationsApi.host({ signal }),
    enabled,
    // A host that cannot answer will not answer a minute later.
    refetchInterval: (query) =>
      query.state.status === 'error' ? false : HOST_REFETCH_MS,
  })
}

/** The engine answers 501 where it cannot read its host (off Linux). */
export const isHostUnavailable = (error: unknown) =>
  error instanceof ApiError && error.status === 501

/** The filesystem that holds `path`: the longest mount that is `path` or one of its parents. */
export function filesystemOf(
  filesystems: HostStatus['filesystems'],
  path: string,
): HostStatus['filesystems'][number] | undefined {
  const under = (mount: string) =>
    path === mount || path.startsWith(mount.endsWith('/') ? mount : `${mount}/`)
  return filesystems
    .filter((f) => f.total_bytes > 0 && under(f.mount))
    .sort((a, b) => b.mount.length - a.mount.length)[0]
}

/** A share of a disk or of memory in use at which the host is said to need attention. */
export const FULL_PERCENT = 90

/** What the host itself shows to be short: the filesystem that holds the data folder and the
 *  memory, each at or above FULL_PERCENT. The percentages are of the two numbers sent. */
export function hostShortages(host: HostStatus): {
  disk?: number
  memory?: number
} {
  const data = filesystemOf(host.filesystems, host.session_folders.root)
  const disk = data ? (data.used_bytes / data.total_bytes) * 100 : 0
  const memory =
    host.memory.total_bytes > 0
      ? (host.memory.used_bytes / host.memory.total_bytes) * 100
      : 0
  return {
    ...(disk >= FULL_PERCENT ? { disk } : {}),
    ...(memory >= FULL_PERCENT ? { memory } : {}),
  }
}
