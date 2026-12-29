// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// SEVEN STATES, ONE GLYPH AND ONE WORD EACH: Working, Needs you, Done, Failed, Paused,
// Asleep, Idle. The classifier answers which one a session is in; the mark draws it; every list
// that shows a session's state (the Sessions list, Now, the palette) asks the same two.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { railGroups } from '@/components/layout/session-rail-model'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import {
  sessionDisplayState,
  type SessionStatus,
} from './session-display-state'
import { SessionStatusChip, SessionStatusMark } from './session-status'
import type { LiveDTO } from './types'

function run(over: Partial<RunDTO>): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-status',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    ...over,
  }
}

function observed(over: Partial<LiveDTO>): LiveDTO {
  return {
    session_ref: 'observed-status',
    cc_state: 'idle',
    input_tokens: 0,
    output_tokens: 0,
    cost_micro_usd: 0,
    event_count: 0,
    tool_call_count: 0,
    first_event_at: '',
    last_event_at: '',
    duration_seconds: 0,
    ...over,
  } as LiveDTO
}

/** A run the engine says sleeps: it calls it stopped, and hibernated in a field of its own. */
function asleep(over: Partial<RunDTO>): RunDTO {
  return { ...run({ state: 'stopped', ...over }), hibernated: true } as RunDTO
}

// An hour ahead: a limit holds a run at rest only until its reset.
const RESET = new Date(Date.now() + 60 * 60_000).toISOString()

const CASES: [string, RunDTO | LiveDTO, SessionStatus][] = [
  ['a running run', run({ state: 'running' }), 'working'],
  ['a run that has not started', run({ state: 'pending' }), 'working'],
  ['an observed active session', observed({ cc_state: 'active' }), 'working'],
  [
    'a run waiting for an approval',
    run({ state: 'waiting_approval' }),
    'needs-you',
  ],
  [
    'a tool call waiting on an approval',
    run({ state: 'running', pending_approval_ref: 'apr_1' }),
    'needs-you',
  ],
  [
    'a provider asking to be logged in',
    run({ state: 'running', provider_auth_state: 'required' }),
    'needs-you',
  ],
  [
    'a session that went silent',
    observed({ cc_state: 'silent_evasion' }),
    'needs-you',
  ],
  ['a run that answered its turn', run({ state: 'idle' }), 'done'],
  ['a stopped run', run({ state: 'stopped' }), 'done'],
  ['an observed session that ended', observed({ cc_state: 'ended' }), 'done'],
  ['a failed run', run({ state: 'failed' }), 'failed'],
  [
    'a run a provider limit holds until its reset',
    run({ state: 'idle', limit: { kind: 'usage', resets_at: RESET } }),
    'paused',
  ],
  [
    'a run whose process was let go to free memory',
    asleep({ reason: 'idle_policy' }),
    'asleep',
  ],
  [
    'a run a restart left sleeping, its last turn cut',
    asleep({
      reason: 'hibernated_on_boot; cut_turn',
      last_turn: {
        ordinal: 1,
        command_id: null,
        state: 'cut',
        source: 'claude',
        started_at: '2026-12-26T10:00:00Z',
      },
    }),
    'asleep',
  ],
  [
    'a sleeping run whose wake waits for an approval',
    asleep({ resume_approval_ref: 'apr_1' }),
    'needs-you',
  ],
  [
    'a sleeping run with a resume scheduled',
    asleep({ resume_at: RESET }),
    'paused',
  ],
  ['an observed session at rest', observed({ cc_state: 'idle' }), 'idle'],
]

const isRun = (source: RunDTO | LiveDTO): source is RunDTO =>
  'permission_mode' in source

function sessionOf(source: RunDTO | LiveDTO) {
  return isRun(source)
    ? mergeSessions([], [source])[0]
    : mergeSessions([source], [])[0]
}

describe('the classifier names each session by one of seven statuses', () => {
  it.each(CASES)('%s is %s', (_what, source, status) => {
    expect(sessionDisplayState(sessionOf(source)).status).toBe(status)
  })

  it('feeds the rail rows (and so Now and the palette) the same status', () => {
    for (const [, source, status] of CASES) {
      const sources = isRun(source)
        ? { live: [], handoffs: [], runs: [source] }
        : { live: [source], handoffs: [] }
      const rows = railGroups(sources, 0).flatMap((g) => g.rows)
      expect(rows.map((r) => r.status)).toEqual([status])
    }
  })
})

const WORDS: [SessionStatus, string][] = [
  ['working', 'Working'],
  ['needs-you', 'Needs you'],
  ['done', 'Done'],
  ['failed', 'Failed'],
  ['paused', 'Paused'],
  ['asleep', 'Asleep'],
  ['idle', 'Idle'],
]

describe('SessionStatusMark', () => {
  it.each(WORDS)('names %s by its word', (status, word) => {
    render(<SessionStatusMark status={status} />)
    expect(screen.getByRole('img', { name: word })).toHaveAttribute(
      'data-status',
      status,
    )
  })

  it('draws seven different shapes, so colour never carries a state alone', () => {
    const shapes = WORDS.map(([status, word]) => {
      const { unmount } = render(<SessionStatusMark status={status} />)
      const shape = screen
        .getByRole('img', { name: word })
        .getAttribute('data-shape')
      unmount()
      return shape
    })
    expect(shapes.every(Boolean)).toBe(true)
    expect(new Set(shapes).size).toBe(7)
  })

  // A colour per status: green Working, amber Needs you, green Done, red Failed; Paused, Asleep
  // and Idle are at rest, in grey. Working is an open ring and Done a check, so the two greens are told
  // apart by their shape and their word.
  it('paints each status its own colour, Paused, Asleep and Idle grey', () => {
    const colours = WORDS.map(([status, word]) => {
      const { unmount } = render(<SessionStatusMark status={status} />)
      const painted = /text-(ok|warn|bad|text-3)(?![\w-])/.exec(
        screen.getByRole('img', { name: word }).getAttribute('class') ?? '',
      )
      unmount()
      return painted?.[1]
    })
    expect(colours).toEqual([
      'ok',
      'warn',
      'ok',
      'bad',
      'text-3',
      'text-3',
      'text-3',
    ])
  })

  it.each(['working', 'asleep'] as const)(
    '%s stays out of the accessibility tree beside a word that already names it',
    (status) => {
      render(<SessionStatusMark status={status} decorative />)
      expect(screen.queryByRole('img')).toBeNull()
    },
  )
})

// Live work is a green ring that stands still, amber says it needs you, and nothing moves all the
// time. This is the mark every list draws (Sessions, the sidebar, the rail and Now), so
// the assertions live here, for every status.
describe('SessionStatusMark draws each status by its one shape', () => {
  it.each([
    ['working', 'Working', 'ring'],
    ['needs-you', 'Needs you', 'hand'],
    ['done', 'Done', 'check'],
    ['failed', 'Failed', 'cross'],
    ['paused', 'Paused', 'circled-pause'],
    ['asleep', 'Asleep', 'moon'],
    ['idle', 'Idle', 'pause'],
  ] as const)('%s is «%s», a %s', (status, word, shape) => {
    render(<SessionStatusMark status={status} />)
    expect(screen.getByRole('img', { name: word })).toHaveAttribute(
      'data-shape',
      shape,
    )
  })

  it.each(WORDS)('the chip of %s is its shape and its word', (status, word) => {
    render(<SessionStatusChip status={status} data-testid="chip" />)
    const chip = screen.getByTestId('chip')
    expect(chip).toHaveTextContent(new RegExp(`^${word}$`))
    expect(chip).toHaveAttribute('data-slot', 'status-chip')
    expect(chip.querySelectorAll('[data-slot="status-shape"]')).toHaveLength(1)
    // The word is there, so the shape is not said a second time.
    expect(screen.queryByRole('img')).toBeNull()
  })

  it.each(WORDS)('%s never animates', (status, word) => {
    render(<SessionStatusMark status={status} />)
    const mark = screen.getByRole('img', { name: word })
    expect(mark.getAttribute('class') ?? '').not.toMatch(
      /animate-|transition|pulse|ping|spin/,
    )
  })
})
