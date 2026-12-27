// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { describe, expect, it } from 'vitest'
import type { RunDTO, RunState, Transport } from '@/lib/api/sessions/types'
import {
  capabilities,
  controlLevel,
  isResumableRun,
  startsAgain,
  mergeSessions,
  primaryRun,
  runAwaitedApproval,
  runHasOwnPendingApproval,
  runLabel,
  runMatchesObserved,
  runName,
  sessionLabel,
  sessionListName,
  sessionNaming,
  sessionShortId,
  sessionTitle,
  sessionSearchKey,
  sessionTarget,
  sharedNames,
  runWantsAPerson,
  type Grants,
} from './provenance'
import type { LiveDTO } from './types'

function live(ref: string, over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: ref,
    live_ref: `lr-${ref}`,
    attribution: 'legacy',
    cc_state: 'active',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 0,
    tool_call_count: 0,
    first_event_at: '2026-08-10T10:00:00Z',
    last_event_at: '2026-08-10T10:05:00Z',
    duration_seconds: 300,
    ...over,
  }
}

function run(ref: string, over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: ref,
    transport: 'stream-json' as Transport,
    permission_mode: 'default',
    isolation: 'native',
    state: 'running' as RunState,
    last_event_seq: 1,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    created_at: '2026-08-10T10:00:00Z',
    ...over,
  }
}

const ALL_GRANTS: Grants = {
  liveRead: true,
  runRead: true,
  runWrite: true,
  runAdmin: true,
}

describe('mergeSessions — one session is one row, discovered or launched', () => {
  it('marks a session with no run as DISCOVERED and one with a run as LAUNCHED', () => {
    const rows = mergeSessions(
      [live('sess-found'), live('sess-ours')],
      [run('run-1', { claude_session_id: 'sess-ours' })],
    )
    const found = rows.find((r) => r.sessionRef === 'sess-found')
    const ours = rows.find((r) => r.sessionRef === 'sess-ours')
    expect(found?.provenance).toBe('discovered')
    expect(found?.runs).toHaveLength(0)
    expect(ours?.provenance).toBe('launched')
    expect(ours?.runs.map((r) => r.run_ref)).toEqual(['run-1'])
  })

  it('folds TWO runs on one session into ONE row (a resume is not a second session)', () => {
    const rows = mergeSessions(
      [live('sess-ours')],
      [
        run('run-1', { claude_session_id: 'sess-ours' }),
        run('run-2', { claude_session_id: 'sess-ours' }),
      ],
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]!.runs.map((r) => r.run_ref)).toEqual(['run-1', 'run-2'])
  })

  it('keeps a launched session that has NO observation yet — as its own row', () => {
    // Its telemetry has not arrived (or is not on this page). Dropping it would hide
    // a running session; inventing an observed half for it would be worse.
    const rows = mergeSessions(
      [],
      [run('run-1', { claude_session_id: 'sess-new' })],
    )
    expect(rows).toHaveLength(1)
    expect(rows[0]!.sessionRef).toBe('sess-new')
    expect(rows[0]!.live).toBeUndefined()
    expect(rows[0]!.provenance).toBe('launched')
  })

  it('keeps a run that never announced a session id under its own key', () => {
    const rows = mergeSessions([live('sess-found')], [run('run-rc')])
    expect(rows).toHaveLength(2)
    const orphan = rows.find((r) => r.key === 'run:run-rc')
    expect(orphan?.sessionRef).toBeUndefined()
    expect(orphan?.provenance).toBe('launched')
  })

  it('does NOT fold a Claude run onto a session another ENGINE declared', () => {
    // Provider ids are opaque strings and two engines can issue the same one — which
    // is why the identity plane keys aliases on (provider, external_id). A run's
    // claude_session_id is by construction a CLAUDE id, so a row that declares
    // engine "codex" is a different session that happens to share a string.
    const rows = mergeSessions(
      [live('abc', { engine: 'codex' })],
      [run('run-1', { claude_session_id: 'abc' })],
    )
    expect(rows).toHaveLength(2)
    const observed = rows.find((r) => r.sessionRef === 'abc')
    expect(observed?.provenance).toBe('discovered')
    expect(observed?.runs).toHaveLength(0)
    const launched = rows.find((r) => r.key === 'run:run-1')
    expect(launched?.provenance).toBe('launched')
  })

  it('DOES fold onto a row that declares claude, or declares nothing', () => {
    // The Claude connector declares no engine label, so an unlabelled row is a
    // possible Claude session: a run is kept apart only by a CONTRADICTING engine,
    // never by one that merely fails to confirm.
    for (const engine of [undefined, 'claude']) {
      const rows = mergeSessions(
        [live('abc', engine ? { engine } : {})],
        [run('run-1', { claude_session_id: 'abc' })],
      )
      expect(rows).toHaveLength(1)
      expect(rows[0]!.provenance).toBe('launched')
    }
  })

  it('does NOT attribute two id-less runs to the same session', () => {
    // Both have no claude_session_id. Keying them together would invent a link the
    // plane never made — the very failure the join exists to avoid.
    const rows = mergeSessions([], [run('run-a'), run('run-b')])
    expect(rows).toHaveLength(2)
  })

  it('sorts by the most recent activity from EITHER half', () => {
    const rows = mergeSessions(
      [
        live('sess-old', { last_event_at: '2026-08-10T09:00:00Z' }),
        live('sess-new', { last_event_at: '2026-08-10T12:00:00Z' }),
      ],
      [
        run('run-1', {
          claude_session_id: 'sess-old',
          last_activity_at: '2026-08-10T18:00:00Z',
        }),
      ],
    )
    // sess-old is stale on the observed side but its RUN was active an hour ago.
    expect(rows.map((r) => r.sessionRef)).toEqual(['sess-old', 'sess-new'])
  })
})

describe('controlLevel — what the PLANE can do, never what the caller can', () => {
  it('is observe with no run at all', () => {
    expect(controlLevel([])).toBe('observe')
  })

  it('is full for a live bridged run', () => {
    expect(controlLevel([run('r', { state: 'running' })])).toBe('full')
  })

  it('is lifecycle for a live run whose I/O is relayed away', () => {
    // remote-control: Olivares owns the process but cannot see into it.
    expect(
      controlLevel([
        run('r', { state: 'running', transport: 'remote-control' }),
      ]),
    ).toBe('lifecycle')
  })

  it('is lifecycle for a stopped run that can be resumed', () => {
    expect(
      controlLevel([
        run('r', { state: 'stopped', claude_session_id: 'sess-x' }),
      ]),
    ).toBe('lifecycle')
  })

  it('is lifecycle for a stopped stream-json run that never started: it starts again', () => {
    expect(controlLevel([run('r', { state: 'stopped' })])).toBe('lifecycle')
  })

  it('is observe for a cleaned run', () => {
    expect(controlLevel([run('r', { state: 'cleaned' })])).toBe('observe')
  })

  it('takes the STRONGEST reach across runs, not the first', () => {
    const runs = [
      run('r-dead', { state: 'cleaned' }),
      run('r-live', { state: 'running' }),
    ]
    expect(controlLevel(runs)).toBe('full')
    // …and the reverse order must give the same answer.
    expect(controlLevel([...runs].reverse())).toBe('full')
  })
})

describe('isResumableRun', () => {
  it.each([
    'the session was not started because its network boundary could not be set up: connection temporarily unavailable',
    'The tool mentioned unprivileged user and network namespaces and Landlock.',
  ])('keeps other failures retryable: %s', (reason) => {
    expect(isResumableRun(run('r', { state: 'failed', reason }))).toBe(true)
  })
  it.each([
    'the host or container must allow unprivileged user and network namespaces and Landlock: operation not permitted',
    'session network boundary could not be established ("Landlock setup failed"); enable unprivileged user/network namespaces and Landlock on the engine host',
  ])(
    'withholds retry for a host isolation refusal but keeps cleanup and deletion: %s',
    (detail) => {
      const refused = run('r', {
        state: 'failed',
        reason: `the session was not started because its network boundary could not be set up: ${detail}`,
      })
      expect(isResumableRun(refused)).toBe(false)
      const caps = capabilities({ runs: [refused] }, ALL_GRANTS)
      expect(caps.find((c) => c.id === 'resume')?.available).toBe(false)
      expect(caps.find((c) => c.id === 'cleanup')?.available).toBe(true)
      expect(caps.find((c) => c.id === 'delete')?.available).toBe(true)
    },
  )
  it('continues a stream-json run with or without a captured id', () => {
    expect(isResumableRun(run('r', { state: 'failed' }))).toBe(true)
    expect(startsAgain(run('r', { state: 'failed' }))).toBe(true)
    expect(
      isResumableRun(run('r', { state: 'stopped', claude_session_id: 'x' })),
    ).toBe(true)
    expect(
      startsAgain(run('r', { state: 'stopped', claude_session_id: 'x' })),
    ).toBe(false)
  })

  it('does not need one for remote-control', () => {
    expect(
      isResumableRun(
        run('r', { state: 'stopped', transport: 'remote-control' }),
      ),
    ).toBe(true)
  })

  it('is false for a running or cleaned run', () => {
    expect(isResumableRun(run('r', { state: 'running' }))).toBe(false)
    expect(isResumableRun(run('r', { state: 'cleaned' }))).toBe(false)
  })
})

describe('primaryRun — the run the card acts on', () => {
  it('prefers a LIVE run over a stopped one, whatever the order', () => {
    const dead = run('r-dead', { state: 'stopped' })
    const alive = run('r-live', { state: 'running' })
    expect(primaryRun([dead, alive])?.run_ref).toBe('r-live')
    expect(primaryRun([alive, dead])?.run_ref).toBe('r-live')
  })

  it('carries the control level the session reports, not merely the first live run', () => {
    // The contrast caught this: with a live RELAYED run and a live BRIDGED one the
    // session reports "full control" (the bridged run's reach) while the capability
    // list described the relayed one and denied the I/O the level had just promised.
    const relayed = run('r-relay', {
      state: 'running',
      transport: 'remote-control',
    })
    const bridged = run('r-bridged', { state: 'running' })
    for (const runs of [
      [relayed, bridged],
      [bridged, relayed],
    ]) {
      expect(controlLevel(runs)).toBe('full')
      expect(primaryRun(runs)?.run_ref).toBe('r-bridged')
      // …so the capability list agrees with the level by construction.
      const caps = capabilities(
        { runs: [primaryRun(runs)!], sessionRef: 'sess-x' },
        ALL_GRANTS,
      )
      expect(caps.find((c) => c.id === 'attach')!.available).toBe(true)
    }
  })

  it('falls back to a resumable run, then to the newest', () => {
    const cleaned = run('r-cleaned', { state: 'cleaned' })
    const resumable = run('r-stopped', {
      state: 'stopped',
      claude_session_id: 'x',
    })
    expect(primaryRun([cleaned, resumable])?.run_ref).toBe('r-stopped')
    expect(primaryRun([cleaned])?.run_ref).toBe('r-cleaned')
    expect(primaryRun([])).toBeUndefined()
  })
})

describe('capabilities — "you cannot" and "nobody can" are different answers', () => {
  const capOf = (caps: ReturnType<typeof capabilities>, id: string) =>
    caps.find((c) => c.id === id)!

  it('reports no-run (not permission) when the plane holds no process', () => {
    const caps = capabilities(
      { runs: [], sessionRef: 'sess-found' },
      ALL_GRANTS,
    )
    expect(capOf(caps, 'stop')).toEqual({
      id: 'stop',
      available: false,
      reason: 'no-run',
    })
    // Even with every permission: asking an operator to request a permission that
    // would change nothing is worse than telling them no.
    expect(capOf(caps, 'attach').reason).toBe('no-run')
    expect(capOf(caps, 'watch').available).toBe(true)
  })

  it('reports transport (not state) for a live relayed run', () => {
    const caps = capabilities(
      {
        runs: [run('r', { state: 'running', transport: 'remote-control' })],
        sessionRef: 'sess-x',
      },
      ALL_GRANTS,
    )
    expect(capOf(caps, 'attach').reason).toBe('transport')
    expect(capOf(caps, 'drive').reason).toBe('transport')
    // …but the lifecycle IS reachable: the plane owns the process.
    expect(capOf(caps, 'stop').available).toBe(true)
  })

  // acceptance (refresh 05, real Claude Code): the turn interrupt worked from the CLI and
  // the console never offered it where the person works. It is a capability of the
  // model like stop, so the header and the drawer show it from the same answer.
  it('offers interrupt only for a running bridged run the caller may write to', () => {
    const at = (over: Partial<RunDTO>, grants: Grants = ALL_GRANTS) =>
      capOf(
        capabilities({ runs: [run('r', over)], sessionRef: 'sess-x' }, grants),
        'interrupt',
      )
    expect(at({ state: 'running' })).toEqual({
      id: 'interrupt',
      available: true,
    })
    expect(at({ state: 'idle' }).reason).toBe('state')
    expect(at({ state: 'stopped' }).reason).toBe('state')
    expect(at({ state: 'running', transport: 'remote-control' }).reason).toBe(
      'transport',
    )
    expect(
      at({ state: 'running' }, { ...ALL_GRANTS, runWrite: false }).reason,
    ).toBe('permission')
    expect(
      capOf(
        capabilities({ runs: [], sessionRef: 'sess-x' }, ALL_GRANTS),
        'interrupt',
      ).reason,
    ).toBe('no-run')
  })

  it('reports state for a capability the run is simply not eligible for', () => {
    const caps = capabilities(
      { runs: [run('r', { state: 'running' })], sessionRef: 'sess-x' },
      ALL_GRANTS,
    )
    expect(capOf(caps, 'resume').reason).toBe('state')
    expect(capOf(caps, 'cleanup').reason).toBe('state')
    expect(capOf(caps, 'delete').reason).toBe('state')
  })

  it('reports permission ONLY when the plane could, and the caller may not', () => {
    const viewer: Grants = {
      liveRead: true,
      runRead: true,
      runWrite: false,
      runAdmin: false,
    }
    const caps = capabilities(
      { runs: [run('r', { state: 'running' })], sessionRef: 'sess-x' },
      viewer,
    )
    expect(capOf(caps, 'stop')).toEqual({
      id: 'stop',
      available: false,
      reason: 'permission',
    })
    expect(capOf(caps, 'drive').reason).toBe('permission')
    // read-only attach still works: it needs run:read, which this viewer has.
    expect(capOf(caps, 'attach').available).toBe(true)
  })

  it('offers Stop by the stop permission, to a person who stops sessions without driving them', () => {
    const live = {
      runs: [run('r', { state: 'running' })],
      sessionRef: 'sess-x',
    }
    // The helpdesk: it reads what sessions are and stops them (sessions:stop:write), and
    // types into none (no sessions:run:write).
    const helpdesk: Grants = {
      liveRead: true,
      runRead: true,
      runWrite: false,
      runAdmin: false,
      stop: true,
    }
    const caps = capabilities(live, helpdesk)
    expect(capOf(caps, 'stop').available).toBe(true)
    expect(capOf(caps, 'drive').reason).toBe('permission')
    expect(capOf(caps, 'interrupt').reason).toBe('permission')
    // A writer whose role leaves out the stop permission is not offered a Stop the engine
    // would refuse.
    const noStop = capabilities(live, { ...ALL_GRANTS, stop: false })
    expect(capOf(noStop, 'stop')).toEqual({
      id: 'stop',
      available: false,
      reason: 'permission',
    })
  })

  it('distinguishes "nothing observed" from "not allowed to observe"', () => {
    const noSession = capabilities(
      { runs: [], sessionRef: undefined },
      ALL_GRANTS,
    )
    expect(capOf(noSession, 'watch').reason).toBe('no-observation')

    const noPerm = capabilities(
      { runs: [], sessionRef: 'sess-x' },
      { ...ALL_GRANTS, liveRead: false },
    )
    expect(capOf(noPerm, 'watch').reason).toBe('permission')
  })

  it('lets admin-only capabilities through only for an admin', () => {
    const stopped = run('r', { state: 'stopped', claude_session_id: 'x' })
    const writer = capabilities(
      { runs: [stopped], sessionRef: 'sess-x' },
      { liveRead: true, runRead: true, runWrite: true, runAdmin: false },
    )
    expect(capOf(writer, 'resume').available).toBe(true)
    expect(capOf(writer, 'cleanup')).toEqual({
      id: 'cleanup',
      available: false,
      reason: 'permission',
    })

    const admin = capabilities(
      { runs: [stopped], sessionRef: 'sess-x' },
      ALL_GRANTS,
    )
    expect(capOf(admin, 'cleanup').available).toBe(true)
  })

  it('offers to start again and to delete a run that failed before it started', () => {
    const caps = capabilities(
      { runs: [run('r', { state: 'failed' })], sessionRef: 'sess-x' },
      ALL_GRANTS,
    )
    expect(capOf(caps, 'resume').available).toBe(true)
    expect(capOf(caps, 'delete').available).toBe(true)
  })
})

describe('sessionLabel / sessionSearchKey', () => {
  it('names the row after the run whose reach the row reports', () => {
    // Seen on screen: a session driven by a relayed run AND a bridged one was titled
    // by the relayed one while the row said "All actions" — a reach that came from
    // the other run. The label must follow primaryRun, not list order.
    const rows = mergeSessions(
      [live('sess-ours')],
      [
        run('run-relay', {
          claude_session_id: 'sess-ours',
          name: 'relayed-session',
          transport: 'remote-control',
          state: 'stopped',
        }),
        run('run-bridged', {
          claude_session_id: 'sess-ours',
          name: 'coder-7a3f',
          state: 'running',
        }),
      ],
    )
    expect(rows[0]!.control).toBe('full')
    expect(sessionLabel(rows[0]!)).toBe('coder-7a3f')
  })

  it('keeps a session findable by the reference the rest of the plane uses', () => {
    const rows = mergeSessions(
      [live('sess-ours')],
      [
        run('run-1', {
          claude_session_id: 'sess-ours',
          name: 'nightly-indexer',
        }),
      ],
    )
    const key = sessionSearchKey(rows[0]!)
    // The row is TITLED by the run name, so the session id has to survive somewhere
    // searchable or the id in the ledger, the API and any saved link finds nothing.
    expect(key).toContain('sess-ours')
    expect(key).toContain('nightly-indexer')
    expect(key).toContain('run-1')
  })

  it('prefers the name the operator typed at launch', () => {
    const rows = mergeSessions(
      [live('sess-ours')],
      [
        run('run-1', {
          claude_session_id: 'sess-ours',
          name: 'nightly-indexer',
        }),
      ],
    )
    expect(sessionLabel(rows[0]!)).toBe('nightly-indexer')
  })

  it('names a session with no name by the title the engine cut, and a name wins over it', () => {
    const titled = mergeSessions(
      [live('sess-ours', { summary: 'a later sentence' })],
      [
        run('run-1', {
          claude_session_id: 'sess-ours',
          title: 'Fix the login bug',
        }),
      ],
    )[0]!
    // Over the live sentence: it says what the session was asked, which no later action replaces.
    expect(sessionLabel(titled)).toBe('Fix the login bug')
    expect(sessionSearchKey(titled)).toContain('Fix the login bug')
    expect(sessionListName(titled, 'Untitled').from).toBe('title')

    const named = mergeSessions(
      [],
      [run('run-2', { name: 'nightly-indexer', title: 'Fix the login bug' })],
    )[0]!
    expect(sessionLabel(named)).toBe('nightly-indexer')
    expect(sessionListName(named, 'Untitled').text).toBe('nightly-indexer')
  })

  /**
   * ⛔ THIS CASE USED TO ASSERT THE OPPOSITE, AND THE ASSERTION WAS THE DEFECT.
   *
   * It read `expect(sessionLabel(…)).toBe('sess-found')` and `…toBe('run-rc')` — it
   * pinned the raw reference as the correct answer, so the one rule the console has
   * about identifiers ("the id is never the row name", work-line.ts) had a test on the
   * other side of it. Any surface calling `sessionLabel` therefore painted `sess-found`
   * WITH A GREEN SUITE, which is how the session card came to title itself with a
   * machine id in monospace.
   *
   * `sessionLabel` is now the wrapper for a caller that must not paint "untitled": it
   * answers the ladder's name, or `null` when no rung of the ladder was reachable. A
   * caller that must paint something asks `sessionNaming`, which supplies the word AND
   * the distinguishing tail. Nothing loses the reference: `sessionSearchKey` still
   * carries every one of them, which the case below measures.
   */
  it('answers null rather than a reference when nothing named the session', () => {
    expect(sessionLabel(mergeSessions([live('sess-found')], [])[0]!)).toBeNull()
    expect(sessionLabel(mergeSessions([], [run('run-rc')])[0]!)).toBeNull()
  })

  it('takes every rung of the ONE ladder, action included', () => {
    const acting = mergeSessions(
      [live('sess-x', { current_action: 'create_issue' })],
      [],
    )[0]!
    expect(sessionLabel(acting)).toBe('create_issue')
    const goal = mergeSessions([live('sess-y', { goal: 'ship it' })], [])[0]!
    expect(sessionLabel(goal)).toBe('ship it')
  })

  it('a session nobody named is still findable by every reference it has', () => {
    const key = sessionSearchKey(mergeSessions([live('sess-found')], [])[0]!)
    expect(key).toContain('sess-found')
  })

  it('paints a name for the table, never the session reference', () => {
    expect(
      sessionTitle(
        mergeSessions(
          [live('sess-found', { current_action: 'reading appdb' })],
          [],
        )[0]!,
        'Untitled session',
      ),
    ).toBe('Untitled session')
    expect(
      sessionTitle(
        mergeSessions([live('sess-found')], [])[0]!,
        'Untitled session',
      ),
    ).toBe('Untitled session')
    expect(
      sessionTitle(
        mergeSessions(
          [live('sess-ours')],
          [
            run('run-1', {
              claude_session_id: 'sess-ours',
              name: 'nightly-indexer',
            }),
          ],
        )[0]!,
        'Untitled session',
      ),
    ).toBe('nightly-indexer')
  })
})

// Two homes of one provider may announce ONE session id. A profile-scoped
// row is keyed by its own live_ref; a profiled run joins only the managed row the
// plane proved for it; a legacy run never joins a scoped row, and the reverse.
describe('profile-scoped rows and profiled runs', () => {
  const managedA = live('sess-dup', {
    live_ref: 'lr-a',
    attribution: 'managed',
    provider_profile_ref: 'ppf_a',
    provider: 'claude',
    canonical_sid: 'osn_a',
    run_ref: 'run-a',
  })
  const managedB = live('sess-dup', {
    live_ref: 'lr-b',
    attribution: 'managed',
    provider_profile_ref: 'ppf_b',
    provider: 'claude',
    canonical_sid: 'osn_b',
    run_ref: 'run-b',
  })
  const observedA = live('sess-dup', {
    live_ref: 'lr-obs-a',
    attribution: 'observed',
    provider_profile_ref: 'ppf_a',
    provider: 'claude',
    source_binding_ref: 'psb_1',
  })
  const legacyDup = live('sess-dup', { live_ref: 'lr-legacy' })
  const runA = run('run-a', {
    claude_session_id: 'sess-dup',
    provider_profile_ref: 'ppf_a',
    provider_driver: 'claude',
    live_ref: 'lr-a',
  })
  const runB = run('run-b', {
    claude_session_id: 'sess-dup',
    provider_profile_ref: 'ppf_b',
    provider_driver: 'claude',
    live_ref: 'lr-b',
  })
  const legacyRun = run('run-legacy', { claude_session_id: 'sess-dup' })

  it('keeps two scoped rows sharing an id as two sessions, each with its proven run', () => {
    const rows = mergeSessions([managedA, managedB], [runA, runB])
    expect(rows.map((r) => r.key).sort()).toEqual(['live:lr-a', 'live:lr-b'])
    const a = rows.find((r) => r.key === 'live:lr-a')!
    const b = rows.find((r) => r.key === 'live:lr-b')!
    expect(a.runs.map((r) => r.run_ref)).toEqual(['run-a'])
    expect(b.runs.map((r) => r.run_ref)).toEqual(['run-b'])
    expect(a.provenance).toBe('launched')
    expect(a.control).toBe('full')
    expect(a.liveRef).toBe('lr-a')
    expect(a.profileRef).toBe('ppf_a')
    expect(a.attribution).toBe('managed')
  })

  it('never folds a legacy run onto a scoped row that shares its id', () => {
    const rows = mergeSessions([observedA], [legacyRun])
    // The legacy run keeps the legacy key of its bare id (a row of its own, with no
    // observed half); the scoped row stays a discovered row with no run.
    expect(rows.map((r) => r.key).sort()).toEqual([
      'live:lr-obs-a',
      'sess:sess-dup',
    ])
    const obs = rows.find((r) => r.key === 'live:lr-obs-a')!
    expect(obs.runs).toHaveLength(0)
    expect(obs.provenance).toBe('discovered')
    expect(obs.control).toBe('observe')
    const own = rows.find((r) => r.key === 'sess:sess-dup')!
    expect(own.runs.map((r) => r.run_ref)).toEqual(['run-legacy'])
    expect(own.live).toBeUndefined()
  })

  it('never folds a profiled run onto the LEGACY row of its bare id', () => {
    const rows = mergeSessions([legacyDup], [runA])
    // The profiled run is keyed by the managed row the plane proved for it (not on
    // this page); the legacy row that shares the bare id keeps no run.
    expect(rows.map((r) => r.key).sort()).toEqual([
      'live:lr-a',
      'sess:sess-dup',
    ])
    const legacy = rows.find((r) => r.key === 'sess:sess-dup')!
    expect(legacy.runs).toHaveLength(0)
    expect(legacy.provenance).toBe('discovered')
    const own = rows.find((r) => r.key === 'live:lr-a')!
    expect(own.provenance).toBe('launched')
    expect(own.live).toBeUndefined()
    expect(own.liveRef).toBe('lr-a')
    expect(own.profileRef).toBe('ppf_a')
  })

  it('joins a profiled run to the managed row that names it before the run carries its id', () => {
    const unproven = { ...runA, live_ref: undefined }
    const named = { ...managedA, run_ref: runA.run_ref }
    const rows = mergeSessions([named], [unproven])
    expect(rows).toHaveLength(1)
    expect(rows[0]!.key).toBe('live:lr-a')
    expect(rows[0]!.runs.map((r) => r.run_ref)).toEqual([runA.run_ref])
    // An observed row naming the run proves nothing: it keeps its own row.
    const claimed = { ...observedA, run_ref: runA.run_ref }
    expect(mergeSessions([claimed], [unproven])).toHaveLength(2)
  })

  it('an observed row of the same profile never borrows the managed run', () => {
    const rows = mergeSessions([managedA, observedA], [runA])
    const obs = rows.find((r) => r.key === 'live:lr-obs-a')!
    expect(obs.runs).toHaveLength(0)
    expect(rows.find((r) => r.key === 'live:lr-a')!.runs).toHaveLength(1)
  })

  it('runMatchesObserved demands the proven row for anything profiled or scoped', () => {
    expect(runMatchesObserved(runA, managedA)).toBe(true)
    expect(runMatchesObserved(runA, managedB)).toBe(false)
    expect(runMatchesObserved(runA, observedA)).toBe(false)
    expect(runMatchesObserved(runA, legacyDup)).toBe(false)
    expect(runMatchesObserved(legacyRun, managedA)).toBe(false)
    expect(runMatchesObserved(legacyRun, legacyDup)).toBe(true)
  })

  it('opens a scoped row by live_ref, a legacy row by its id, a run-only profiled row by its run', () => {
    const rows = mergeSessions([managedA, legacyDup], [runB])
    expect(sessionTarget(rows.find((r) => r.key === 'live:lr-a')!)).toEqual({
      liveRef: 'lr-a',
    })
    expect(sessionTarget(rows.find((r) => r.key === 'sess:sess-dup')!)).toEqual(
      { sessionRef: 'sess-dup' },
    )
    // run-b's managed row is not on this page: the card resolves it from the run.
    expect(sessionTarget(rows.find((r) => r.key === 'live:lr-b')!)).toEqual({
      liveRef: 'lr-b',
    })
    const unproven = mergeSessions(
      [],
      [run('run-c', { provider_profile_ref: 'ppf_c' })],
    )[0]!
    expect(sessionTarget(unproven)).toEqual({ runRef: 'run-c' })
  })

  it('is searchable by live_ref and profile', () => {
    const s = mergeSessions([managedA], [runA])[0]!
    expect(sessionSearchKey(s)).toContain('lr-a')
    expect(sessionSearchKey(s)).toContain('ppf_a')
  })
})

describe('sessionNaming — what a ONE-LINE row is called', () => {
  // The rail has no columns, so the clause is the only thing on the line an operator
  // can choose by: it takes one rung the table's cell does not — the action and
  // resource a connector reported — and its last rung is never the reference.
  it('prefers the name its operator typed at launch', () => {
    const rows = mergeSessions(
      [live('sess-a', { summary: 'Filed PR #77' })],
      [run('run-1', { claude_session_id: 'sess-a', name: 'nightly-indexer' })],
    )
    expect(sessionNaming(rows[0]!, 'Untitled session')).toEqual({
      name: 'nightly-indexer',
      shortId: null,
      reference: 'sess-a',
    })
  })

  it('degrades down the front door\u2019s ladder, and stops above the action', () => {
    const summary = mergeSessions(
      [live('sess-s', { summary: 'Filed PR #77' })],
      [],
    )[0]!
    expect(sessionNaming(summary, 'Untitled session').name).toBe('Filed PR #77')
    const goal = mergeSessions(
      [live('sess-g', { goal: 'ship the release' })],
      [],
    )[0]!
    expect(sessionNaming(goal, 'Untitled session').name).toBe(
      'ship the release',
    )
    const acting = mergeSessions(
      [
        live('sess-c', {
          current_action: 'create_issue',
          current_resource: 'github',
        }),
      ],
      [],
    )[0]!
    // The action is what the row's hover and the detail say; with no tool and no
    // project known the row is untitled, not named by a tool call.
    expect(sessionNaming(acting, 'Untitled session').name).toBe(
      'Untitled session',
    )
  })

  it('says untitled and keeps the distinguishing tail, never the reference', () => {
    const bare = mergeSessions([live('sess-coder-7a3f')], [])[0]!
    const naming = sessionNaming(bare, 'Untitled session')
    expect(naming.name).toBe('Untitled session')
    expect(naming.shortId).toBe('coder-7a3f')
    expect(naming.reference).toBe('sess-coder-7a3f')
    expect(sessionShortId(bare)).toBe('coder-7a3f')
  })

  /**
   * ⛔ THE FIRST GROUP OF A uuid v7 IS THE MINTING CLOCK, so cutting there gives every row
   *    launched in the same millisecond the same "distinguishing" short id. This case
   *    used to assert `01a0b6bb` for ONE reference and passed, because one row can never
   *    collide with itself. Two rows can: the pair below shares its first 64 bits —
   *    timestamp, version and variant — and differs only where uuid v7 puts its random
   *    tail, which is exactly the estate this console runs on.
   */
  it('two sessions minted in the same millisecond do not share a short id', () => {
    const [a, b] = mergeSessions(
      [
        live('01a0b6bb-3b69-71a6-9c03-4ee43fcc157e'),
        live('01a0b6bb-3b69-71a6-9c03-8b2f0d94a771'),
      ],
      [],
    )
    expect(sessionShortId(a!)).not.toBe(sessionShortId(b!))
    expect(sessionShortId(a!)).toBe('\u20264ee43fcc157e')
    expect(sessionShortId(b!)).toBe('\u20268b2f0d94a771')
  })

  it('a reference that is not a uuid is left as it is, minus its type prefix', () => {
    // The other half of the rule: cutting `sess-coder-7a3f` would destroy the only part
    // a reader could have searched for.
    const bare = mergeSessions([live('sess-coder-7a3f')], [])[0]!
    expect(sessionShortId(bare)).toBe('coder-7a3f')
  })
})

/**
 * — THE LIST NAMES A SESSION BY ITS TOOL AND ITS PLACE, never by its last file.
 *
 * Measured in a 50-session capture: every observed row was titled by its only tool event
 * ("Read · src/ma…", "Write · READM…"), cut by the row's own ellipsis, and the launched
 * session on top was "Untitled session". The file of the last event is the secondary
 * line (the row's hover and the detail), never the title.
 */
describe('sessionNaming — tool and place, not the last file', () => {
  const untitled = 'Untitled session'
  const observed = (ref: string, over: Partial<LiveDTO> = {}) =>
    live(ref, {
      provider: 'claude',
      current_action: 'Read',
      current_resource: 'src/main.go',
      ...over,
    })

  it('titles an observed session by its tool, and the file is not the title', () => {
    const s = mergeSessions([observed('sess-a')], [])[0]!
    const naming = sessionNaming(s, untitled)
    expect(naming.name).toBe('Claude Code')
    expect(naming.name).not.toContain('src/main.go')
    expect(sessionTitle(s, untitled)).toBe('Claude Code')
  })

  it('takes the tool from the engine label when no profile declared a driver', () => {
    const s = mergeSessions(
      [observed('sess-a', { provider: undefined, engine: 'codex' })],
      [],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('Codex')
  })

  it('adds the project folder when the run that drives the session has one', () => {
    const s = mergeSessions(
      [observed('sess-a')],
      [
        run('run-1', {
          claude_session_id: 'sess-a',
          provider_driver: 'claude',
          workspace_path: '/srv/work/billing-api',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe(
      'Claude Code \u00b7 billing-api',
    )
  })

  it('names an observed session by the project its hooks reported', () => {
    const s = mergeSessions(
      [observed('sess-a', { project: 'billing-api' })],
      [],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe(
      'Claude Code \u00b7 billing-api',
    )
    expect(sessionTitle(s, untitled)).toBe('Claude Code \u00b7 billing-api')
  })

  it('prefers the folder of the run that drives the session over a reported project', () => {
    const s = mergeSessions(
      [observed('sess-a', { project: 'old-name' })],
      [
        run('run-1', {
          claude_session_id: 'sess-a',
          provider_driver: 'claude',
          workspace_path: '/srv/work/billing-api',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe(
      'Claude Code \u00b7 billing-api',
    )
  })

  it('does not name a launched session by the folder Olivares made for its run, even when its hooks report it', () => {
    const s = mergeSessions(
      [observed('sess-a', { project: 'run-1' })],
      [
        run('run-1', {
          claude_session_id: 'sess-a',
          provider_driver: 'claude',
          workspace_path: '/var/lib/olivares/runs/run-1',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('Claude Code')
  })

  it('names a launched session by its first prompt', () => {
    const s = mergeSessions(
      [],
      [
        run('run-1', {
          name: 'Fix the flaky billing test',
          provider_driver: 'claude',
          workspace_path: '/srv/work/billing-api',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('Fix the flaky billing test')
  })

  it('names a launched session with no prompt by its tool and project, never Untitled', () => {
    const s = mergeSessions(
      [],
      [
        run('run-1', {
          provider_driver: 'claude',
          workspace_path: '/srv/work/billing-api',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe(
      'Claude Code \u00b7 billing-api',
    )
    expect(sessionTitle(s, untitled)).toBe('Claude Code \u00b7 billing-api')
  })

  it('does not call a folder Olivares made for the run a project', () => {
    const s = mergeSessions(
      [],
      [
        run('run-1', {
          provider_driver: 'codex',
          workspace_path: '/var/lib/olivares/runs/run-1',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('Codex')
  })

  it('takes the run\u2019s driver over the profile\u2019s, the profile\u2019s over the engine label', () => {
    const both = mergeSessions(
      [observed('sess-a', { provider: 'claude' })],
      [
        run('run-1', {
          claude_session_id: 'sess-a',
          provider_driver: 'codex',
        }),
      ],
    )[0]!
    expect(sessionNaming(both, untitled).name).toBe('Codex')
    const profile = mergeSessions(
      [observed('sess-b', { provider: 'claude', engine: 'codex' })],
      [],
    )[0]!
    expect(sessionNaming(profile, untitled).name).toBe('Claude Code')
    const empty = mergeSessions(
      [observed('sess-c', { provider: '', engine: 'codex' })],
      [],
    )[0]!
    expect(sessionNaming(empty, untitled).name).toBe('Codex')
  })

  it('names an unknown driver by itself, as the rest of the console does', () => {
    const s = mergeSessions(
      [observed('sess-a', { provider: 'acme-agent' })],
      [],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('acme-agent')
  })

  it('names a session by its folder when only the folder is known, never Untitled', () => {
    const s = mergeSessions(
      [],
      [
        run('run-1', {
          provider_driver: '',
          workspace_path: '/srv/work/billing-api',
        }),
      ],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('billing-api')
  })

  it('searches a session by the name its row paints', () => {
    const s = mergeSessions([observed('sess-a')], [])[0]!
    expect(sessionSearchKey(s)).toContain('Claude Code')
  })

  it('keeps an engine-sent summary above the tool', () => {
    const s = mergeSessions(
      [observed('sess-a', { summary: 'Filed PR #77' })],
      [],
    )[0]!
    expect(sessionNaming(s, untitled).name).toBe('Filed PR #77')
  })

  it('says untitled only when no tool and no project is known', () => {
    const s = mergeSessions(
      [live('sess-coder-7a3f', { current_action: 'Read' })],
      [],
    )[0]!
    const naming = sessionNaming(s, untitled)
    expect(naming.name).toBe(untitled)
    expect(naming.shortId).toBe('coder-7a3f')
  })

  it('tells apart observed sessions that share a tool by their tail', () => {
    const rows = mergeSessions(
      [
        observed('sess-aaa1'),
        observed('sess-bbb2'),
        observed('sess-ccc3', { provider: 'codex' }),
      ],
      [],
    )
    const shared = sharedNames(rows, untitled)
    const named = rows.map((s) => sessionNaming(s, untitled, shared))
    expect(named.map((n) => n.name)).toEqual([
      'Claude Code',
      'Claude Code',
      'Codex',
    ])
    expect(named[0]!.shortId).toBe('aaa1')
    expect(named[1]!.shortId).toBe('bbb2')
    expect(named[2]!.shortId).toBeNull()
  })
})

// J5 on R1 05 (WEB stub that runs the PEP hooks, 2026-10-01): ONE console launch wrote
// three live rows. Besides the managed row, the hook's tool edges landed in a legacy row
// keyed by the RUN REFERENCE (claudehookpep.go sets SessionID = the bearer's run) and the
// turn's usage in a legacy row keyed by the CANONICAL SESSION ID (sessioncostsink.go). Both
// identifiers are minted by the plane for that run, so those rows are the run's session
// reported on another channel — the list showed "1 Launched · 2 Discovered".
describe('one launch is one row (J5): legacy rows keyed by the run’s own identifiers', () => {
  const RUN = '01a0f8bd-e094-7cfd-ace2-5e36665dca8b'
  const OSN = 'osn_01a0f8bd-e095-7203-b4fa-2b332c008029'
  const SID = '8fb0fd6a-bb5c-4345-af60-e656c093244f'
  const managed = live(SID, {
    live_ref: 'lr-managed',
    attribution: 'managed',
    provider_profile_ref: 'ppf_1',
    provider: 'claude',
    engine: 'claude',
    canonical_sid: OSN,
    run_ref: RUN,
    last_event_at: '2026-10-01T18:33:08Z',
  })
  const hookEdges = live(RUN, {
    live_ref: 'lr-hook',
    engine: 'claude',
    current_action: 'Bash',
    current_resource: 'echo',
    event_count: 2,
    tool_call_count: 2,
    last_event_at: '2026-10-01T18:33:09Z',
  })
  const turnUsage = live(OSN, {
    live_ref: 'lr-usage',
    input_tokens: 12,
    output_tokens: 40,
    last_event_at: '2026-10-01T18:33:10Z',
  })
  const launched = run(RUN, {
    claude_session_id: SID,
    provider_profile_ref: 'ppf_1',
    provider_driver: 'claude',
    live_ref: 'lr-managed',
    name: 'List the files in this folder',
  })

  it('start with a first message: one row, launched, with the other channels as echoes', () => {
    const rows = mergeSessions([managed, hookEdges, turnUsage], [launched])
    expect(rows).toHaveLength(1)
    const [row] = rows
    expect(row!.key).toBe('live:lr-managed')
    expect(row!.provenance).toBe('launched')
    expect(row!.live?.live_ref).toBe('lr-managed')
    expect(row!.echoes?.map((e) => e.live_ref).sort()).toEqual([
      'lr-hook',
      'lr-usage',
    ])
    // The echoes add activity, never control: control comes from the run alone.
    expect(row!.control).toBe('full')
    expect(row!.lastActivityMs).toBe(Date.parse('2026-10-01T18:33:10Z'))
    expect(sessionSearchKey(row!)).toContain('lr-hook')
  })

  it('send a second message, Stop, Resume: still one row, its state from the run', () => {
    const later = { ...hookEdges, event_count: 4, tool_call_count: 4 }
    for (const state of ['running', 'stopped', 'running'] as const) {
      const rows = mergeSessions(
        [managed, later, turnUsage],
        [{ ...launched, state }],
      )
      expect(rows).toHaveLength(1)
      expect(primaryRun(rows[0]!.runs)?.state).toBe(state)
    }
  })

  it('folds by the managed row’s identifiers when the run is not on the page', () => {
    const rows = mergeSessions([managed, hookEdges, turnUsage], [])
    expect(rows).toHaveLength(1)
    expect(rows[0]!.echoes).toHaveLength(2)
  })

  it('a scoped row or an unrelated legacy id is never folded', () => {
    const scoped = live(RUN, {
      live_ref: 'lr-scoped',
      attribution: 'observed',
      provider_profile_ref: 'ppf_1',
    })
    const stranger = live('sess-other', { live_ref: 'lr-other' })
    const rows = mergeSessions([managed, scoped, stranger], [launched])
    expect(rows.map((r) => r.key).sort()).toEqual([
      'live:lr-managed',
      'live:lr-scoped',
      'sess:sess-other',
    ])
  })
})

describe('sharedNames — one list, distinct names', () => {
  it('gives every row whose name another row carries its distinguishing tail', () => {
    const name =
      'Read the repository and write a short summary of what each package'
    const rows = mergeSessions(
      [],
      [
        run('01a0f8bd-0000-7000-8000-00000000aaa1', { name }),
        run('01a0f8bd-0000-7000-8000-00000000bbb2', { name }),
        run('01a0f8bd-0000-7000-8000-00000000ccc3', { name: 'Other' }),
      ],
    )
    const shared = sharedNames(rows, 'Untitled session')
    const named = rows.map((s) => sessionNaming(s, 'Untitled session', shared))
    const twins = named.filter((n) => n.name === name)
    expect(twins).toHaveLength(2)
    expect(twins.every((n) => !!n.shortId)).toBe(true)
    expect(twins[0]!.shortId).not.toBe(twins[1]!.shortId)
    expect(named.find((n) => n.name === 'Other')!.shortId).toBeNull()
  })
})

describe('runAwaitedApproval — the approval a run waits on now', () => {
  const run = (patch: Partial<RunDTO>) =>
    ({ run_ref: 'r', state: 'running', ...patch }) as RunDTO
  it.each<[string, Partial<RunDTO>, string | undefined]>([
    [
      'a held launch: its launch approval',
      { state: 'waiting_approval', approval_ref: 'apr_launch' },
      'apr_launch',
    ],
    [
      'a held launch with both: the launch approval',
      {
        state: 'waiting_approval',
        approval_ref: 'apr_launch',
        pending_approval_ref: 'apr_tool',
      },
      'apr_launch',
    ],
    [
      'a held launch with no reference: none',
      { state: 'waiting_approval', approval_ref: '' },
      undefined,
    ],
    [
      'a running run: the tool call approval',
      { state: 'running', pending_approval_ref: 'apr_tool' },
      'apr_tool',
    ],
    [
      'a running run with an approved launch: the tool call, never the launch',
      {
        state: 'running',
        approval_ref: 'apr_launch',
        pending_approval_ref: 'apr_tool',
      },
      'apr_tool',
    ],
    [
      'a running run with only an approved launch: none',
      { state: 'running', approval_ref: 'apr_launch' },
      undefined,
    ],
    [
      'a stopped run: none',
      {
        state: 'stopped',
        approval_ref: 'apr_launch',
        pending_approval_ref: 'apr_tool',
      },
      undefined,
    ],
  ])('%s', (_name, patch, want) => {
    expect(runAwaitedApproval(run(patch))).toBe(want)
  })
})

describe('runHasOwnPendingApproval — member door eligibility for a session’s own requests', () => {
  const me = { kind: 'user', user_id: 'u-sam' }
  const run = (patch: Partial<RunDTO>) =>
    ({
      run_ref: 'r',
      state: 'running',
      pending_approval_ref: 'apr_tool',
      acts_for: { kind: 'user', user_id: 'u-sam' },
      ...patch,
    }) as RunDTO

  it.each<
    [
      string,
      Partial<RunDTO>,
      { kind?: string; user_id?: string } | null | undefined,
      boolean,
    ]
  >([
    ['own live running session with pending tool approval', {}, me, true],
    [
      'own live idle session with pending tool approval',
      { state: 'idle' },
      me,
      true,
    ],
    [
      'own live session with no pending tool approval',
      { pending_approval_ref: undefined },
      me,
      false,
    ],
    [
      'held launch approval stays gated on governance:approval:read',
      {
        state: 'waiting_approval',
        approval_ref: 'apr_launch',
        pending_approval_ref: undefined,
      },
      me,
      false,
    ],
    [
      'held critical launch approval stays gated on governance:approval:read',
      {
        state: 'waiting_approval',
        approval_ref: 'apr_launch',
        critical: true,
        pending_approval_ref: undefined,
      },
      me,
      false,
    ],
    [
      'own session held because another one starts it in a different folder',
      {
        state: 'waiting_approval',
        approval_ref: 'apr_start',
        critical: false,
        pending_approval_ref: undefined,
      },
      me,
      true,
    ],
    [
      'another person’s session held for its folder',
      {
        state: 'waiting_approval',
        approval_ref: 'apr_start',
        critical: false,
        pending_approval_ref: undefined,
        acts_for: { kind: 'user', user_id: 'u-noah' },
      },
      me,
      false,
    ],
    [
      'stopped run resume approval stays gated on governance:approval:read',
      {
        state: 'stopped',
        resume_approval_ref: 'apr_resume',
        pending_approval_ref: undefined,
      },
      me,
      false,
    ],
    [
      'another person’s session',
      { acts_for: { kind: 'user', user_id: 'u-noah' } },
      me,
      false,
    ],
    [
      'automation session has no human launcher',
      { acts_for: { kind: 'automation' } },
      me,
      false,
    ],
    ['run without acts_for record', { acts_for: undefined }, me, false],
    [
      'token principal cannot use the member door as a launcher',
      {},
      { kind: 'token', user_id: 'u-sam' },
      false,
    ],
    ['missing principal', {}, null, false],
  ])('%s', (_name, patch, principal, want) => {
    expect(runHasOwnPendingApproval(run(patch), principal)).toBe(want)
  })
})

describe('runWantsAPerson — a run interrupted after repeated policy denials', () => {
  const needs = {
    code: 'repeated_policy_denials' as const,
    consecutive_denials: 3,
    total_denials: 3,
    reasons: ['writes are not allowed here'],
  }
  const run = (patch: Partial<RunDTO>) =>
    ({ run_ref: 'r', state: 'running', ...patch }) as RunDTO
  it.each<[string, Partial<RunDTO>, boolean]>([
    ['a live run with needs_person', { needs_person: needs }, true],
    ['a live run without it', {}, false],
    [
      'a stopped run keeps no claim on a person',
      { state: 'stopped', needs_person: needs },
      false,
    ],
    [
      'a stopped run with a pending resume approval wants a person',
      { state: 'stopped', resume_approval_ref: 'apr_resume' },
      true,
    ],
  ])('%s', (_name, patch, want) => {
    expect(runWantsAPerson(run(patch))).toBe(want)
    if (patch.resume_approval_ref) {
      expect(runAwaitedApproval(run(patch))).toBe(patch.resume_approval_ref)
    }
  })
})

describe('runLabel — what a person reads for one run', () => {
  const ref = 'run-0190abcd-1234-7abc-8def-0123456789ab'

  it('is the typed name, else the title, else tool and folder, else the reference tail', () => {
    const titled = { name: ' Billing fix ', title: 'Fix the invoices' }
    expect(runLabel(run(ref, titled))).toBe('Billing fix')
    expect(runLabel(run(ref, { ...titled, name: ' ' }))).toBe(
      'Fix the invoices',
    )
    const place = {
      provider_driver: 'claude',
      workspace_path: '/srv/work/billing-api',
    }
    expect(runLabel(run(ref, place))).toBe('Claude Code \u00b7 billing-api')
    expect(runLabel(run(ref, { provider_driver: 'claude' }))).toBe(
      'Claude Code',
    )
    // The folder Olivares made for the run is named by its id: not a place.
    const bare = run(ref, { workspace_path: `/var/lib/olivares/runs/${ref}` })
    expect(runLabel(bare)).toBe('\u20260123456789ab')
  })
})

describe('runName — a run has a name whenever it has a title or a place', () => {
  const ref = 'run-0190abcd-1234-7abc-8def-0123456789ab'

  it('is null only with no name, no title, no tool and no folder', () => {
    expect(runName(run(ref, { name: 'Billing fix' }))).toBe('Billing fix')
    expect(runName(run(ref, { title: 'Fix the invoices' }))).toBe(
      'Fix the invoices',
    )
    expect(runName(run(ref, { provider_driver: 'codex' }))).toBe('Codex')
    expect(runName(run(ref, { workspace_path: '/srv/work/app' }))).toBe('app')
    expect(runName(run(ref, { name: ' ', title: ' ' }))).toBeNull()
    expect(
      runName(run(ref, { workspace_path: `/var/lib/olivares/runs/${ref}` })),
    ).toBeNull()
  })
})
