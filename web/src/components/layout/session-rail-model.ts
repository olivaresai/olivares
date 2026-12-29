// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE SESSION RAIL, AS DATA: three groups in a fixed order, grouped by what each row needs
// from the operator. Pure, so the grouping is tested without a network or a router.
//
// A handoff offered to the operator waits for an answer, so it is in "Needs you", above
// the sessions that ask. The inbox is served without content, so a handoff row names its
// work item and its sender, and its link opens the handoff where Accept and Reject are.
import type { RailHandoff } from './offered-handoffs'
import {
  mergeSessions,
  primaryRun,
  runAwaitedApproval,
  sessionFolder,
  sessionListName,
  sessionReference,
  sessionShortId,
  sharedNames,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import { addressOf, SESSION_PARAM } from '@/features/sessions/session-address'
import type { LiveDTO } from '@/features/sessions/types'
import { identityOf } from '@/features/sessions/session-identity'
import { launchedByAnother } from '@/features/agentops/run-state-word'
import { toolName } from '@/lib/api/sessions/engine-tools'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { FolderNames } from '@/features/sessions/folder'
import { sessionDisplayState } from '@/features/sessions/session-display-state'
import {
  isArchived,
  isMarkedDone,
  isSnoozed,
} from '@/features/sessions/session-groups'
import type {
  RailState,
  SessionStatus,
} from '@/features/sessions/session-display-state'

export const RAIL_GROUP_IDS = [
  'needsYou',
  'working',
  'earlier',
  'snoozed',
  'archived',
] as const
export type RailGroupId = (typeof RAIL_GROUP_IDS)[number]

/** Rows per group. The sidebar shows about eight rows; the rest are one click away. */
export const RAIL_ROWS_PER_GROUP = 8

/** The state a row's glyph and word say. */
export type { RailState } from '@/features/sessions/session-display-state'

export interface RailRow {
  key: string
  kind: 'session' | 'handoff'
  state: RailState
  /** The one of five states the row's mark and word say (Sessions, Now, the palette). */
  status: SessionStatus
  /** The engine's own title for the row, or null when it sent none. */
  title: string | null
  /** A reference the row can always be named by: the session or work item id. */
  reference: string
  /** Engine and agent of a session; null when the engine sent neither. A launched session
   * says its tool by the tool's own name ("Claude Code", never the driver key "claude"). */
  meta: string | null
  /** The session's tool (its driver key, "claude", "codex"), for its mark; null when the
   * engine sent none (a handoff). */
  driver?: string | null
  /** The model the session ran on or asked for, as the engine sent it; null when none. */
  model?: string | null
  /** The folder the session works in, by its name; null when it names none. */
  folder?: string | null
  /** The provider profile (an account) the session runs under, when it has one. */
  profileRef?: string
  /** The registered folder the session works in, when a run names one: the folders whose
   * names a caller reads are the ones its rows show. */
  workspaceRef?: string
  /** The person marked it done: it is under Earlier whatever it is doing. */
  markedDone?: true
  /** The sender of a handoff. */
  from?: string
  /** Whole minutes since the row last changed (a running session: since it started). */
  minutes: number
  /** Where the row opens: a registry path and the search it carries. A session waiting
   * on an approval opens the request itself. */
  to: '/sessions' | '/communications/handoffs' | '/permissions'
  search: Record<string, string>
  /** The same address as one string, for a reader and a test. */
  href: string
}

export interface RailGroup {
  id: RailGroupId
  /** The first RAIL_ROWS_PER_GROUP rows of the group. */
  rows: RailRow[]
  /** How many rows the group holds before the cap: what a count must say. */
  total: number
  /** Sessions only, excluding offered handoffs, before the display cap. */
  sessionTotal: number
}

export interface RailSources {
  live: readonly LiveDTO[]
  handoffs: readonly RailHandoff[]
  /** The sessions this console's engine operates (launched runs). */
  runs?: readonly RunDTO[]
  /** The registered folders' names (`useFolderNames`): a row calls its folder by the name it
   * was registered under, never by the directory its owner's id names. */
  folderNames?: FolderNames
}

/** What the shell lists and counts: `sources` without the sessions another person launched,
 * which whoever holds oversight is sent in the same read. A session is of whom its run is
 * (`primaryRun`, the one its row and its card show), and it leaves whole, with what was
 * observed of it. One that no person launched stays. */
export function ownSources(
  sources: RailSources,
  userId: string | undefined,
): RailSources {
  if (!sources.runs?.some((run) => launchedByAnother(run, userId)))
    return sources
  const theirs = new Set<unknown>(
    mergeSessions([...sources.live], [...sources.runs])
      .filter((s) => launchedByAnother(primaryRun(s.runs), userId))
      .flatMap((s) => [s.live, ...(s.echoes ?? []), ...s.runs]),
  )
  return {
    ...sources,
    live: sources.live.filter((l) => !theirs.has(l)),
    runs: sources.runs.filter((r) => !theirs.has(r)),
  }
}

interface RailDestinations {
  sessionTo?: '/sessions'
  canOpenApprovals?: boolean
  /** Which sessions a caller lists in Needs you (handoffs are always listed). It decides
   * from the merged session, not the row's key, and runs before the display cap. */
  keepNeeds?: (row: RailRow, session: UnifiedSession) => boolean
}

export function approvalDestination(approval: string) {
  return { to: '/permissions', search: { tab: 'approvals', approval } } as const
}

function minutesSince(iso: string | undefined, now: number): number {
  const at = iso ? Date.parse(iso) : Number.NaN
  if (Number.isNaN(at)) return 0
  return Math.max(0, Math.floor((now - at) / 60_000))
}

/** Distinguish repeated titles with the short session identifier. */
function distinctTitle(
  title: string | null,
  s: UnifiedSession,
  shared: ReadonlySet<string>,
): string | null {
  return title && shared.has(title) ? `${title} · ${sessionShortId(s)}` : title
}

/** What a session's row says: the one place this file asks the classifier. */
function displayOf(s: UnifiedSession) {
  return sessionDisplayState(s)
}

/** One row per session: a launched run and what was observed of it are one session
 * (`mergeSessions`, the join the Sessions page and Now use), so one launch is one row. */
function sessionRow(
  s: UnifiedSession,
  now: number,
  shared: ReadonlySet<string> = new Set(),
  destinations: RailDestinations = {},
  names?: FolderNames,
): RailRow {
  const run = primaryRun(s.runs)
  const live = s.live
  const { rail: state, status } = displayOf(s)
  const waitingOn =
    state === 'need' && destinations.canOpenApprovals !== false && run
      ? runAwaitedApproval(run)
      : undefined
  const { to, search }: Pick<RailRow, 'to' | 'search'> = waitingOn
    ? approvalDestination(waitingOn)
    : {
        to: destinations.sessionTo ?? '/sessions',
        search: { [SESSION_PARAM]: addressOf(s) },
      }
  // Tool and folder (Warp concept) for a launched session; engine and agent otherwise.
  const named = sessionListName(s, '', names)
  const identity = identityOf(s, run)
  const folder = run ? sessionFolder(s, names) : null
  const meta = (
    run
      ? [toolName(run.provider_driver || 'claude'), folder]
      : [live?.engine, live?.agent_ref ?? live?.model_ref]
  )
    .filter((part): part is string => !!part)
    .join(' · ')
  const started = run?.started_at ?? run?.created_at ?? live?.first_event_at
  const last = run?.last_activity_at ?? live?.last_event_at ?? run?.created_at
  return {
    key: s.key,
    kind: 'session',
    state,
    status,
    title: distinctTitle(named.text || null, s, shared),
    reference: sessionReference(s),
    // A title that IS the tool and folder already says what the caption would.
    meta: named.from === 'place' ? null : meta || null,
    driver: run ? run.provider_driver || 'claude' : identity.driver,
    model: identity.model,
    folder: folder || null,
    ...(s.profileRef ? { profileRef: s.profileRef } : {}),
    ...(run?.workspace_ref ? { workspaceRef: run.workspace_ref } : {}),
    minutes: minutesSince(state === 'live' ? started : last, now),
    to,
    search,
    href: `${to}?${new URLSearchParams(search).toString()}`,
  }
}

function handoffRow(item: RailHandoff, now: number): RailRow {
  const search = { handoff: item.carrier.delivery_id }
  return {
    key: `handoff:${item.carrier.delivery_id}`,
    kind: 'handoff',
    state: 'need',
    status: 'needs-you',
    title: null,
    reference: item.work_item.id,
    meta: null,
    driver: null,
    model: null,
    from: item.handoff.from.ref,
    minutes: minutesSince(item.handoff.created_at, now),
    to: '/communications/handoffs',
    search,
    href: `/communications/handoffs?${new URLSearchParams(search).toString()}`,
  }
}

/** The groups, always all of them and always in this order, so the rail keeps its
 * shape while rows move between them: it draws Needs you always, at the top, and Working
 * and Earlier when they hold rows. Snoozed holds what the person snoozed, and
 * Archived the archived sessions: no count and no list shows them, and the
 * command menu still finds them there. */
/** The sessions a stop of every agent would end: each one that has not ended, idle and
 * waiting ones too, counted as Now counts its running sessions; `shown` narrows them. */
export function aliveSessions(
  sources: RailSources,
  shown: (s: UnifiedSession) => boolean = () => true,
): number {
  return mergeSessions([...sources.live], [...(sources.runs ?? [])]).filter(
    (s) => displayOf(s).rail !== 'ended' && shown(s),
  ).length
}

/** The sessions that work or wait for a person, snoozed, archived or marked done too: a
 * fold hides a row, never an agent that still runs, so these are what Stop all is for. */
export function activeSessions(sources: RailSources): number {
  return aliveSessions(sources, (s) => {
    const { rail } = displayOf(s)
    return rail === 'live' || rail === 'need'
  })
}

/** The sessions open as the list shows them: alive, and not folded away (archived or
 * snoozed, which the list keeps under its own folds). The one total the list, the
 * sidebar's "N more" and "N sessions open" count by, so an archive and its Undo move all. */
export function openSessions(sources: RailSources): number {
  return aliveSessions(sources, (s) => !isArchived(s) && !isSnoozed(s))
}

/** The groups the rail draws (snoozed and archived rows are listed nowhere). */
const DRAWN_GROUPS: readonly RailGroupId[] = ['needsYou', 'working', 'earlier']

/** The registered folders the drawn rows of `groups` work in, each once: the only folders
 * whose names a rail reads. A folder's name changes a row's words, never its group or its
 * place under the cap, so the rows are known before the names are. */
export function railFolderRefs(
  groups: readonly RailGroup[],
  drawn: readonly RailGroupId[] = DRAWN_GROUPS,
): string[] {
  return [
    ...new Set(
      groups
        .filter((g) => drawn.includes(g.id))
        .flatMap((g) => g.rows.flatMap((r) => r.workspaceRef ?? [])),
    ),
  ]
}

export function railGroups(
  sources: RailSources,
  now: number,
  destinations: RailDestinations = {},
): RailGroup[] {
  const needs: RailRow[] = sources.handoffs
    .filter(
      (h) => h.handoff.state === undefined || h.handoff.state === 'offered',
    )
    .map((h) => handoffRow(h, now))
  const working: RailRow[] = []
  const earlier: RailRow[] = []
  const snoozed: RailRow[] = []
  const archived: RailRow[] = []
  // The person's own marks, the rule the Sessions rail sorts by
  // (`groupSessions`): a snoozed session is out of the list until its moment, and one
  // marked done is filed under Earlier whatever it is doing.
  const sessions = mergeSessions([...sources.live], [...(sources.runs ?? [])])
  const names = sources.folderNames
  const shared = sharedNames(sessions, '', names)
  for (const s of sessions) {
    const row = sessionRow(s, now, shared, destinations, names)
    if (isArchived(s)) archived.push(row)
    else if (isSnoozed(s)) snoozed.push(row)
    else if (isMarkedDone(s)) earlier.push({ ...row, markedDone: true })
    // Before the cap: a row the caller drops must not take one of the eight places.
    else if (row.state === 'need') {
      if (destinations.keepNeeds?.(row, s) ?? true) needs.push(row)
    } else if (row.state === 'live') working.push(row)
    else earlier.push(row)
  }
  const cap = (rows: RailRow[]) => rows.slice(0, RAIL_ROWS_PER_GROUP)
  return [
    {
      id: 'needsYou',
      rows: cap(needs),
      total: needs.length,
      sessionTotal: needs.filter((row) => row.kind === 'session').length,
    },
    {
      id: 'working',
      rows: cap(working),
      total: working.length,
      sessionTotal: working.length,
    },
    {
      id: 'earlier',
      rows: cap(earlier),
      total: earlier.length,
      sessionTotal: earlier.length,
    },
    {
      id: 'snoozed',
      rows: cap(snoozed),
      total: snoozed.length,
      sessionTotal: snoozed.length,
    },
    {
      id: 'archived',
      rows: cap(archived),
      total: archived.length,
      sessionTotal: archived.length,
    },
  ]
}
