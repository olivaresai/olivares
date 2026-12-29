// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE FILTER FIELD matches what a row shows, and nothing it does not.
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import {
  facetOptions,
  filterByFacets,
  filterSessions,
  sessionFolders,
  type Facets,
} from './session-filter'
import { mergeSessions } from './provenance'
import type { LiveDTO } from './types'

function run(over: Partial<RunDTO>): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-x',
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

const sessions = mergeSessions(
  [],
  [
    run({
      run_ref: 'run-1',
      name: 'fix-parser',
      provider_driver: 'claude',
      workspace_path: '/srv/work/api',
    }),
    run({
      run_ref: 'run-2',
      name: 'write-docs',
      provider_driver: 'codex',
      workspace_path: '/srv/work/site',
    }),
  ],
)

const names = (q: string) =>
  filterSessions(sessions, q, 'Untitled session').map((s) => s.runs[0]!.name)

describe('filterSessions', () => {
  it('keeps every session for an empty query', () => {
    expect(names('')).toEqual(['fix-parser', 'write-docs'])
    expect(names('   ')).toEqual(['fix-parser', 'write-docs'])
  })

  it("matches the name, the tool's product name and the folder name, case-insensitively", () => {
    expect(names('PARSER')).toEqual(['fix-parser'])
    expect(names('codex')).toEqual(['write-docs'])
    expect(names('claude code')).toEqual(['fix-parser'])
    expect(names('site')).toEqual(['write-docs'])
  })

  it('finds a session by the tool its row is named after, wherever the tool was declared', () => {
    const observed = mergeSessions(
      [
        {
          session_ref: 'sess-obs',
          live_ref: 'lr-obs',
          attribution: 'legacy',
          cc_state: 'active',
          input_tokens: 0,
          output_tokens: 0,
          cost_micro_usd: 0,
          event_count: 1,
          tool_call_count: 1,
          first_event_at: '2026-10-15T10:00:00Z',
          last_event_at: '2026-10-15T10:01:00Z',
          duration_seconds: 60,
          // Named by its summary; the connector only declared the engine.
          summary: 'Filed PR #7',
          engine: 'claude',
        },
      ],
      [],
    )
    const found = filterSessions(
      [...sessions, ...observed],
      'claude',
      'Untitled session',
    )
    expect(found.map((s) => s.sessionRef ?? s.runs[0]?.name)).toEqual([
      'fix-parser',
      'sess-obs',
    ])
  })

  it('needs every word, in any order', () => {
    expect(names('api fix')).toEqual(['fix-parser'])
    expect(names('api docs')).toEqual([])
  })

  it('does not match a path or a reference the row does not paint', () => {
    expect(names('srv')).toEqual([])
    expect(names('run-1')).toEqual([])
  })

  it('finds an observed session by the project its hooks reported', () => {
    const observed = mergeSessions(
      [
        {
          session_ref: 'sess-a',
          live_ref: 'live-a',
          cc_state: 'active',
          engine: 'claude',
          project: 'billing-api',
        } as LiveDTO,
        {
          session_ref: 'sess-b',
          live_ref: 'live-b',
          cc_state: 'active',
          engine: 'claude',
          project: 'ledger',
        } as LiveDTO,
      ],
      [],
    )
    const found = filterSessions(observed, 'billing', 'Untitled session')
    expect(found.map((s) => s.live?.project)).toEqual(['billing-api'])
  })
})

// V8: the State, Tool and Person chips narrow the list beside the filter field.
describe('a folder registered under a name', () => {
  // A person's own folder lives in a directory named by their account's id; «My files» is
  // the name it was registered under, and the only one the row shows.
  const account = '0b6f6c1e-9d2a-4f3b-8c7d-5e4a3b2c1d0f'
  const mine = mergeSessions(
    [],
    [
      run({
        run_ref: 'run-mine',
        provider_driver: 'claude',
        workspace_ref: 'ws-personal',
        workspace_path: `/var/lib/olivares/personal/tenant-1/${account}`,
      }),
    ],
  )
  const names = new Map([['ws-personal', 'My files']])

  it('is found by the name the row shows', () => {
    expect(filterSessions(mine, 'my files', 'Untitled', names)).toHaveLength(1)
  })

  it('is one folder chip by its name, never its directory', () => {
    expect(sessionFolders(mine, names)).toEqual(['My files'])
    expect(sessionFolders(mine)).toEqual([account])
  })
})

describe('the State, Tool and Person chips', () => {
  const ana = { kind: 'user' as const, user_id: 'u-ana', name: 'Ana' }
  const marc = { kind: 'user' as const, user_id: 'u-marc', name: 'Marc' }
  const mixed = mergeSessions(
    [],
    [
      run({
        run_ref: 'a',
        name: 'fix-parser',
        provider_driver: 'claude',
        acts_for: ana,
      }),
      run({
        run_ref: 'b',
        name: 'write-docs',
        provider_driver: 'codex',
        state: 'failed',
        acts_for: marc,
      }),
      run({
        run_ref: 'c',
        name: 'tune-cache',
        provider_driver: 'claude',
        acts_for: marc,
      }),
    ],
  )
  const none: Facets = { state: null, tool: null, person: null }
  const named = (facets: Partial<Facets>) =>
    filterByFacets(mixed, { ...none, ...facets }).map((s) => s.runs[0]!.name)

  it('offers only the states, tools and people the list holds', () => {
    expect(facetOptions(mixed)).toEqual({
      states: ['working', 'failed'],
      tools: [
        { value: 'claude', label: 'Claude Code' },
        { value: 'codex', label: 'Codex' },
      ],
      persons: [
        { value: 'u-ana', label: 'Ana' },
        { value: 'u-marc', label: 'Marc' },
      ],
    })
  })

  it('offers Asleep apart from Paused and Done', () => {
    const list = mergeSessions(
      [],
      [
        run({ run_ref: 'z', name: 'done-one', state: 'stopped' }),
        {
          ...run({ run_ref: 'y', name: 'asleep-one', state: 'stopped' }),
          hibernated: true,
        } as RunDTO,
      ],
    )
    expect(facetOptions(list).states).toEqual(['asleep', 'done'])
    expect(
      filterByFacets(list, { ...none, state: 'asleep' }).map(
        (s) => s.runs[0]!.name,
      ),
    ).toEqual(['asleep-one'])
  })

  it('narrows by each facet, and by all of them together', () => {
    expect(named({})).toEqual(['fix-parser', 'write-docs', 'tune-cache'])
    expect(named({ state: 'failed' })).toEqual(['write-docs'])
    expect(named({ tool: 'claude' })).toEqual(['fix-parser', 'tune-cache'])
    expect(named({ person: 'u-marc' })).toEqual(['write-docs', 'tune-cache'])
    expect(named({ tool: 'claude', person: 'u-marc' })).toEqual(['tune-cache'])
    expect(
      named({ state: 'working', person: 'u-marc', tool: 'codex' }),
    ).toEqual([])
  })
})
