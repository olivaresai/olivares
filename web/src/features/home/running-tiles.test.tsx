// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// THE WORDS OF A RUNNING TILE ( V25): two lines of the session's own words. They are its
// last message, as the engine sent it (`last_message`); only while it has none yet do the
// summary, then the goal, stand in. A tile whose message the engine withheld from the caller
// (`last_message_withheld`) tells no words, and a tile that has none of them leaves the line
// out.
import type { ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'
import { DEFAULT_AUTH, renderIntel, screen, within } from '@/test/intel'
import type { RunDTO } from '@/lib/api/sessions/types'
import type { LiveDTO } from '@/features/sessions/types'
import {
  mergeSessions,
  type UnifiedSession,
} from '@/features/sessions/provenance'
import { RunningTiles } from './running-tiles'

import './i18n'
import '@/features/sessions/i18n'
import '@/features/agentops/i18n'

vi.mock('@/lib/auth/context', () => ({ useAuth: () => DEFAULT_AUTH }))
vi.mock('@tanstack/react-router', () => ({
  useRouterState: () => '',
  Link: ({
    children,
    to,
    search,
    ...rest
  }: {
    children: ReactNode
    to: string
    search?: Record<string, string>
  } & Record<string, unknown>) => {
    const query = new URLSearchParams(search ?? {}).toString()
    return (
      <a href={query ? `${to}?${query}` : to} {...rest}>
        {children}
      </a>
    )
  },
}))

function live(over: Partial<LiveDTO> = {}): LiveDTO {
  return {
    session_ref: 'sess-1',
    live_ref: 'lr-1',
    attribution: 'legacy',
    cc_state: 'active',
    provider: 'claude',
    input_tokens: 10,
    output_tokens: 10,
    cost_micro_usd: 2_750_000,
    event_count: 2,
    tool_call_count: 2,
    first_event_at: '2026-10-12T09:00:00Z',
    last_event_at: '2026-10-12T09:01:00Z',
    duration_seconds: 60,
    ...over,
  }
}

function run(over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: true,
    reads_agent_transcripts: true,
    run_ref: 'run-1',
    name: 'Fix the flaky login test',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    provider_driver: 'claude',
    last_event_seq: 1,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    claude_session_id: 'sess-1',
    workspace_path: '/home/ada/shop',
    ...over,
  }
}

const WORDS = 'Added the retry to the payment hook and ran its tests.'
const FINDING = 'Context compacted at the second checkpoint'

function tile(over: Partial<LiveDTO>) {
  const sessions: UnifiedSession[] = mergeSessions([live(over)], [run()])
  renderIntel(
    <RunningTiles
      sessions={sessions}
      title="At work now"
      openAll={false}
      costs={false}
    />,
  )
  return screen.getByTestId('home-running-tile')
}

describe('the words of a session at work', () => {
  it('tell the session’s last message in two lines at most, not its summary', () => {
    const t = tile({ last_message: WORDS, summary: FINDING })
    const words = within(t).getByTestId('home-running-words')
    expect(words).toHaveTextContent(WORDS)
    expect(words).not.toHaveTextContent(FINDING)
    expect(words.className.split(/\s+/)).toContain('line-clamp-2')
  })

  it('fall back to the summary only while there is no message yet', () => {
    const t = tile({ summary: FINDING })
    expect(within(t).getByTestId('home-running-words')).toHaveTextContent(
      FINDING,
    )
  })

  it('fall back to the goal when there is neither a message nor a summary', () => {
    const t = tile({ goal: 'Make the retry safe' })
    expect(within(t).getByTestId('home-running-words')).toHaveTextContent(
      'Make the retry safe',
    )
  })

  it('prefer the message over a summary and a goal the engine also sent', () => {
    const t = tile({
      last_message: WORDS,
      summary: FINDING,
      goal: 'Make it safe',
    })
    const words = within(t).getByTestId('home-running-words')
    expect(words).toHaveTextContent(WORDS)
    expect(words).not.toHaveTextContent('Make it safe')
  })

  it('are none when the engine withheld the message from this caller', () => {
    // The session's words exist and this caller may not read them: that is not «no
    // message yet», so neither the summary nor the goal stands in.
    const t = tile({
      last_message_withheld: true,
      summary: FINDING,
      goal: 'Make it safe',
    })
    expect(within(t).queryByTestId('home-running-words')).toBeNull()
    expect(t).not.toHaveTextContent(FINDING)
    expect(t).not.toHaveTextContent('Make it safe')
  })

  it('are none when the engine sent no message, summary or goal', () => {
    const t = tile({})
    expect(within(t).queryByTestId('home-running-words')).toBeNull()
  })
})

// A session another person launched shows its tool, its places and its state, and nothing
// taken from what was said in it.
describe('another person’s session at work', () => {
  const theirs = (over: Partial<RunDTO> = {}) =>
    run({
      name: undefined,
      title: 'Rework the salary table',
      reads_conversation: false,
      acts_for: { kind: 'user', user_id: 'u-marc', name: 'Marc Vidal' },
      reaches: {
        folders: [
          { path: '/home/ada/shop', access: 'write' },
          { path: '/srv/work/invoices', access: 'read' },
        ],
        hosts: ['registry.npmjs.org', 'api.example.com'],
      },
      ...over,
    })
  const show = (one: RunDTO, over: Partial<LiveDTO> = {}) => {
    renderIntel(
      <RunningTiles
        sessions={mergeSessions([live(over)], [one])}
        title="At work now"
        openAll={false}
        costs={false}
      />,
    )
    return screen.getByTestId('home-running-tile')
  }

  it('says where it reaches, by name, and never what was said in it', () => {
    const t = show(theirs(), {
      last_message: 'I moved the salary column.',
      summary: 'Salary table reworked',
      goal: 'Rework the salary table',
    })
    expect(within(t).queryByTestId('home-running-words')).toBeNull()
    for (const said of [/salary/i, /reworked/i])
      expect(document.body.innerHTML).not.toMatch(said)
    const places = within(t).getByTestId('home-running-places')
    expect(places).toHaveTextContent('shop')
    expect(places).toHaveTextContent('invoices')
    expect(places).toHaveTextContent('registry.npmjs.org')
    // Three places by name, the rest as a count.
    expect(places).not.toHaveTextContent('api.example.com')
    expect(places).toHaveTextContent('+1')
  })

  it('keeps the name its owner typed for it', () => {
    expect(show(theirs({ name: 'Month close' }))).toHaveTextContent(
      'Month close',
    )
  })

  it('draws no place where the engine names none', () => {
    const t = show(theirs({ reaches: undefined }))
    expect(within(t).queryByTestId('home-running-places')).toBeNull()
  })
})
