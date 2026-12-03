// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A Send names its input with a command_id, so a retry the engine already took runs the
// agent once. Through the real client, at the TRANSPORT boundary: what is inspected is
// the body each attempt puts on the wire.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { agentOpsApi } from '@/lib/api/sessions/api'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

const bodies: Record<string, unknown>[] = []
// The engine's answer to the next attempt: a lost answer (503) or an accepted one.
let answers: number[] = []

beforeEach(() => {
  bodies.length = 0
  answers = []
  __resetRefreshState()
  configureApiClient({
    getToken: () => 'tok',
    getTenant: () => 't1',
    onUnauthorized: () => {},
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)) as Record<string, unknown>)
      const status = answers.shift() ?? 202
      return new Response(
        JSON.stringify(
          status >= 400
            ? { error: { code: 'unavailable', message: 'answer lost' } }
            : { accepted: true, id: 'q1', text: 'x' },
        ),
        { status, headers: { 'Content-Type': 'application/json' } },
      )
    }),
  )
})

type Send = (text: string, run?: string) => Promise<unknown>

const sends: Record<string, Send> = {
  'the session input': (text, run = 'run_1') =>
    agentOpsApi.inputText(run, text, undefined, { tenant: 't1' }),
  'a raw line': (text, run = 'run_1') =>
    agentOpsApi.input(run, text, undefined, { tenant: 't1' }),
  'the queue': (text, run = 'run_1') =>
    agentOpsApi.queueAdd(run, text, { tenant: 't1' }),
}

describe.each(Object.entries(sends))('a Send to %s', (_route, send) => {
  it('carries a command_id, and its retry carries the same one', async () => {
    answers = [503, 202]
    await expect(send('continue')).rejects.toThrow()
    await send('continue')
    expect(bodies).toHaveLength(2)
    expect(bodies[0].command_id).toMatch(UUID)
    expect(bodies[1].command_id).toBe(bodies[0].command_id)
  })

  it('names a new Send anew once the last one was accepted', async () => {
    await send('continue')
    await send('continue')
    expect(bodies[0].command_id).toMatch(UUID)
    expect(bodies[1].command_id).toMatch(UUID)
    expect(bodies[1].command_id).not.toBe(bodies[0].command_id)
  })

  it('never lends the id of one sentence to another, or to another session', async () => {
    answers = [503, 503]
    await expect(send('one')).rejects.toThrow()
    await expect(send('two')).rejects.toThrow()
    await send('one', 'run_2')
    const ids = bodies.map((b) => b.command_id)
    expect(new Set(ids).size).toBe(3)
  })
})
