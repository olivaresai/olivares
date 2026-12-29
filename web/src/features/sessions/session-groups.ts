// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// WHAT THE WORK RAIL IS SORTED BY — pure, so every rule below can be driven
// directly and none of them can drift into a component.
//
// The reference's rail groups chat threads by what the PERSON has to do with them.
// Ours groups sessions the same way, and that is the only thing taken: the thread model
// is not ours and the sections are recomputed from facts the engine sent, never from a
// label anybody typed.
//
// ⛔ EVERY MEMBERSHIP RULE IS A FIELD THE ENGINE SENDS. There is no heuristic here and
//    no clock arithmetic: `cc_state` is DERIVED BY THE BACKEND at read time
//    (`features/sessions/types.ts`: *"Never fabricate or infer it on the client"*), the
//    run states are the runtime's stored lifecycle, `unclaimed` is the connector's own
//    discrepancy signal and `provider_auth_state` is what the PROVIDER reported. A rail
//    that decided "this one needs you" from elapsed time would be inventing the one
//    thing the operator is reading it for.
//
// ⛔ AND "NEEDS YOU" IS NOT "SOMETHING IS WRONG". A failed run and a provider
//    asking to be logged in are both work FOR A PERSON; a session that went quiet
//    within tolerance is not. Collapsing the two would make the group the operator is
//    supposed to trust the one they learn to ignore.
import {
  primaryRun,
  restartFailedRun,
  runAwaitedApproval,
  type UnifiedSession,
  sessionWorkspace,
} from './provenance'
import { sessionDisplayState } from './session-display-state'

/**
 * The three sections a session falls into by what it is doing, in the order they are
 * rendered: what asks for the person (Needs you), what is working, what is idle.
 */
export const WORK_GROUPS = ['attention', 'active', 'settled'] as const
export type WorkGroupId = (typeof WORK_GROUPS)[number]

/** The rail's sections: the person's own pinned sessions first, then the three above, then
 * the sessions they snoozed and the archived ones, which the rail keeps folded until asked. */
/** The rail's sections: what ended today is apart from what ended before. */
export type RailGroupId =
  | 'pinned'
  | Exclude<WorkGroupId, 'settled'>
  | 'today'
  | 'settled'
  | 'snoozed'
  | 'archived'

/** One rendered section: its id and the rows in it, already ordered. */
export interface WorkGroup {
  id: RailGroupId
  sessions: UnifiedSession[]
}

/**
 * Which section a session belongs to. Checked in THIS order, because a session can be
 * both working and asking — and when it is, the operator needs to see the asking.
 */
export function groupOf(s: UnifiedSession): WorkGroupId {
  return sessionDisplayState(s).group
}

/** The groups of the Sessions table, in the order they are read. */
export const TABLE_GROUPS = [
  'attention',
  'active',
  'paused',
  'settled',
] as const
export type TableGroupId = (typeof TABLE_GROUPS)[number]

/**
 * The table's group of a session: the rail's Needs you and Working, then Paused (what a
 * provider limit or a scheduled resume holds, by the one status every list says), then the
 * rest as Earlier. The same engine facts decide it as the rail's sections; nothing is guessed.
 */
export function tableGroupOf(s: UnifiedSession): TableGroupId {
  const state = sessionDisplayState(s)
  if (state.group === 'attention' || state.group === 'active')
    return state.group
  return state.status === 'paused' ? 'paused' : 'settled'
}

/** The sessions in the table's group order. A stable sort: inside a group they keep the
 * incoming order, and the list given is not changed. */
export function byTableGroup<T extends UnifiedSession>(
  sessions: readonly T[],
): T[] {
  const rank = (s: T) => TABLE_GROUPS.indexOf(tableGroupOf(s))
  return sessions
    .map((s, index) => ({ s, index, rank: rank(s) }))
    .sort((a, b) => a.rank - b.rank || a.index - b.index)
    .map(({ s }) => s)
}

/**
 * Whether the person snoozed this session. The engine sends `snoozed_until` on a
 * run only while that person's snooze is still to end, so its presence IS the rule: no
 * clock here, and the session comes back on the read after its moment.
 */
export function isSnoozed(s: Pick<UnifiedSession, 'runs'>): boolean {
  return s.runs.some((run) => !!run.snoozed_until)
}

/**
 * Whether the session is archived. Unlike a snooze it is the session's own mark,
 * the same for everyone who reads it; the rail folds it away the same way.
 */
export function isArchived(s: Pick<UnifiedSession, 'runs'>): boolean {
  return s.runs.some((run) => !!run.archived_at)
}

/** Whether the session did something after the person last saw it. The engine
 * works it out per person, so it is a flag to read, not a time to compare here. */
export function isUnread(s: Pick<UnifiedSession, 'runs'>): boolean {
  return s.runs.some((run) => run.unread === true)
}

/** Whether the person marked this session done: it is filed under Settled. */
export function isMarkedDone(s: Pick<UnifiedSession, 'runs'>): boolean {
  return s.runs.some((run) => run.done === true)
}

/**
 * The page size of each half (observed rows, runs) that the Sessions view reads and
 * the dashboard's Active agents card joins, so the card counts over the rows the list
 * lists. A page with more behind it is flagged on both (`has_more`), never silently
 * cut at a size one of them chose alone.
 */
export const WORKING_SET_PAGE_LIMIT = 200

/**
 * How many sessions are Working. The ONE figure the Sessions header ("N working") and
 * the dashboard's Active agents card both print, so the card and the list cannot
 * disagree: it is the size of the Working section, and nothing else. A session the
 * person snoozed or marked done, or an archived one, is not in that
 * section, so it is not counted.
 */
export function workingCount(sessions: readonly UnifiedSession[]): number {
  return sessions.filter((s) => inSection(s, 'active')).length
}

/**
 * Whether a session is in this section of the list: the one rule the strip's counts and
 * the filter its links set both read, so a count and the rows it opens cannot disagree.
 */
export function inSection(s: UnifiedSession, group: WorkGroupId): boolean {
  return (
    !isArchived(s) && !isSnoozed(s) && !isMarkedDone(s) && groupOf(s) === group
  )
}

/** The run of this session that waits on an approval request, or undefined. */
export function awaitingRun(
  s: Pick<UnifiedSession, 'runs'>,
): UnifiedSession['runs'][number] | undefined {
  return s.runs.find((run) => !!runAwaitedApproval(run))
}

/**
 * NEEDS YOU, THE OLDEST REQUEST FIRST. A session does nothing more while it waits, so its last
 * activity is when it asked: a request that arrives goes behind the ones already there and
 * never takes the place of the one a person is reading. What needs a person for another reason
 * (a sign-in, a stop after repeated denials) follows, in the order the join gave.
 */
function requestsFirst(rows: readonly UnifiedSession[]): UnifiedSession[] {
  const asks = rows
    .filter((s) => !!awaitingRun(s))
    .sort((a, b) => a.lastActivityMs - b.lastActivityMs)
  return [...asks, ...gatherWorkspaces(rows.filter((s) => !awaitingRun(s)))]
}

/** When the session began, 0 when no half of it says: the run's start, else its creation
 * (a run not yet started), else the first event of what was observed. */
function startedMs(s: UnifiedSession): number {
  const run = primaryRun(s.runs)
  const at = Date.parse(
    run?.started_at ?? run?.created_at ?? s.live?.first_event_at ?? '',
  )
  return Number.isFinite(at) ? at : 0
}

/**
 * The rail, in reading order.
 *
 * PINNED FIRST, AND ABOVE EVERY SECTION. A person pins a session so it is always the
 * first thing in their list, whatever else is going on, so the pinned rows are
 * their own section at the top, in the order they were pinned (the set's own order, the
 * engine's `pinned_at`). A pin does not hide what a row needs: the row keeps its state
 * badge, and an unpinned session that asks for attention is still the first of the
 * sections below. The other three keep the order the join produced, most recent
 * activity first, and a session is in exactly one section.
 *
 * THE PERSON'S OWN MARKS come before every other rule, because they are what the
 * person said about the row. A snoozed session leaves every section, a pinned one too, for
 * the Snoozed section at the end, which the rail keeps folded: "not in my list until then".
 * A session marked done is filed under Settled whatever it is doing, unless it is pinned,
 * which still keeps it first. An archived session leaves every section before any
 * of that, for the Archived section after Snoozed, folded the same way.
 *
 * Sections with no rows are RETURNED, empty. The rail draws only the ones that have rows,
 * so nothing is drawn for "Pinned" until something is pinned.
 */
export function groupSessions(
  sessions: readonly UnifiedSession[],
  pinned: ReadonlySet<string> = new Set(),
  now: number = Date.now(),
): WorkGroup[] {
  // "Done today" is the person's day, in their own time zone.
  const midnight = new Date(now)
  midnight.setHours(0, 0, 0, 0)
  const today = (s: UnifiedSession) => s.lastActivityMs >= midnight.getTime()
  const pinOrder = new Map([...pinned].map((key, index) => [key, index]))
  const pinnedRows: UnifiedSession[] = []
  const snoozedRows: UnifiedSession[] = []
  const archivedRows: UnifiedSession[] = []
  const doneToday: UnifiedSession[] = []
  const byGroup = new Map<WorkGroupId, UnifiedSession[]>(
    WORK_GROUPS.map((id) => [id, []]),
  )
  for (const s of sessions) {
    const group = isMarkedDone(s) ? 'settled' : groupOf(s)
    if (isArchived(s)) archivedRows.push(s)
    else if (isSnoozed(s)) snoozedRows.push(s)
    else if (pinned.has(s.key)) pinnedRows.push(s)
    else if (group === 'settled' && today(s)) doneToday.push(s)
    else byGroup.get(group)?.push(s)
  }
  const rank = (s: UnifiedSession) => pinOrder.get(s.key) ?? 0
  // WORKING ROWS KEEP THE ORDER THEY STARTED IN, newest start first. The join sorts by
  // last activity, and a working session speaks all the time: by activity the rows would
  // swap under the pointer with every event. A stable sort: equal starts keep the join's.
  byGroup.get('active')?.sort((a, b) => startedMs(b) - startedMs(a))
  return [
    // A STABLE sort: two rows of one rank keep the incoming order.
    {
      id: 'pinned',
      sessions: gatherWorkspaces(pinnedRows.sort((a, b) => rank(a) - rank(b))),
    },
    {
      id: 'attention',
      sessions: requestsFirst(byGroup.get('attention') ?? []),
    },
    { id: 'active', sessions: gatherWorkspaces(byGroup.get('active') ?? []) },
    { id: 'today', sessions: gatherWorkspaces(doneToday) },
    { id: 'settled', sessions: gatherWorkspaces(byGroup.get('settled') ?? []) },
    { id: 'snoozed', sessions: gatherWorkspaces(snoozedRows) },
    { id: 'archived', sessions: gatherWorkspaces(archivedRows) },
  ]
}

/** THE SESSIONS OF ONE WORKSPACE SIT TOGETHER, where the first of them is (a stable
 * reorder): the rail draws them under one row, and the arrow keys walk what it draws. */
export function gatherWorkspaces(
  rows: readonly UnifiedSession[],
): UnifiedSession[] {
  const first = new Map<string, number>()
  rows.forEach((s, i) => {
    const ref = sessionWorkspace(s)
    if (ref && !first.has(ref)) first.set(ref, i)
  })
  return rows
    .map((s, i) => ({ s, i, at: first.get(sessionWorkspace(s) ?? '') ?? i }))
    .sort((a, b) => a.at - b.at || a.i - b.i)
    .map(({ s }) => s)
}

/** The sections of sessions that finished: Done today, and Earlier. Show finished draws
 * them or leaves them out. */
export function isFinishedGroup(id: RailGroupId): boolean {
  return id === 'today' || id === 'settled'
}

/**
 * Whether a session FINISHED: it is Done or Failed, or the person marked it done. The
 * finished sections also hold sessions that only sit at rest (an observed one that is Idle,
 * a Paused one, one that is Asleep), and those are not finished: Show finished neither hides nor counts them.
 * Nor is one that a restart ended and the server could not continue: the person did not end
 * it, and hidden it looks as if the restart had lost it. Marking it done files it.
 */
export function isFinishedSession(s: UnifiedSession): boolean {
  if (isMarkedDone(s)) return true
  const run = primaryRun(s.runs)
  if (run && restartFailedRun(run)) return false
  const { status, rail } = sessionDisplayState(s)
  // A live run that answered its turn says Done on its badge, but its process runs and it
  // waits for its person: it is at rest, not finished, so Show finished never hides it.
  if (rail === 'idle') return false
  return status === 'done' || status === 'failed'
}

/** How many sessions the finished sections hold that finished. */
export function finishedCount(groups: readonly WorkGroup[]): number {
  return groups
    .filter((g) => isFinishedGroup(g.id))
    .reduce((sum, g) => sum + g.sessions.filter(isFinishedSession).length, 0)
}

/**
 * The groups with the finished sessions taken out, as Show finished off leaves them. A
 * session `keep` names stays: the one the person has open has a row to stand on, whatever
 * state it is in.
 */
export function withoutFinished(
  groups: readonly WorkGroup[],
  keep?: (s: UnifiedSession) => boolean,
): WorkGroup[] {
  return groups.map((g) =>
    isFinishedGroup(g.id)
      ? {
          ...g,
          sessions: g.sessions.filter(
            (s) => !isFinishedSession(s) || keep?.(s) === true,
          ),
        }
      : g,
  )
}

/** Every row in rail order, which is what an arrow key walks. The snoozed and archived
 * rows are not in it unless the rail is showing them: a session out of the list is not
 * where the screen opens either. The Working rows are in it unless the caller says its
 * fold is shut (`withWorking` false): the rail shows them unless the person folded them,
 * and a session leaves the fold
 * when it finishes, fails or asks for an answer (its group changes) or is pinned. The
 * surface still opens on a working session, so its default asks with them in. */
export function railOrder(
  groups: readonly WorkGroup[],
  withSnoozed = false,
  withArchived = false,
  withWorking = true,
  withFinished = true,
  keep?: (s: UnifiedSession) => boolean,
): UnifiedSession[] {
  return (withFinished ? groups : withoutFinished(groups, keep))
    .filter(
      (g) =>
        (withSnoozed || g.id !== 'snoozed') &&
        (withArchived || g.id !== 'archived') &&
        (withWorking || g.id !== 'active'),
    )
    .flatMap((g) => g.sessions)
}
