// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE LEDGER PLACE'S MODEL: how a token reads, which entry needs a person, how entries
// group by session and fall into the histogram's buckets, and the two reads the place
// shares (the names a row paints, the chain verdict). No markup here: the components
// beside it draw what this answers.
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { readableAction } from '@/components/layout/bell-events'
import { governanceApi, governanceKeys } from '@/features/governance/api'
import { localTimeZone } from '@/features/settings/preferences'
import {
  useMemberNames,
  useSessionNames,
  useWorkspaceNames,
} from '@/features/shared'
import { refTail } from '@/features/shared/entity-names'
import { auditApi } from '@/lib/api/endpoints'
import { queryKeys } from '@/lib/api/query'
import type { AuditEventDTO } from '@/lib/api/types'
import { useAuth } from '@/lib/auth/context'
import { eventLabel } from './event-label'
import type { QueryParams, Token } from './query'

/** A token as a person reads it: `person:Marc Vidal`, `since:7d`, or the bare words. */
export function tokenText(
  token: Pick<Token, 'key' | 'filter' | 'value'>,
  personName: (actor: string) => string | null,
): string {
  const value =
    token.filter === 'actor'
      ? (personName(token.value) ?? token.value)
      : token.value
  return token.key ? `${token.key}:${value}` : value
}

export const SESSION_KIND = 'sessions.run'
const SESSION_ACTOR = 'session:'
const CANONICAL_SID = 'osn_'
const APPROVAL_KIND = 'governance.approval'

/** The session an entry belongs to, as the entry names it: the row of the run it acts on, or
 *  the session that acted (a tool call is written `session:<osn_…>`). They are two references
 *  of one session (`useEntryNames().sameSession`). `undefined` for an entry of no session. */
export function sessionOf(e: AuditEventDTO): string | undefined {
  if (e.target_kind === SESSION_KIND && e.target_id) return e.target_id
  return e.actor.startsWith(SESSION_ACTOR)
    ? e.actor.slice(SESSION_ACTOR.length)
    : undefined
}

/** The filter that narrows the ledger to one session: its own tool calls (`osn_…` is the
 *  canonical session id the ledger writes as the actor), or the entries on its run. */
export function sessionFilter(session: string): QueryParams {
  return session.startsWith(CANONICAL_SID)
    ? { actor: SESSION_ACTOR + session }
    : { target_kind: SESSION_KIND, target_id: session }
}

/** The request entry that still waits for a person: the approval it opened is pending. */
export function needsPerson(
  e: AuditEventDTO,
  pending: ReadonlySet<string>,
): boolean {
  return (
    e.action === 'governance.approval.create' &&
    e.target_kind === APPROVAL_KIND &&
    !!e.target_id &&
    pending.has(e.target_id)
  )
}

/** The names a row paints: who acted and what it acted on, each from a directory the
 *  console already reads, or the ledger's own honest word for it. */
export function useEntryNames(entries: readonly AuditEventDTO[]) {
  const { t } = useTranslation('audit')
  const { activeTenant, can } = useAuth()
  const mayReadMembers = can('user:read')
  const mayReadPolicies = can('governance:policy:read')
  const members = useMemberNames()
  const workspaces = useWorkspaceNames()
  const sessions = useSessionNames()
  const policies = useQuery({
    queryKey: governanceKeys.policies(activeTenant),
    queryFn: () => governanceApi.listPolicies(),
    enabled:
      mayReadPolicies && entries.some((e) => e.target_kind === 'core.policy'),
    staleTime: 60_000,
  })
  const person = (actor: string) =>
    mayReadMembers ? members.nameOf(actor) : null
  // The end of the reference, as Sessions shows it: two sessions that start close together
  // share the start, which is a clock.
  const session = (ref: string) =>
    sessions.nameOf(ref) ?? t('ledger.session', { ref: refTail(ref) })
  const who = (e: AuditEventDTO) =>
    (e.actor.startsWith(SESSION_ACTOR)
      ? session(e.actor.slice(SESSION_ACTOR.length))
      : null) ??
    (e.actor_kind === 'user' ? person(e.actor) : null) ??
    (e.actor_kind === 'user'
      ? t('detail.actorMember')
      : t(`actorKind.${e.actor_kind}`, {
          defaultValue: readableAction(e.actor_kind || 'system'),
        }))
  const target = (e: AuditEventDTO): string | null => {
    if (!e.target_id && !e.target_kind) return null
    const named =
      e.target_kind === 'core.workspace'
        ? workspaces.nameOf(e.target_id)
        : e.target_kind === 'core.user'
          ? person(e.target_id ?? '')
          : e.target_kind === 'core.policy' && mayReadPolicies
            ? (policies.data?.items.find((p) => p.id === e.target_id)?.name ??
              null)
            : null
    return (
      named ??
      (e.target_kind === SESSION_KIND && e.target_id
        ? session(e.target_id)
        : t(`targets.${e.target_kind?.replaceAll('.', '_')}`, {
            defaultValue: readableAction(e.target_kind || t('detail.target')),
          }))
    )
  }
  return {
    person,
    resolvePerson: mayReadMembers ? members.idOf : () => null,
    session,
    /** One reference for all of a session's: its run, or the entry's own when no run in hand
     *  holds it. */
    sameSession: (ref: string) => sessions.sessionOf(ref) ?? ref,
    who,
    target,
    what: (e: AuditEventDTO) => eventLabel(e.action, t),
    sentence: (e: AuditEventDTO) =>
      t('ledger.sentence', { what: eventLabel(e.action, t), who: who(e) }),
  }
}
export type EntryNames = ReturnType<typeof useEntryNames>

interface Group {
  key: string
  heading: string
  /** The session the group is, for the heading's own filter: the reference its tool calls
   *  carry when it made any, else the one of the entries on its run. */
  session?: string
  entries: AuditEventDTO[]
}

/** The groups in the order the list paints them: what needs a person, then each session
 *  (and the entries of no session) by its newest entry. Entries keep their order. */
export function groupEntries(
  entries: readonly AuditEventDTO[],
  pending: ReadonlySet<string>,
  bySession: boolean,
  heading: (key: string, session: string | undefined) => string,
  sameSession: (session: string) => string,
): Group[] {
  const groups = new Map<string, Group>()
  const add = (key: string, e: AuditEventDTO, session?: string) => {
    const g = groups.get(key) ?? {
      key,
      heading: heading(key, session),
      session,
      entries: [],
    }
    if (session?.startsWith(CANONICAL_SID)) g.session = session
    g.entries.push(e)
    groups.set(key, g)
  }
  for (const e of entries) if (needsPerson(e, pending)) add('needs', e)
  for (const e of entries) {
    if (needsPerson(e, pending)) continue
    const session = sessionOf(e)
    if (!bySession) add('all', e)
    else if (session) add(`run:${sameSession(session)}`, e, session)
    else add('other', e)
  }
  return [...groups.values()]
}

const HOUR = 3_600_000
export const DAY = 24 * HOUR
const MAX_WEEKS = 200
type Unit = 'hour' | 'day' | 'week'

// The bars are the operator's hours, days and weeks, in the zone named here (the browser's,
// unless a caller names one), and never in whatever zone the process happens to run in.
// A wall clock is carried as the instant that UTC would show it at, so its fields are read
// with the UTC getters.
const WALL = new Map<string, Intl.DateTimeFormat>()

/** The wall clock `at` shows in `zone`, as a UTC instant. */
function wallClock(at: number, zone: string): number {
  let format = WALL.get(zone)
  if (!format) {
    format = new Intl.DateTimeFormat('en-US', {
      timeZone: zone,
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
      hourCycle: 'h23',
    })
    WALL.set(zone, format)
  }
  const part: Record<string, number> = {}
  for (const p of format.formatToParts(at)) part[p.type] = Number(p.value)
  const wall = new Date(0)
  wall.setUTCFullYear(part.year!, part.month! - 1, part.day!)
  wall.setUTCHours(
    part.hour!,
    part.minute!,
    part.second!,
    ((at % 1000) + 1000) % 1000,
  )
  return wall.getTime()
}

/** The instant whose wall clock in `zone` is `wall` (one of two on a repeated hour). */
function atWallClock(wall: number, zone: string): number {
  let at = wall - (wallClock(wall, zone) - wall)
  at = wall - (wallClock(at, zone) - at)
  return at
}

/** Midnight of the wall clock's day, or of its Monday for a week. */
function wallDayStart(wall: number, unit: 'day' | 'week'): number {
  const day = wall - (((wall % DAY) + DAY) % DAY)
  return unit === 'day'
    ? day
    : day - ((new Date(day).getUTCDay() + 6) % 7) * DAY
}

/** The start of the bucket that holds `at` in `zone`. An hour is one real hour: on the night
 *  a zone falls back, its repeated hour is two bars, never one of two hours. */
function bucketStart(at: Date, unit: Unit, zone: string): Date {
  const t = at.getTime()
  if (unit === 'hour')
    return new Date(t - (((wallClock(t, zone) % HOUR) + HOUR) % HOUR))
  return new Date(atWallClock(wallDayStart(wallClock(t, zone), unit), zone))
}

function nextBucket(start: Date, unit: Unit, zone: string): Date {
  if (unit === 'hour') return new Date(start.getTime() + HOUR)
  const day = wallDayStart(wallClock(start.getTime(), zone), unit)
  return new Date(atWallClock(day + (unit === 'day' ? 1 : 7) * DAY, zone))
}

export interface Bucket {
  start: Date
  end: Date
  count: number
}

/** The buckets of [from, to] in `zone`, oldest first, each with the loaded entries it holds. */
export function bucketsOf(
  entries: readonly AuditEventDTO[],
  from: Date,
  to: Date,
  zone: string = localTimeZone(),
): { unit: Unit; buckets: Bucket[] } {
  // Bars before the oldest entry loaded say nothing; over years they would be thousands.
  const oldest = Math.min(
    ...entries.map((e) => new Date(e.occurred_at).getTime()),
  )
  if (
    to.getTime() - from.getTime() > 120 * DAY &&
    Number.isFinite(oldest) &&
    oldest > from.getTime()
  )
    from = new Date(oldest)
  const span = to.getTime() - from.getTime()
  const unit: Unit =
    span <= 7 * DAY ? 'hour' : span <= 120 * DAY ? 'day' : 'week'
  // Still centuries wide (since:0001-01-01 before anything loads): the newest weeks only,
  // so a typed bound or a shared link never draws a hundred thousand buttons.
  if (unit === 'week' && span > MAX_WEEKS * 7 * DAY)
    from = new Date(to.getTime() - (MAX_WEEKS - 1) * 7 * DAY)
  const buckets: Bucket[] = []
  for (
    let s = bucketStart(from, unit, zone);
    s < to;
    s = nextBucket(s, unit, zone)
  )
    buckets.push({ start: s, end: nextBucket(s, unit, zone), count: 0 })
  for (const e of entries) {
    const at = new Date(e.occurred_at).getTime()
    const b = buckets.find(
      (x) => at >= x.start.getTime() && at < x.end.getTime(),
    )
    if (b) b.count += 1
  }
  return { unit, buckets }
}

/** The engine's chain verdict, read when a person asks for it and shared by every
 *  Verify chain button on the place. */
export function useVerifyChain() {
  const { activeTenant } = useAuth()
  return useQuery({
    queryKey: queryKeys.audit.verify(activeTenant),
    queryFn: () => auditApi.verify(),
    enabled: false,
  })
}
