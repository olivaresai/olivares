// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// one session is one session, whether you discovered it or launched it.
//
// The console used to model a session TWICE: an observed session under Visibility
// (`/sessions`, sessions:live:read) and an operated run under Management
// (`/agentops`, sessions:run:read, now a retired door that lands on `/sessions`), in
// different nav sections, with a detail card on only one of the two. That asked the operator to know, before looking, whether the
// session had been discovered or launched — which is the very thing they came to the
// screen to find out.
//
// This module is the JOIN and nothing else: pure functions over the two DTOs, so the
// rules below are testable without a DOM and cannot drift into a component.
//
// The join key is the provider's session id: a run's `claude_session_id` IS the
// `session_ref` of the live/timeline tables (modules/sessions/export.go:253 resolves a
// recording credential through that same identity, and runtime_bridge.go:80 captures
// it off the stream-json init frame).

import { toolName } from '@/lib/api/sessions/engine-tools'
import type { RunDTO, RunState, Transport } from '@/lib/api/sessions/types'
import {
  sessionNameLadder,
  type SessionNameSource,
} from '@/features/home/work-line'
import { refTail } from '@/features/shared/entity-names'
import {
  namedRunFolder,
  personalFolderOwner,
  runFolder,
  type FolderNames,
} from './folder'
import type { Attribution, LiveDTO } from './types'
import type { SessionTarget } from './session-target'

/** Where the session came from — a fact ABOUT THE SESSION, not a menu section.
 *  - `launched`   Olivares started this process; at least one run links to it.
 *  - `discovered` Olivares observes it and did not start it: no run links to it. */
export type Provenance = 'launched' | 'discovered'

/**
 * What OLIVARES can do with this session right now — the plane's reach, with no
 * reference to who is asking (that is `capabilities` below, and conflating the two is
 * how a console ends up saying "you can't" when it means "nobody can"):
 *  - `full`      a live process the plane owns AND whose I/O it bridges: it can be
 *                watched, driven and stopped.
 *  - `lifecycle` a process the plane owns but cannot see into (remote-control relays
 *                its I/O to Anthropic's cloud), or a stopped run it can resume: start
 *                and stop, nothing in between.
 *  - `observe`   no process the plane holds: it can be read and audited, not steered.
 */
export type ControlLevel = 'full' | 'lifecycle' | 'observe'

/** Why a capability is unavailable. The plane's limits (`no-run`, `no-observation`,
 * `transport`, `state`) and the caller's (`permission`) are deliberately different
 * answers: one says Olivares cannot, the other says YOU cannot. */
export type Unavailable =
  'no-run' | 'no-observation' | 'transport' | 'state' | 'permission'

export interface Capability {
  id: CapabilityId
  available: boolean
  /** Set only when `available` is false. */
  reason?: Unavailable
}

export type CapabilityId =
  | 'watch'
  | 'attach'
  | 'drive'
  | 'interrupt'
  | 'stop'
  | 'resume'
  | 'cleanup'
  | 'delete'

/** One session, however it reached us. */
export interface UnifiedSession {
  /** Stable row identity. `live:<live_ref>` for a profile-scoped live row (two
   * homes may announce one id, so the row's own id is the key); `sess:<ref>`
   * for a LEGACY row or a legacy run's session; else `run:<ref>` — so two runs on
   * ONE session are one row. */
  key: string
  /** The observed session reference, when the plane knows one. */
  sessionRef?: string
  /** The exact live row this session IS (absent for a run-only row whose managed
   * row has not been proven yet). */
  liveRef?: string
  /** Which channel the live row was folded from (absent without a row). */
  attribution?: Attribution
  /** The provider profile the row, or the run, is attributed to. */
  profileRef?: string
  /** Every run that drives this session, newest first. Length > 1 is a real state
   * (a resume, or a second launch against the same Claude session), so this is a
   * list rather than a winner picked by the console. */
  runs: RunDTO[]
  /** The observed snapshot, when it is loaded. ABSENT does NOT mean "no telemetry":
   * it can mean the session is not on the loaded page, or that the caller lacks
   * sessions:live:read. The card resolves it; the table says nothing about it. */
  live?: LiveDTO
  /** Legacy rows the plane wrote for THIS run on other channels, keyed by an id it
   * minted for the run (see `runEchoTargets`). Shown with the session, never as rows
   * of their own; they add activity, never control. */
  echoes?: LiveDTO[]
  provenance: Provenance
  control: ControlLevel
  /** Sort key: the most recent activity from either side, as epoch ms (0 = unknown). */
  lastActivityMs: number
}

/** The run states in which the plane holds a live process. `idle` is DERIVED from
 * activity recency by the engine — the process is not killed — so it is live. */
export const LIVE_RUN_STATES: readonly RunState[] = [
  'pending',
  'running',
  'idle',
]
/** The states from which a run can be brought back. */
const RESUMABLE_RUN_STATES: RunState[] = ['stopped', 'failed']

export function isLiveRun(run: RunDTO): boolean {
  return LIVE_RUN_STATES.includes(run.state)
}

/** A live run that is not waiting for its person: the Working half of `isLiveRun`. The
 * engine derives `idle` from the run's turns (it answered and awaits input), so an idle
 * run is alive and listed, but it is not working. */
export function isWorkingRun(run: RunDTO): boolean {
  return isLiveRun(run) && run.state !== 'idle'
}

/** A run is asking for a person: its provider needs a login, its launch waits for an
 * approval, a tool call of a live run waits on one (HU-R12), or it was interrupted after
 * repeated policy denials (`needs_person`). The one rule for every
 * list that says a session needs you: the sidebar and Sessions read it alike. */
export function runWantsAPerson(run: RunDTO): boolean {
  return (
    run.provider_auth_state === 'required' ||
    run.state === 'waiting_approval' ||
    !!runAwaitedApproval(run) ||
    (isLiveRun(run) && !!run.needs_person)
  )
}

/** The approval this run waits on now, or undefined: its launch approval while the
 * launch is held, or the one a tool call of the live run waits on (HU-R12). A run
 * keeps `approval_ref` after its launch is approved, so only a held launch reads it;
 * the engine names `pending_approval_ref` only while the run is running. */
export function runAwaitedApproval(run: RunDTO): string | undefined {
  if (run.state === 'waiting_approval') return run.approval_ref || undefined
  if (run.state === 'stopped') return run.resume_approval_ref || undefined
  return isLiveRun(run) ? run.pending_approval_ref || undefined : undefined
}

/** Whether `principal` is the signed-in person who launched this run and it waits on a
 * request of their own session: a live tool approval (`pending_approval_ref`), or the
 * start one of their sessions made in another folder (the `approval_ref` of a held
 * launch that is not `critical`). Matches the backend
 * member approval door (`modules/governance/governance.go` `HandleMember` and
 * `approval_read.go` `launcherRequest`), which admits a session's launcher to read
 * and decide their own session's requests without holding org-wide
 * `governance:approval:read`. Held `critical` launch approvals and resume
 * approvals (`resume_approval_ref`) are not such requests and stay gated on
 * `governance:approval:read`. */
export function runHasOwnPendingApproval(
  run: Pick<
    RunDTO,
    'state' | 'pending_approval_ref' | 'approval_ref' | 'critical' | 'acts_for'
  >,
  principal: { kind?: string; user_id?: string } | null | undefined,
): boolean {
  const asks =
    run.state === 'waiting_approval'
      ? !!run.approval_ref && run.critical === false
      : LIVE_RUN_STATES.includes(run.state) && !!run.pending_approval_ref
  return (
    asks &&
    principal?.kind === 'user' &&
    !!principal.user_id &&
    run.acts_for?.kind === 'user' &&
    run.acts_for.user_id === principal.user_id
  )
}

const ENGINE_STOPPED_REASON =
  'the engine stopped; resume the session to continue'
const STOP_UNREAD_REASON =
  'the server could not read the emergency stop and stopped the session; resume the session to continue'
const ENGINE_DIED_REASON = 'the engine died; resume the session to continue'
const APPROVAL_CUT_DETAIL =
  'a tool call was waiting for human approval: the request was cut and closed, not approved'

/** True while a stopped run carries a reason of the engine's own, so the engine continues it by itself. */
export function isEngineStoppedRun(run: RunDTO): boolean {
  if (run.state !== 'stopped') return false
  const reason = run.reason ?? ''
  return (
    reason === ENGINE_STOPPED_REASON ||
    reason === `${ENGINE_STOPPED_REASON}; ${APPROVAL_CUT_DETAIL}` ||
    reason.startsWith(STOP_UNREAD_REASON) ||
    reason.startsWith(ENGINE_DIED_REASON)
  )
}

/** The run is ASLEEP: the engine let its process go to free memory and kept the
 * conversation, so the next message wakes it. The engine still calls the run `stopped` and
 * says the difference in a field of its own. */
export function isAsleepRun(
  run: Pick<RunDTO, 'state'> & { hibernated?: unknown },
): boolean {
  return run.state === 'stopped' && run.hibernated === true
}

/** A sleeping run a message can wake: the engine holds its input channel. A relayed one
 * takes its messages in its own tool, so it is resumed instead. */
export function wakesWithAMessage(run: RunDTO): boolean {
  return isAsleepRun(run) && isBridged(run.transport)
}

/** The engine can ask again for the approval a restart closed: it says so itself, and
 * stops saying it once the session has been asked to go on. */
export function canAskApprovalAgain(run: RunDTO): boolean {
  return (
    (run as RunDTO & { restart_cut_approval?: boolean })
      .restart_cut_approval === true
  )
}

const RESTART_FAILED_DETAIL =
  'the server restarted and could not continue this session by itself'
const RESTART_UNCONTINUED_REASON =
  'the cut turn could not be continued after the engine restarted'

/** A run that a restart ended and that the engine could not carry on by itself: started
 * again it failed before anything was sent to it, or while it answered the engine's own
 * continuation of the cut turn, or that continuation could not be sent. */
export function restartFailedRun(run: RunDTO): boolean {
  const reason = run.reason ?? ''
  if (run.state === 'stopped')
    return reason.startsWith(RESTART_UNCONTINUED_REASON)
  return (
    run.state === 'failed' &&
    (reason.includes(RESTART_FAILED_DETAIL) ||
      (run.last_turn?.source === 'continuation' &&
        run.last_turn.state === 'failed'))
  )
}

/** A restart ended this run and it has not run since: a person has to resume it. A run that
 * sleeps is not one of them, whatever let its process go: the next message wakes it. */
export function restartEndedRun(run: RunDTO): boolean {
  return (
    !isAsleepRun(run) &&
    (isEngineStoppedRun(run) ||
      (run.state === 'stopped' && run.last_turn?.state === 'cut') ||
      restartFailedRun(run))
  )
}

/** A restart closed the approval request the run's cut turn waited on: true from the
 * engine's stop until the person's next turn after the resume. */
export function restartClosedApproval(run: RunDTO): boolean {
  if (canAskApprovalAgain(run)) return true
  if (!run.reason?.includes(APPROVAL_CUT_DETAIL)) return false
  return run.state === 'stopped'
    ? isEngineStoppedRun(run)
    : LIVE_RUN_STATES.includes(run.state) &&
        run.last_turn?.source === 'continuation'
}

/**
 * A stopped or failed run can be continued unless the host refused isolation.
 * `stream-json` resumes with
 * `claude --resume <claude_session_id>`; a run that never captured an id never got
 * going, and the engine starts it again with the same settings (startsAgain). The
 * backend is the source of truth and refuses regardless.
 */
export function isResumableRun(run: RunDTO): boolean {
  return RESUMABLE_RUN_STATES.includes(run.state) && !hostBoundaryBlocked(run)
}

const NETWORK_BOUNDARY_PREFIX =
  'the session was not started because its network boundary could not be set up:'

/** The engine's namespace refusal requires a host change before another launch. */
export function hostIsolationUnavailable(run: RunDTO): boolean {
  return (
    run.state === 'failed' &&
    !!run.reason?.startsWith(NETWORK_BOUNDARY_PREFIX) &&
    /unprivileged user(?: and network|\/network) namespaces and Landlock/.test(
      run.reason,
    )
  )
}

/** SELinux enforcing policy refused the session's isolation boundary on the host. */
export function hostSELinuxBoundaryRefused(run: RunDTO): boolean {
  return (
    run.state === 'failed' &&
    !!run.reason?.startsWith(NETWORK_BOUNDARY_PREFIX) &&
    /SELinux enforcing policy refused the session boundary/.test(run.reason)
  )
}

/** True when the host refused to construct the session's isolation boundary,
 * whether for namespaces/Landlock or for SELinux enforcing policy. */
export function hostBoundaryBlocked(run: RunDTO): boolean {
  return hostIsolationUnavailable(run) || hostSELinuxBoundaryRefused(run)
}

/** True when continuing this run starts a new conversation rather than resuming one. */
export function startsAgain(run: RunDTO): boolean {
  return run.transport === 'stream-json' && !run.claude_session_id
}

/**
 * Whether the engine can move this session to another account of its tool: only a
 * Claude Code session has a stored conversation it carries between homes
 * (session_move.go).
 */
export function canMoveSession(run: RunDTO): boolean {
  return run.provider_driver === 'claude'
}

/** The tools whose stored conversation the engine reads for a handoff (session_handoff.go). */
const HANDOFF_DRIVERS = ['claude', 'codex', 'gemini-cli', 'opencode']

/**
 * Whether the session can be handed off to another tool: its tool's conversation is one
 * the engine reads and the session has reported it. A running session is stopped by the
 * handoff itself, so it is offered the same as a stopped one.
 */
export function canHandoffSession(run: RunDTO): boolean {
  return (
    HANDOFF_DRIVERS.includes(run.provider_driver ?? '') &&
    !!run.claude_session_id
  )
}

/** A stopped, failed or cleaned run can be deleted; one not yet cleaned is cleaned first. */
export function isDeletableRun(run: RunDTO): boolean {
  return RESUMABLE_RUN_STATES.includes(run.state) || run.state === 'cleaned'
}

/** I/O is bridged only for stream-json. `remote-control` is LIFECYCLE-ONLY: Olivares
 * manages the process but its I/O goes to Anthropic's cloud, so it cannot show it
 * (features/agentops/types.ts:24). */
export function isBridged(transport: Transport): boolean {
  return transport === 'stream-json'
}

/** The plane's reach over ONE run. */
function controlOfRun(run: RunDTO): ControlLevel {
  if (isLiveRun(run)) return isBridged(run.transport) ? 'full' : 'lifecycle'
  return isResumableRun(run) ? 'lifecycle' : 'observe'
}

const CONTROL_RANK: Record<ControlLevel, number> = {
  observe: 0,
  lifecycle: 1,
  full: 2,
}

/** The plane's reach over a session: the STRONGEST of its runs, because a session
 * driven by one bridged run and one relayed run really is fully controllable. */
export function controlLevel(runs: RunDTO[]): ControlLevel {
  let best: ControlLevel = 'observe'
  for (const run of runs) {
    const c = controlOfRun(run)
    if (CONTROL_RANK[c] > CONTROL_RANK[best]) best = c
  }
  return best
}

/**
 * The run the card acts on by default: the one that CARRIES the session's control
 * level, so the level, the label and the offered actions are all about the same run.
 *
 * Picking the first live run instead was a real inconsistency (found by the
 * contrast): a session driven by a live relayed run AND a live bridged one reported
 * "Full control" — the bridged run's reach — while the capability list described the
 * relayed one and denied the I/O the level had just promised.
 *
 * The card still lists every run and lets the operator act on any of them; this is
 * only which one it opens on.
 */
export function primaryRun(runs: RunDTO[]): RunDTO | undefined {
  let best: RunDTO | undefined
  let bestRank = -1
  for (const run of runs) {
    const rank = CONTROL_RANK[controlOfRun(run)]
    if (rank > bestRank) {
      best = run
      bestRank = rank
    }
  }
  return best
}

/** The permissions a capability needs, mirrored from the routes that enforce them
 * (modules/sessions/runtime_api.go:39-49). */
export interface Grants {
  liveRead: boolean
  runRead: boolean
  runWrite: boolean
  runAdmin: boolean
  /** sessions:stop:write, the stop route's own permission: a person who stops sessions
   * without driving them (the helpdesk) is offered Stop. Left out, Stop follows runWrite. */
  stop?: boolean
}

/**
 * What the PRINCIPAL can do with this session, and when they cannot, whether that is
 * the plane's limit or their own. The order of the checks is the honest order: a
 * capability the plane does not have at all is never reported as a permission
 * problem, because telling an operator to ask for a permission that would change
 * nothing is worse than telling them no.
 */
export function capabilities(
  s: Pick<UnifiedSession, 'runs' | 'sessionRef'>,
  grants: Grants,
): Capability[] {
  const run = primaryRun(s.runs)
  const out: Capability[] = []
  const cap = (id: CapabilityId, ok: boolean, reason?: Unavailable) =>
    out.push(ok ? { id, available: true } : { id, available: false, reason })

  // watch — the observed half. Available when a session reference exists to read.
  cap(
    'watch',
    !!s.sessionRef && grants.liveRead,
    !s.sessionRef ? 'no-observation' : 'permission',
  )

  if (!run) {
    for (const id of [
      'attach',
      'drive',
      'interrupt',
      'stop',
      'resume',
      'cleanup',
      'delete',
    ] as const) {
      cap(id, false, 'no-run')
    }
    return out
  }

  const live = isLiveRun(run)
  const bridged = isBridged(run.transport)

  cap(
    'attach',
    live && bridged && grants.runRead,
    !live ? 'state' : !bridged ? 'transport' : 'permission',
  )
  cap(
    'drive',
    live && bridged && grants.runWrite,
    !live ? 'state' : !bridged ? 'transport' : 'permission',
  )
  // Interrupt ends the turn in progress and keeps the session: a running bridged run.
  const running = run.state === 'running'
  cap(
    'interrupt',
    running && bridged && grants.runWrite,
    !running ? 'state' : !bridged ? 'transport' : 'permission',
  )
  cap(
    'stop',
    live && (grants.stop ?? grants.runWrite),
    !live ? 'state' : 'permission',
  )
  cap(
    'resume',
    isResumableRun(run) && grants.runWrite,
    !isResumableRun(run) ? 'state' : 'permission',
  )
  cap(
    'cleanup',
    RESUMABLE_RUN_STATES.includes(run.state) && grants.runAdmin,
    !RESUMABLE_RUN_STATES.includes(run.state) ? 'state' : 'permission',
  )
  cap(
    'delete',
    isDeletableRun(run) && grants.runAdmin,
    !isDeletableRun(run) ? 'state' : 'permission',
  )
  return out
}

function epoch(ts?: string): number {
  if (!ts) return 0
  const n = Date.parse(ts)
  return Number.isNaN(n) ? 0 : n
}

/** The most recent moment either side of a session was seen. */
function activityOf(
  live: LiveDTO | undefined,
  runs: RunDTO[],
  echoes: LiveDTO[] = [],
): number {
  let ms = epoch(live?.last_event_at)
  for (const e of echoes) ms = Math.max(ms, epoch(e.last_event_at))
  for (const r of runs) {
    ms = Math.max(
      ms,
      epoch(r.last_activity_at),
      epoch(r.started_at),
      epoch(r.created_at),
    )
  }
  return ms
}

/**
 * A run's `claude_session_id` is, by construction, a CLAUDE session id: the runtime
 * launches `claude` and reads the id off ITS init frame. An observed row is only the
 * same session if it is a Claude session too.
 *
 * This is not a hypothetical: provider ids are opaque strings and two engines can
 * issue the same one, which is exactly why the identity plane keys its aliases on
 * (provider, external_id) rather than on the id alone (modules/sessions/identity.go:18).
 * The Codex connector declares `engine: "codex"` on every edge it emits
 * (connectors/codex/session/observations.go:40); the Claude connector declares nothing,
 * so an unlabelled row is treated as a possible Claude session — a run is folded into
 * a row whose engine CONTRADICTS it, never into one that merely fails to confirm it.
 *
 * Found by the contrast (Codex sol max, 2026-08-10): the join used the bare id
 * and would have folded a Claude run onto a Codex session that happened to share it.
 */
export function runMatchesObserved(run: RunDTO, live: LiveDTO): boolean {
  // A PROFILED run is joined to its session by the row the plane PROVED — the
  // managed row whose id the run carries — and by nothing else. A legacy run never
  // joins a profile-scoped row: two homes may announce the very id it captured.
  if (run.provider_profile_ref || isScopedRow(live)) {
    // The managed row names the run that owns it (`live.run_ref`): the same proof, read
    // from the live side, before the run carries the row's id.
    return (
      live.attribution === 'managed' &&
      ((!!run.live_ref && run.live_ref === live.live_ref) ||
        (!!live.run_ref && live.run_ref === run.run_ref))
    )
  }
  if (!run.claude_session_id) return false
  if (run.claude_session_id !== live.session_ref) return false
  return !live.engine || live.engine === 'claude'
}

/** A row folded under a profile, a known source or the plane's bridge — anything
 * but the legacy channel. Its identity is its `live_ref`, never its external id. */
export function isScopedRow(live: LiveDTO): boolean {
  return !!live.attribution && live.attribution !== 'legacy'
}

/** The row key of a live row: the row's own id when scoped, the bare external id
 * (the legacy join key) otherwise. */
export function liveRowKey(live: LiveDTO): string {
  return isScopedRow(live)
    ? `live:${live.live_ref}`
    : `sess:${live.session_ref}`
}

/**
 * What the card should open on for a row: a scoped row by its `live_ref` (the only
 * unambiguous name it has), a legacy row by its bare id, and a run-only row by its
 * run — a profiled run then resolves its own managed row from the engine.
 */
export function sessionTarget(s: UnifiedSession): SessionTarget {
  if (s.liveRef && (s.live ? isScopedRow(s.live) : true)) {
    return { liveRef: s.liveRef }
  }
  const run = primaryRun(s.runs)
  if (s.sessionRef && !(run?.provider_profile_ref && !s.live)) {
    return { sessionRef: s.sessionRef }
  }
  return { runRef: run?.run_ref }
}

/**
 * The identifiers the plane MINTS for a run, mapped to that run: its run reference and
 * its managed row's canonical session id. On R1 05 one launch wrote two more live rows
 * keyed by exactly these — the PEP hook's tool edges under the run reference
 * (cmd/olivares/claudehookpep.go sets SessionID from the launch bearer's run) and the
 * turn's usage under the canonical id (cmd/olivares/sessioncostsink.go) — both on the
 * legacy channel, so the list showed one launch as three sessions (J5).
 *
 * Unlike a provider's session id, which two homes may both announce, these are unique by
 * construction, so a LEGACY row keyed by one is that run's session. A scoped row is never
 * matched here: its identity is its own `live_ref`.
 */
function runEchoTargets(live: LiveDTO[], runs: RunDTO[]): Map<string, string> {
  const targets = new Map<string, string>()
  for (const run of runs) targets.set(run.run_ref, run.run_ref)
  for (const l of live)
    for (const ref of echoRefsOf(l)) targets.set(ref, l.run_ref!)
  return targets
}

/**
 * The bare references a MANAGED row's echoes are keyed by: its run reference and its
 * canonical id (see `runEchoTargets`). A card that opens one session reads the legacy rows
 * under these, so it folds them as the list does (HU-R24: on 08b the managed row's own
 * timeline was empty and the evidence said "Last turns 0").
 */
export function echoRefsOf(l: LiveDTO): string[] {
  if (l.attribution !== 'managed' || !l.run_ref) return []
  return l.canonical_sid ? [l.run_ref, l.canonical_sid] : [l.run_ref]
}

/**
 * The JOIN: one row per session, from the observed page and the run page.
 *
 * A run whose `claude_session_id` is not among the observed rows still gets a row of
 * its own keyed by that id — it is a session the plane launched whose telemetry has
 * not arrived (or is not on this page). Merging it into nothing would hide a running
 * session; inventing an observed half for it would be worse.
 */
export function mergeSessions(
  live: LiveDTO[],
  runs: RunDTO[],
): UnifiedSession[] {
  const rows = new Map<string, UnifiedSession>()
  const echoTargets = runEchoTargets(live, runs)
  const echoesOf = new Map<string, LiveDTO[]>()

  for (const l of live) {
    const target = isScopedRow(l) ? undefined : echoTargets.get(l.session_ref)
    if (target) {
      echoesOf.set(target, [...(echoesOf.get(target) ?? []), l])
      continue
    }
    const key = liveRowKey(l)
    rows.set(key, {
      key,
      sessionRef: l.session_ref,
      liveRef: l.live_ref || undefined,
      attribution: l.attribution,
      profileRef: l.provider_profile_ref || undefined,
      runs: [],
      live: l,
      provenance: 'discovered',
      control: 'observe',
      lastActivityMs: 0,
    })
  }

  // A managed row names the run that owns it; until the run carries the row's id
  // (`run.live_ref`), that is the proved join, so one launch stays one row.
  const managedByRun = new Map<string, string>()
  for (const l of live) {
    if (l.attribution === 'managed' && l.run_ref)
      managedByRun.set(l.run_ref, liveRowKey(l))
  }

  for (const run of runs) {
    const sid = run.claude_session_id
    // A profiled run's only join is the managed row the plane proved for it
    // (`run.live_ref`, or the managed row that names the run). A legacy run joins the
    // LEGACY row of its bare id, as before.
    const profiled = !!run.provider_profile_ref
    const key = profiled
      ? run.live_ref
        ? `live:${run.live_ref}`
        : (managedByRun.get(run.run_ref) ?? `run:${run.run_ref}`)
      : sid
        ? `sess:${sid}`
        : `run:${run.run_ref}`
    const existing = rows.get(key)
    // An observed row that declares a DIFFERENT engine is not this run's session, so
    // the run keeps its own row rather than being folded onto a stranger.
    if (existing?.live && !runMatchesObserved(run, existing.live)) {
      const own = `run:${run.run_ref}`
      rows.set(own, {
        key: own,
        sessionRef: undefined,
        liveRef: profiled ? run.live_ref || undefined : undefined,
        profileRef: run.provider_profile_ref || undefined,
        runs: [run],
        provenance: 'launched',
        control: 'observe',
        lastActivityMs: 0,
      })
      continue
    }
    if (existing) {
      existing.runs.push(run)
      if (!existing.profileRef && run.provider_profile_ref)
        existing.profileRef = run.provider_profile_ref
      continue
    }
    rows.set(key, {
      key,
      // A profiled run's captured id is scoped to its profile: it is shown, but it
      // is not a key anything else may join on.
      sessionRef: sid || undefined,
      liveRef: profiled ? run.live_ref || undefined : undefined,
      profileRef: run.provider_profile_ref || undefined,
      runs: [run],
      provenance: 'launched',
      control: 'observe',
      lastActivityMs: 0,
    })
  }

  // Each echo joins the row that holds its run, or the run's managed row when the run is
  // not on this page; with neither, it stays a row of its own rather than vanish.
  for (const [runRef, echoes] of echoesOf) {
    const home =
      [...rows.values()].find((r) =>
        r.runs.some((x) => x.run_ref === runRef),
      ) ?? rows.get(managedByRun.get(runRef) ?? '')
    if (home) {
      home.echoes = [...(home.echoes ?? []), ...echoes]
      continue
    }
    for (const l of echoes) {
      const key = liveRowKey(l)
      rows.set(key, {
        key,
        sessionRef: l.session_ref,
        liveRef: l.live_ref || undefined,
        attribution: l.attribution,
        runs: [],
        live: l,
        provenance: 'discovered',
        control: 'observe',
        lastActivityMs: 0,
      })
    }
  }

  const out: UnifiedSession[] = []
  for (const row of rows.values()) {
    row.provenance = row.runs.length > 0 ? 'launched' : 'discovered'
    row.control = controlLevel(row.runs)
    row.lastActivityMs = activityOf(row.live, row.runs, row.echoes)
    out.push(row)
  }
  out.sort((a, b) => b.lastActivityMs - a.lastActivityMs)
  return out
}

/**
 * WHAT THE ROW IS CALLED, FOR A CALLER THAT MUST NOT PAINT "untitled" — the one ladder's
 * answer, or `null` when no rung of it was reachable.
 *
 * ⛔ ITS SECOND RUNG USED TO BE `s.sessionRef`, and a test pinned that as correct. So
 *    every caller painted `sess-found` for a session nobody had named — the console's
 *    one rule about identifiers ("the id is never the row name") with a green assertion
 *    on the other side of it. The reference is not lost by this: it is what
 *    `sessionSearchKey` searches, what `sessionReference` answers for a `title=`, and
 *    what the inspector's identifiers block prints in full.
 *
 * A caller that must paint SOMETHING asks `sessionNaming`, which supplies the word and
 * the distinguishing tail together. This is the wrapper, not a second ladder.
 */
export function sessionLabel(s: UnifiedSession): string | null {
  const { text, from } = sessionNameLadder(
    operatorName(s),
    s.live,
    '',
    runTitle(s),
  )
  return from === 'untitled' ? null : text
}

/**
 * WHAT A ROW IS CALLED, AND WHAT IT CAN STILL BE IDENTIFIED BY.
 *
 * ⛔ THE LADDER IS THE FRONT DOOR'S, CALLED AND NOT COPIED. `workLine` is what the home
 *    screen's recent rows read, and it degrades in a stated order — summary, then goal,
 *    then the action and the resource a connector reported — with every rung a fact the
 *    engine sent. An operator-given run name outranks all of them: that is what the
 *    person who launched the session typed. Two ladders for one sentence drift the first
 *    time a field is added, and then one screen says a session did something the other
 *    does not.
 *
 * ⛔ AND THE LAST RUNG IS NOT THE REFERENCE. `workLine`'s own rule — "the id is never the
 *    row name" — is why: a rail of six rows reading `sess-batch-1 … sess-batch-4` tells
 *    an operator nothing they can choose between. When there is no sentence the row says
 *    so, and carries `shortId` beside it: the distinguishing TAIL of the reference (never
 *    the `sess-` type prefix, and a uuid cut at its LAST group — the first one is the v7
 *    minting clock and is shared by every row launched in the same millisecond), which is
 *    enough to tell two rows apart and to match one against a log line. The WHOLE reference stays on
 *    `title=` and in the inspector's identifiers block, where an identifier is the thing
 *    being operated on.
 */
export function sessionReference(s: UnifiedSession): string {
  return s.sessionRef || s.liveRef || s.runs[0]?.run_ref || s.key
}

/**
 * The distinguishing TAIL of that reference — never the `sess-` type prefix, and a uuid
 * cut at its LAST group. Enough to tell two rows apart and to match one against a log
 * line; the whole value stays on `title=` and in the identifiers block.
 *
 * ⛔ IT USED TO CUT AT THE FIRST GROUP, AND THAT GROUP IS A CLOCK. These ids are uuid v7:
 *    the first 48 bits are the minting timestamp, so two sessions launched in the same
 *    millisecond printed the SAME "distinguishing" short id — measured on two distinct
 *    seeded sessions, `a = 01a0b6bb | b = 01a0b6bb` — on the rail, on the card and in the
 *    narrative heading, which are the three places a reader chooses between rows. The
 *    last group is the random one. `refTail` is the rule, written for exactly this and
 *    called rather than copied: it also drops the type prefix, so `shortSessionId`'s
 *    `sess-` cut is no longer a second step.
 */
export function sessionShortId(s: UnifiedSession): string {
  return refTail(sessionReference(s))
}

/** The name the operator typed at launch, or `null` — never anything derived. */
export function operatorName(s: UnifiedSession): string | null {
  return (
    primaryRun(s.runs)?.name?.trim() ||
    s.runs.find((r) => r.name?.trim())?.name?.trim() ||
    null
  )
}

/** The phrase the engine cut from the first message, or `null`: what a session with no
 * name is called, and never the name (`operatorName`) itself. */
export function runTitle(s: UnifiedSession): string | null {
  return (
    primaryRun(s.runs)?.title?.trim() ||
    s.runs.find((r) => r.title?.trim())?.title?.trim() ||
    null
  )
}

/**
 * WHERE A SESSION WORKS AND WITH WHAT: its tool and, when a run knows one, its folder
 * ("Claude Code · billing-api"); `null` when nothing declared a tool.
 *
 * Every part is a fact somebody sent: the run's driver, else the profile's driver or the
 * engine label the connector declared on the observed row, and the name of the folder the
 * run works in (never the one Olivares made for the run, which `runFolder` refuses), else
 * the project the observed session's own hooks reported. A session whose hooks said
 * nothing is named by its tool alone.
 */
export function sessionPlace(
  s: UnifiedSession,
  names?: FolderNames,
): string | null {
  return placeOf(sessionTool(s), sessionFolder(s, names))
}

/** "tool · folder", either part alone, or null when neither is known. */
function placeOf(tool: string | null, folder: string | null): string | null {
  return [tool, folder].filter(Boolean).join(' \u00b7 ') || null
}

/**
 * WHAT A PERSON READS FOR ONE RUN, where a screen holds a run and not a session: the name
 * its operator typed, else the phrase the engine cut from its first message, else its tool
 * and folder, else the distinguishing tail of its reference. Never the raw reference, never
 * empty: a console launch with no typed name has no `name`, and every reader that fell
 * back to `run_ref` painted an identifier where a name had been.
 *
 * A session's heading does not call this: its rungs read every run of the session, the
 * observed row's tool and project, and the tail of the provider's session id, which one
 * run does not carry.
 */
export function runLabel(run: RunDTO): string {
  return runName(run) ?? refTail(run.run_ref)
}

/** `runLabel` without its last rung: the typed name, else the title, else its tool and
 * folder, else `null`, for a reader that paints its own word and reference beside it. */
export function runName(run: RunDTO): string | null {
  return (
    run.name?.trim() ||
    run.title?.trim() ||
    placeOf(
      run.provider_driver ? toolName(run.provider_driver) : null,
      // The account id a personal folder is named by is no name.
      personalFolderOwner(run) ? null : runFolder(run),
    )
  )
}

export type { FolderNames } from './folder'

/** The folder a session works in, by its name, or null when nothing named one. A folder
 * registered on the server is called by the name it was registered under when the caller
 * holds the names: a person's own folder lives in a directory named by their account's id
 * («My files» is its name), and that id tells a person nothing. Otherwise the directory's
 * last name; a launched run's own folder is named by its id and means nothing to a person
 * (`runFolder` refuses it), and its hooks report that same folder as the project. */
export function sessionFolder(
  s: UnifiedSession,
  names?: FolderNames,
): string | null {
  const run = primaryRun(s.runs)
  const reported = s.live?.project
  return (
    namedRunFolder(run, names) ??
    (reported && reported !== run?.run_ref ? reported : null)
  )
}

/** The registered workspace a session runs in, by its ref; `null` for a session with no run. */
export function sessionWorkspace(s: UnifiedSession): string | null {
  return primaryRun(s.runs)?.workspace_ref || null
}

/** The branch of the git worktree a session runs in; `null` when it runs in the workspace
 * itself. In Olivares a worktree holds one session: each worktree launch makes its own. */
export function sessionWorktree(s: UnifiedSession): string | null {
  return primaryRun(s.runs)?.worktree_branch || null
}

/** The tool a session runs, by its product name; `null` when nothing declared one. */
export function sessionTool(s: UnifiedSession): string | null {
  const driver = sessionDriver(s)
  return driver ? toolName(driver) : null
}

/** The driver key of the tool a session runs on, as sessionTool reads it. */
export function sessionDriver(s: UnifiedSession): string | null {
  return (
    primaryRun(s.runs)?.provider_driver ||
    s.live?.provider ||
    s.live?.engine ||
    null
  )
}

/**
 * WHAT A LIST CALLS A SESSION: the ladder's answer, with one policy on its last two rungs.
 *
 * ⛔ THE ACTION IS NEVER THE NAME. A 50-session capture titled every observed row by its
 *    only tool event ("Read · src/ma…", "Write · READM…"): the file of the last event cut
 *    by the row's own ellipsis, and the same shape fifty times. Where the ladder would
 *    stop at the action or at nothing, the session is named by `sessionPlace` — its tool
 *    and its folder — and the word the caller supplies is left for a session with
 *    neither. The action stays on the row's hover and in the detail.
 *
 * It is a POLICY on the rung that answered, read from `from`, not a second walk of the
 * ladder; the rail, the table, the sidebar and the filter all ask it.
 */
export function sessionListName(
  s: UnifiedSession,
  untitled: string,
  names?: FolderNames,
): { text: string; from: SessionNameSource | 'place' } {
  const named = sessionNameLadder(
    operatorName(s),
    s.live,
    untitled,
    runTitle(s),
  )
  if (named.from !== 'action' && named.from !== 'untitled') return named
  const place = sessionPlace(s, names)
  return place
    ? { text: place, from: 'place' }
    : { text: untitled, from: 'untitled' }
}

/**
 * WHAT A ONE-LINE ROW PAINTS: the list's word, the distinguishing tail when the word is
 * the caller's "untitled" or another row's name, and the whole reference for a `title=`.
 *
 * The ladder itself is `sessionNameLadder`'s and is CALLED, not repeated: this function
 * only decides what a row with no name of its own carries beside the word.
 */
export function sessionNaming(
  s: UnifiedSession,
  untitled: string,
  shared?: ReadonlySet<string>,
  names?: FolderNames,
): { name: string; shortId: string | null; reference: string } {
  const { text, from } = sessionListName(s, untitled, names)
  return {
    name: text,
    // The tail tells apart an untitled row, and any row whose name another row of the
    // same list also carries (acceptance: two long first messages cut to the same words;
    //: fifty observed sessions of one tool).
    shortId:
      from === 'untitled' || shared?.has(text) ? sessionShortId(s) : null,
    reference: sessionReference(s),
  }
}

/** The names that two or more sessions of one list would share. */
export function sharedNames(
  sessions: readonly UnifiedSession[],
  untitled: string,
  names?: FolderNames,
): ReadonlySet<string> {
  const seen = new Set<string>()
  const shared = new Set<string>()
  for (const s of sessions) {
    const { text } = sessionListName(s, untitled, names)
    if (seen.has(text)) shared.add(text)
    seen.add(text)
  }
  return shared
}

/**
 * What a TABLE CELL paints: a name, never a raw session reference. The reference stays
 * on `title=` and in the inspector's identifiers block.
 *
 * It is the list's name, so a table row, a rail row and the sidebar call one session the
 * same thing; the current action has a column of its own three centimetres to the right
 * and is not the name anywhere (`sessionListName`).
 */
export function sessionTitle(s: UnifiedSession, untitled: string): string {
  return sessionListName(s, untitled).text
}

/** Everything a row can be searched by: its label, its session reference and every
 * run reference. The label alone would make a session UNFINDABLE by the very id the
 * rest of the plane (the ledger, the API, a deep link) calls it — the observed screen
 * used to show that ref as the row title, so searching it has to keep working. */
export function sessionSearchKey(s: UnifiedSession): string {
  return [
    sessionLabel(s) ?? '',
    s.sessionRef ?? '',
    s.liveRef ?? '',
    s.profileRef ?? '',
    // What the row paints, so a visible title is searchable by its own text.
    sessionListName(s, '').text,
    ...s.runs.map((r) => r.run_ref),
    ...s.runs.map((r) => r.name ?? ''),
    ...(s.echoes ?? []).map((e) => e.live_ref),
  ]
    .filter(Boolean)
    .join(' ')
}
