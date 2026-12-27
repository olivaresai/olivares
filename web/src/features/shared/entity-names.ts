// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE NAME BEHIND A REFERENCE — one lookup, used by every screen that has to paint
// somebody else's identifier.
//
// ⛔ WHY IT IS ONE MODULE AND NOT A LOOKUP PER ROUTE. A browser census of the seeded
//    estate found nine routes painting a raw identifier where a name belongs, and they
//    are the SAME three questions asked by seven different screens: who is this user,
//    which workspace is this, what was this session doing. Answering them seven times
//    is seven caches, seven permission gates and seven ways to be wrong about a 403.
//
// ⛔ EVERY ANSWER IS A FACT THE ENGINE SENT. Nothing here composes a name. When the
//    directory read is not permitted, or the reference is not in the page the engine
//    returned, the answer is `null` and the caller paints its own honest fallback with
//    the reference beside it — never an invented label, never a silent blank.
//
// ⛔ AND THE READS ARE THE ONES THE CONSOLE ALREADY MAKES. The workspace list is the
//    switcher's own read under the switcher's own key, the member roster is the
//    people tab's, the live-sessions page is the front door's and the run page is the
//    Sessions list's: on a screen that already made them this costs no request at all,
//    and on one that did not it costs a single cached one.
import { useQuery } from '@tanstack/react-query'
import { useMemo } from 'react'
import { consoleApi, consoleKeys } from '@/features/console/api'
import { sessionNameLadder } from '@/features/home/work-line'
import { sessionsApi, sessionsKeys } from '@/features/sessions/api'
import type { LiveDTO } from '@/features/sessions/types'
import { agentOpsApi, agentOpsKeys } from '@/lib/api/sessions/api'
import { useAuthBoundary } from '@/lib/api/sessions/auth-boundary'
import type { RunDTO } from '@/lib/api/sessions/types'
import { useAuth } from '@/lib/auth/context'

/** The ceiling the generic repository accepts (`maxLimit`, sqlstore/generic.go:29). */
const DIRECTORY_PAGE = 1000
/** The live page the sessions plane serves: most-recent-first, one page. */
export const SESSION_PAGE = 200

/**
 * THE TITLE OF A SESSION, or `null` when the engine sent nothing to make one from.
 *
 * ⛔ THE LADDER IS `sessionNameLadder`'s, CALLED AND NOT COPIED, and this function used
 *    to walk its own — which is how one session came to have four names. The last rung
 *    is mapped to `null` because the word for an untitled session belongs to the screen
 *    that paints it: an audit row and a rail row do not say it the same way.
 *
 * `run` is the session's run when one is in hand: it carries the name a person gave and
 * the one cut from the first message, which the live row does not.
 */
export function sessionTitle(
  live: LiveDTO | null | undefined,
  run?: Pick<RunDTO, 'name' | 'title'>,
): string | null {
  const { text, from } = sessionNameLadder(run?.name, live, '', run?.title)
  return from === 'untitled' ? null : text
}

/** `user:01a0…` and `01a0…` are the same principal; the ledger writes the first. */
export function bareId(reference: string): string {
  const colon = reference.indexOf(':')
  return colon === -1 ? reference : reference.slice(colon + 1)
}

/**
 * THE SHORT FORM OF A REFERENCE, for the muted caption beside a fallback name.
 *
 * A uuid is cut at its first group — eight hex digits is enough to recognise a row and
 * to match it against a log line, and the whole value stays on `title` and in the
 * detail surface, where an identifier is the thing being operated on. A reference that
 * is already short and readable (`sess-coder-7a3f`) is left exactly as it is: cutting
 * it would destroy the only thing a reader could have searched for.
 */
export function shortRef(reference: string): string {
  const id = bareId(reference)
  const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
  return uuid.test(id) ? id.slice(0, 8) : id
}

/**
 * THE DISTINGUISHING TAIL OF A REFERENCE — what a chip under a LABEL paints, when the
 * label already states what kind of thing the reference names.
 *
 * ⛔ IT IS THE TAIL AND NOT THE HEAD, and that is measured rather than chosen. These ids
 *    are uuid v7: the first 48 bits are the MINTING TIMESTAMP, so every row of an
 *    inspector opened on one session shares them. Cut at the first group, the seeded
 *    estate's tenant, workspace, environment, profile, live and run references all read
 *    `01a0b6bb` — six rows, one string, nothing told apart. The last group is the random
 *    one; it is what distinguishes two rows and what matches a line in a log.
 *
 * ⛔ AND THE TYPE PREFIX GOES, BECAUSE THE LABEL BESIDE IT ALREADY SAYS IT. `xenv_` under
 *    a row labelled ENVIRONMENT is the word twice. This is the rule `shortSessionId`
 *    already applies on the front door — "the distinguishing tail of a session id, never
 *    the `sess-` type prefix" — generalised to the references that carry one.
 *
 * ⛔ NOTHING IS LOST: the WHOLE value stays on `title=`, in the chip's accessible name,
 *    and on the clipboard, which is what the chip exists for. A reference that is
 *    readable once its prefix is off (`anthropic-team`, `coder-7a3f`) is painted whole —
 *    cutting that would destroy the only part a reader could have searched for.
 */
export function refTail(reference: string): string {
  const id = bareId(reference)
  const typed = id.replace(/^(ppf|osn|xenv|wsp|run|sess)[_-]/i, '')
  const uuid =
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-([0-9a-f]{12})$/i.exec(
      typed,
    )
  return uuid ? `…${uuid[1]}` : typed
}

/** What every lookup here answers: a name, or `null` when it cannot be known. */
export interface NameLookup {
  /** The display name for a reference, or `null` — never a composed one. */
  nameOf: (reference: string | undefined | null) => string | null
  /** The read answered. `false` means "not yet", or "not permitted" — the caller
   *  paints the same fallback either way, and says nothing it cannot support. */
  ready: boolean
}

/**
 * USERS. The roster the people tab reads, gated on the same `user:read` it asks for.
 * The audit ledger and the recording sessions both name a principal as `user:<uuid>`,
 * so both forms resolve.
 */
export function useMemberNames(): NameLookup & {
  /** Every `user:<id>` a typed name answers to: the whole name, the first name, the
   *  email or its local part. Empty when nobody does; more than one is never a guess.
   *  `null` when the roster cannot say: not read (yet), or more pages than the one read
   *  and fewer than two matches on it. */
  idOf: (name: string) => string[] | null
} {
  const { activeTenant, can } = useAuth()
  const permitted = can('user:read')
  const { data, isSuccess } = useQuery({
    queryKey: consoleKeys.members(activeTenant),
    queryFn: () => consoleApi.listMembers(),
    enabled: permitted && !!activeTenant,
    staleTime: 60_000,
  })
  // ⛔ THE LOOKUP KEEPS ITS IDENTITY WHILE THE ANSWER DOES. A caller puts this object
  //    in the dependency list of the `useMemo` that builds its table columns, so a new
  //    object on every render rebuilds the columns on every render. It cost a real
  //    regression the first time it was written without this: the inventory table's
  //    tenant-lifetime test stopped settling.
  return useMemo(() => {
    const byId = new Map<string, string>()
    // The whole name, the email, its local part and the first name each answer every
    // person who has that key in any of them.
    const keys = new Map<string, Set<string>>()
    const claim = (key: string, id: string) =>
      keys.set(key, (keys.get(key) ?? new Set()).add(id))
    for (const m of data?.items ?? []) {
      const name = m.display_name?.trim() || m.email?.trim()
      if (!m.user_id || !name) continue
      byId.set(m.user_id, name)
      const email = m.email?.trim().toLowerCase()
      const whole = name.toLowerCase()
      for (const key of [
        whole,
        whole.split(/\s+/)[0],
        email,
        email?.split('@')[0],
      ])
        if (key) claim(key, m.user_id)
    }
    return {
      ready: isSuccess,
      nameOf: (reference: string | undefined | null) =>
        reference ? (byId.get(bareId(reference)) ?? null) : null,
      idOf: (typed: string) => {
        if (!isSuccess) return null
        const ids = [...(keys.get(typed.trim().toLowerCase()) ?? [])]
        // One match or none on the first page may not be the whole answer; two already
        // are several.
        if (data?.has_more && ids.length < 2) return null
        return ids.map((id) => `user:${id}`)
      },
    }
  }, [data, isSuccess])
}

/** WORKSPACES. The switcher's own read, under the switcher's own key, so a screen that
 *  carries the switcher pays for this twice over exactly zero times. Both the id and
 *  the slug resolve: a scope reference carries either. */
export function useWorkspaceNames(): NameLookup {
  const { activeTenant } = useAuth()
  const { data, isSuccess } = useQuery({
    queryKey: consoleKeys.workspaces(activeTenant, { limit: DIRECTORY_PAGE }),
    queryFn: () => consoleApi.listWorkspaces({ limit: DIRECTORY_PAGE }),
    enabled: !!activeTenant,
    staleTime: 60_000,
  })
  return useMemo(() => {
    const byKey = new Map<string, string>()
    for (const w of data?.items ?? []) {
      if (w.name) {
        if (w.id) byKey.set(w.id, w.name)
        if (w.slug) byKey.set(w.slug, w.name)
      }
    }
    return {
      ready: isSuccess,
      nameOf: (reference: string | undefined | null) =>
        reference ? (byKey.get(reference) ?? null) : null,
    }
  }, [data, isSuccess])
}

/**
 * SESSIONS. The live page the front door already reads, gated on `sessions:live:read`, and
 * the run page the Sessions list reads, gated on `sessions:run:read`: the name a person
 * gave a session is its run's, and the live row does not carry it.
 *
 * One session has several references: its run, its live row, the id its tool calls are
 * written under (`osn_…`) and the row the ledger names. All of them answer the same name,
 * and `sessionOf` says which session a reference is of.
 *
 * ⛔ EACH IS ONE PAGE, AND THAT IS SAID RATHER THAN HIDDEN. Both answer with the
 *    most-recent page; a session older than it resolves to `null` and the caller paints
 *    its fallback. That is the same honest gap the front door's own tile carries.
 */
export function useSessionNames(): NameLookup & {
  /** The tool driving the session (`claude`, `codex`), or `null` when not known. */
  engineOf: (reference: string | undefined | null) => string | null
  /** One reference per session: any reference of a session answers its run, or `null`
   *  when no run in hand holds it. */
  sessionOf: (reference: string | undefined | null) => string | null
} {
  const { activeTenant, can } = useAuth()
  const boundary = useAuthBoundary()
  const readLive = can('sessions:live:read') && !!activeTenant
  const readRuns = can('sessions:run:read') && !!activeTenant
  const params = { limit: SESSION_PAGE }
  const live = useQuery({
    queryKey: sessionsKeys.live(activeTenant, params),
    queryFn: () => sessionsApi.live(params),
    enabled: readLive,
    staleTime: 30_000,
  })
  const runs = useQuery({
    queryKey: agentOpsKeys.runsScoped(activeTenant, boundary.epoch, params),
    queryFn: ({ signal }) =>
      agentOpsApi.listRuns(params, { tenant: activeTenant, signal }),
    enabled: readRuns,
    staleTime: 30_000,
  })
  return useMemo(() => {
    const names = new Map<string, string>()
    const engines = new Map<string, string>()
    const sessions = new Map<string, string>()
    const tell = (
      references: (string | undefined)[],
      session: string | undefined,
      name: string | null,
      engine: string | undefined,
    ) => {
      for (const ref of references) {
        if (!ref) continue
        if (session) sessions.set(ref, session)
        if (name) names.set(ref, name)
        if (engine) engines.set(ref, engine)
      }
    }
    const liveRows = live.data?.items ?? []
    const runRows = (runs.data?.items ?? []).map((run) => ({
      run,
      references: [
        run.run_ref,
        run.live_ref,
        run.canonical_sid,
        run.core_session_id,
        run.audit_target_id,
      ],
    }))
    const runOf = new Map<string | undefined, RunDTO>()
    for (const { run, references } of runRows)
      for (const ref of references) if (ref) runOf.set(ref, run)
    // A launch can leave more than one live row: the ones that name no run carry one of the
    // run's own references as theirs. The run's rows are told last, so its name stands.
    const liveOf = new Map<string | undefined, LiveDTO>()
    for (const s of liveRows) {
      const run = runOf.get(s.run_ref ?? s.session_ref)
      if (s.run_ref) liveOf.set(s.run_ref, s)
      tell(
        [s.session_ref, s.live_ref, s.canonical_sid],
        run?.run_ref ?? s.run_ref,
        sessionTitle(s, run),
        s.engine,
      )
    }
    for (const { run, references } of runRows)
      tell(
        references,
        run.run_ref,
        sessionTitle(liveOf.get(run.run_ref), run),
        run.provider_driver,
      )
    const read =
      (map: Map<string, string>) => (reference: string | undefined | null) =>
        reference ? (map.get(reference) ?? null) : null
    return {
      ready: live.isSuccess || runs.isSuccess,
      nameOf: read(names),
      engineOf: read(engines),
      sessionOf: read(sessions),
    }
  }, [live.data, live.isSuccess, runs.data, runs.isSuccess])
}
