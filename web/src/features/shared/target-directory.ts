// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE TARGET DIRECTORY: the names of the targets the engine assigns to, as the person
// may read them (workspaces, provider profiles, session folders, agent groups, agents, the
// people of the organization and their groups). The skills catalog names its assignment targets with
// it, and the MCP reach directory names who a server is given to; neither owns it, so it
// lives here.
import { skipToken, useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { profileLabel } from '@/lib/api/sessions/types'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { personLabel } from '@/features/console/person-label'
import { readAllPages } from '@/features/console/read-all'
import { useModuleOn } from '@/stores/modules'
import {
  useProvisionedGroups,
  useStoredAgentGroups,
} from '@/features/shared/use-stored-agent-groups'
import { useAuth } from '@/lib/auth/context'

/** Engine target kinds; a workspace is the department until departments have their own node. */
export type TargetKind =
  | 'workspace'
  | 'profile'
  | 'folder'
  | 'template'
  | 'agent_group'
  | 'agent'
  | 'group'
  | 'user'
  | 'session'

const DIRECTORY_PAGE = { limit: 1000 }
const FOLDER_PAGE = { state: 'active', limit: 200 } as const
const PROFILE_PAGE = { limit: 200 }
interface DirectoryList {
  /** `tool` is the driver every session of a profile runs; other targets name none. */
  items: Array<{ id: string; name: string; tool?: string }>
  isLoading: boolean
  error: unknown
  hasMore?: boolean
  isFetchingMore?: boolean
  loadMore?: () => void
}
export type Directory = Partial<Record<TargetKind, DirectoryList>>

export function useDirectory(tenant: string | null): Directory {
  const { can } = useAuth()
  const boundary = useAuthBoundary()
  // Session folders belong to the sessions module: without it there are none.
  const sessionsOn = useModuleOn('sessions')
  const workspaces = useQuery({
    queryKey: consoleKeys.workspaces(tenant, DIRECTORY_PAGE),
    queryFn: () => consoleApi.listWorkspaces(DIRECTORY_PAGE),
    enabled: can('tenant:read'),
  })
  const storedGroups = useStoredAgentGroups()
  const groups = useQuery({
    queryKey: consoleKeys.agentGroups(tenant, DIRECTORY_PAGE),
    queryFn: storedGroups ? () => storedGroups.list(DIRECTORY_PAGE) : skipToken,
  })
  // The groups of people. Assigning to one is Olivares AI Business; below it the ones a
  // stored assignment names stay readable, as the agent groups do.
  const peopleGroups = useProvisionedGroups(true, 'stored')
  const agents = useQuery({
    queryKey: consoleKeys.agents(tenant, DIRECTORY_PAGE),
    queryFn: () => consoleApi.listAgents(DIRECTORY_PAGE, { tenant }),
    enabled: can('agent:read'),
  })
  // The people of the organization, on the key every list of all of them shares.
  const people = useQuery({
    queryKey: [...consoleKeys.members(tenant), 'all'] as const,
    queryFn: async () => ({
      items: await readAllPages('people', (cursor) =>
        consoleApi.listMembers(false, cursor),
      ),
      has_more: false,
    }),
    enabled: can('user:read'),
  })
  const folders = useQuery({
    queryKey: agentOpsKeys.workspaces(tenant, FOLDER_PAGE),
    queryFn: ({ signal }) =>
      agentOpsApi.listWorkspaces(FOLDER_PAGE, { tenant, signal }),
    enabled: sessionsOn && can('sessions:workspace:read'),
  })
  const profiles = useInfiniteQuery({
    queryKey: [
      ...agentOpsKeys.profiles(tenant, boundary.epoch, PROFILE_PAGE),
      'skill-targets',
    ],
    queryFn: ({ pageParam, signal }) =>
      agentOpsApi.listProfiles(
        { ...PROFILE_PAGE, cursor: pageParam },
        { signal },
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (page) => (page.has_more ? page.cursor : undefined),
    enabled:
      sessionsOn &&
      can('sessions:profile:read') &&
      can('sessions:profile:write'),
  })
  const entry = (q: typeof workspaces | typeof groups | typeof agents) => ({
    items: q.data?.items ?? [],
    isLoading: q.isLoading,
    error: q.error,
  })
  return {
    workspace: entry(workspaces),
    profile: {
      items: (profiles.data?.pages.flatMap((page) => page.items) ?? []).map(
        (p) => ({ id: p.profile_ref, name: profileLabel(p), tool: p.driver }),
      ),
      isLoading: profiles.isLoading,
      error: profiles.error,
      hasMore: profiles.hasNextPage,
      isFetchingMore: profiles.isFetchingNextPage,
      loadMore: () => {
        void profiles.fetchNextPage()
      },
    },
    // A folder is named by its workspace_ref; its label is the name it was
    // registered under, else the last segment of its path.
    folder: {
      items: (folders.data?.items ?? []).map((w) => ({
        id: w.workspace_ref,
        name:
          w.name || w.root_path.split('/').filter(Boolean).pop() || w.root_path,
      })),
      isLoading: folders.isLoading,
      error: folders.error,
    },
    ...(storedGroups && { agent_group: entry(groups) }),
    agent: entry(agents),
    ...(peopleGroups.canRead && {
      group: {
        items: peopleGroups.rows.map((g) => ({
          id: g.id,
          name: g.display_name,
        })),
        isLoading: peopleGroups.isLoading,
        error: peopleGroups.error,
      },
    }),
    user: {
      items: (people.data?.items ?? []).map((m) => ({
        id: m.user_id,
        name: personLabel(m),
      })),
      isLoading: people.isLoading,
      error: people.error,
    },
  }
}
