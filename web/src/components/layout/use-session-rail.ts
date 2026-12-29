// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// Each rail source follows its own journey's read authority.
import { InvariantError } from '@/lib/api/invariant-error'
import type { ListResponse } from '@/lib/api/types'
import { useQuery } from '@tanstack/react-query'
import { useRouterState } from '@tanstack/react-router'
import { useEffect } from 'react'
import { useAuth } from '@/lib/auth/context'
import { isGlobalAccount } from '@/lib/auth/rbac'
import { useWorkspaceStore } from '@/stores/workspace'
import { useClock } from '@/features/shared/clock'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import { APPROVAL_READ } from '@/features/governance/use-pending-approvals'
import { offeredHandoffsReader } from './offered-handoffs'
import { useStoredOnlyView } from '@/features/console/commercial-edition'
import { useViewAccess } from '@/features/navigation/authorization'
import { viewById } from '@/features/navigation/model'
import { sessionsApi, sessionsKeys } from '@/features/sessions/api'
import { SESSION_PARAM } from '@/features/sessions/session-address'
import { useFolderNames } from '@/features/sessions/folder-names'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import type { RailStatus } from './session-rail'
import { attentionSnapshots, type AttentionSnapshot } from './session-attention'
import {
  RAIL_ROWS_PER_GROUP,
  activeSessions,
  aliveSessions,
  openSessions,
  ownSources,
  railFolderRefs,
  railGroups,
  type RailGroup,
} from './session-rail-model'

/** Counts use all pages. Row caps belong only to the display model. */
const RAIL_LIVE_PARAMS = { limit: 200, pagination: 'cursor' } as const

async function allSessionPages<T>(
  load: (cursor?: string) => Promise<ListResponse<T>>,
  signal: AbortSignal,
): Promise<ListResponse<T>> {
  const items: T[] = []
  const seen = new Set<string>()
  let cursor: string | undefined
  for (;;) {
    signal.throwIfAborted()
    const page = await load(cursor)
    items.push(...page.items)
    if (!page.has_more) return { items, has_more: false }
    if (!page.cursor || seen.has(page.cursor))
      throw new InvariantError('session_page_stalled')
    cursor = page.cursor
    seen.add(cursor)
  }
}
/** The rail follows the stream at the pace of a glance, not of a work surface. */
const RAIL_REFRESH_MS = 20_000
/** While a run works or waits, its row changes state soon: follow it closely. */
const RAIL_ACTIVE_REFRESH_MS = 5_000
const ACTIVE_RUN_STATES = new Set([
  'pending',
  'running',
  'idle',
  'waiting_approval',
])

export interface SessionRailData {
  /** False when this principal may read no source: no rail is drawn. */
  visible: boolean
  groups: RailGroup[]
  attention: AttentionSnapshot[]
  attentionReady: boolean
  /** The person's own: live, Needs you and Working; needsYou, the Sessions badge and "N need
   * you"; open, those the list shows that have not ended ("N sessions open").
   * Everybody's the person may read, since Stop all ends them all: active, every session that
   * works or waits for a person, folded away or not (while one does, Stop all is offered);
   * running, every session it would end, idle and archived ones too. */
  sessionCounts: {
    live: number
    needsYou: number
    active: number
    running: number
    open: number
  }
  status: RailStatus
  allTo: '/sessions' | '/communications/handoffs'
}

/** Whether a waiting session's row may link to its approval: the view opens and the
 * principal reads approvals. One rule for the rail and for Now's queue. */
export function useCanOpenApprovals(): boolean {
  const { navigable } = useViewAccess()
  const { can } = useAuth()
  const approvalsView = viewById('permissions')
  return !!approvalsView && navigable(approvalsView) && can(APPROVAL_READ)
}

/** The sessions this engine operates, what a person started from New session: every one this
 * person may read, other people's too. The shell draws the person's own of them, and a page that
 * shows all of them asks for nothing more. */
export function useReadableRuns(background = false) {
  const { navigable } = useViewAccess()
  const boundary = useAuthBoundary()
  const runsView = viewById('agentops')
  const readRuns = !!boundary.tenant && !!runsView && navigable(runsView)
  const runs = useQuery({
    queryKey: [
      ...agentOpsKeys.runsScoped(
        boundary.tenant,
        boundary.epoch,
        RAIL_LIVE_PARAMS,
      ),
      'shell-rail',
    ],
    queryFn: ({ signal }) =>
      allSessionPages(
        (cursor) =>
          agentOpsApi.listRuns(
            { ...RAIL_LIVE_PARAMS, cursor },
            { tenant: boundary.tenant, signal },
          ),
        signal,
      ),
    enabled: readRuns,
    refetchIntervalInBackground: background,
    refetchInterval: (query) =>
      query.state.data?.items.some((r) => ACTIVE_RUN_STATES.has(r.state))
        ? RAIL_ACTIVE_REFRESH_MS
        : RAIL_REFRESH_MS,
    staleTime: RAIL_ACTIVE_REFRESH_MS / 2,
  })
  return { readRuns, runs }
}

/** The sessions the engine observes, with those started outside it: every one this person may
 * read, shared with a page as {@link useReadableRuns} is. */
export function useReadableLive(background = false) {
  const { navigable } = useViewAccess()
  const boundary = useAuthBoundary()
  const sessionsView = viewById('sessions')
  const readSessions =
    !!boundary.tenant && !!sessionsView && navigable(sessionsView)
  const live = useQuery({
    queryKey: sessionsKeys.liveScoped(
      boundary.tenant,
      boundary.epoch,
      RAIL_LIVE_PARAMS,
    ),
    queryFn: ({ signal }) =>
      allSessionPages(
        (cursor) =>
          sessionsApi.live(
            { ...RAIL_LIVE_PARAMS, cursor },
            { tenant: boundary.tenant, signal },
          ),
        signal,
      ),
    enabled: readSessions,
    refetchInterval: RAIL_REFRESH_MS,
    refetchIntervalInBackground: background,
    staleTime: RAIL_REFRESH_MS / 2,
  })
  return { readSessions, live }
}

/** The person's own sessions, observed and operated, and the handoffs offered to them. */
export function useSessionRail(background = false): SessionRailData {
  const { principal } = useAuth()
  const now = useClock(true, { everyMs: 60_000 })
  const canOpenApprovals = useCanOpenApprovals()
  const { readSessions, live } = useReadableLive(background)
  const { readRuns, runs } = useReadableRuns(background)
  // A session just started carries session=run:<ref> before the next poll:
  // read the runs again so its row is in the rail at once.
  const opened = useRouterState({
    select: (s): string | null => {
      const v = (s.location.search as Record<string, unknown>)[SESSION_PARAM]
      return typeof v === 'string' ? v : null
    },
  })
  const { data: runsData, refetch: refetchRuns } = runs
  useEffect(() => {
    if (
      readRuns &&
      opened?.startsWith('run:') &&
      runsData &&
      !runsData.items.some((r) => `run:${r.run_ref}` === opened)
    )
      void refetchRuns()
  }, [readRuns, opened, runsData, refetchRuns])
  const { readHandoffs, handoffs } = useOfferedHandoffs()

  const reads = [
    readSessions ? live : null,
    readRuns ? runs : null,
    readHandoffs ? handoffs : null,
  ].filter((read) => read !== null)
  const status: RailStatus = {
    loading: reads.some((read) => read.isPending),
    error: reads.some((read) => read.isError),
  }
  const everybody = {
    live: readSessions && !live.isError ? (live.data?.items ?? []) : [],
    handoffs:
      readHandoffs && !handoffs.isError ? (handoffs.data?.items ?? []) : [],
    runs: readRuns && !runs.isError ? (runs.data?.items ?? []) : [],
  }
  const sources = ownSources(everybody, principal?.user_id)
  const destinations = { sessionTo: '/sessions' as const, canOpenApprovals }
  // The rail is on every page: it reads the names of the folders its drawn rows work in,
  // and no other (a name changes a row's words, never its group or its place).
  const unnamed = railGroups(sources, now, destinations)
  const folderNames = useFolderNames(railFolderRefs(unnamed))
  const groups =
    folderNames.size > 0
      ? railGroups({ ...sources, folderNames }, now, destinations)
      : unnamed
  const allTo =
    readSessions || readRuns ? '/sessions' : '/communications/handoffs'
  return {
    visible: readSessions || readRuns || readHandoffs,
    groups,
    // The age of a turn end is measured at the poll that read it, not at the minute tick.
    attention: attentionSnapshots(
      sources,
      Math.max(live.dataUpdatedAt, runs.dataUpdatedAt),
    ),
    attentionReady:
      (!readSessions || live.isSuccess) && (!readRuns || runs.isSuccess),
    sessionCounts: {
      live: groups
        .filter((g) => g.id === 'needsYou' || g.id === 'working')
        .reduce((n, g) => n + g.sessionTotal, 0),
      needsYou: groups.find((g) => g.id === 'needsYou')?.sessionTotal ?? 0,
      active: activeSessions(everybody),
      running: aliveSessions(everybody),
      open: openSessions(sources),
    },
    status,
    allTo,
  }
}

/**
 * The handoffs offered to this operator in the selected workspace: the rail's inbox read,
 * also used by Now's "Needs you" queue (features/home/now-queue.tsx), which takes its
 * sessions from the page Now already holds instead of reading them a second time.
 */
export function useOfferedHandoffs() {
  const { navigable } = useViewAccess()
  const storedOnly = useStoredOnlyView()
  const { principal } = useAuth()
  const boundary = useAuthBoundary()
  const workspace = useWorkspaceStore((s) => s.activeWorkspace)
  const handoffsView = viewById('communicationsHandoffs')
  // A global administrator is never the recipient of a personal handoff, so the inbox
  // is not asked for that account (the handoffs page says the same). A superadmin with
  // a grant in this tenant is a member and is asked.
  // Handoffs are Olivares AI Engineer: a build without the feature has no reader, and where
  // the edition is not held a stored offer is read on its page but nobody can answer it, so
  // it waits for nobody here.
  const reader = offeredHandoffsReader
  const readHandoffs =
    !!reader &&
    !!boundary.tenant &&
    !!handoffsView &&
    navigable(handoffsView) &&
    !storedOnly(handoffsView) &&
    !!workspace &&
    !isGlobalAccount(principal, boundary.tenant)
  const handoffs = useQuery({
    queryKey: [
      ...(reader?.key(boundary.tenant, boundary.epoch, workspace ?? '') ?? [
        'offered-handoffs',
      ]),
      'shell-rail',
      'handoffs-offered',
    ],
    queryFn: ({ signal }) =>
      reader!.list(
        {
          workspace: workspace ?? '',
          limit: RAIL_ROWS_PER_GROUP,
          tenant: boundary.tenant,
        },
        signal,
      ),
    enabled: readHandoffs,
    refetchInterval: RAIL_REFRESH_MS,
    staleTime: RAIL_REFRESH_MS / 2,
  })

  return { readHandoffs, handoffs }
}
