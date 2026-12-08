// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session launch carries an Idempotency-Key header so a response lost in transit
// replays the created session instead of creating an orphan duplicate. Tested through
// the real HTTP client at the transport boundary.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { __resetRefreshState, configureApiClient } from '@/lib/api/client'
import { agentOpsApi } from '@/lib/api/sessions/api'
import { launchRunWithDelegatedBearer } from '@/lib/api/sessions/delegated-launch'
import type { CreateRunRequest } from '@/lib/api/sessions/types'

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/

interface SentRequest {
  url: string
  key: string | null
  body: Record<string, unknown>
}

const sent: SentRequest[] = []
type Answer = Response | Error
let answers: Answer[] = []

function jsonResponse(body: unknown, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

function runBody(name: string): CreateRunRequest {
  return {
    name,
    transport: 'stream-json',
    permission_mode: 'default',
    effort: '',
    workspace_ref: '',
    isolation: 'native',
    env_allow: [],
    provider_profile_ref: 'ppf_test',
  }
}

beforeEach(() => {
  sent.length = 0
  answers = []
  __resetRefreshState()
  configureApiClient({
    getToken: () => 'tok',
    getTenant: () => 't1',
    onUnauthorized: () => {},
  })
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const headers = new Headers(init?.headers)
      sent.push({
        url: String(input),
        key: headers.get('Idempotency-Key'),
        body: JSON.parse(String(init?.body)) as Record<string, unknown>,
      })
      const next = answers.shift()
      if (next instanceof Error) throw next
      if (next) return next
      return jsonResponse({ run_ref: 'run_created', state: 'running' }, 201)
    }),
  )
})

describe('session launch Idempotency-Key', () => {
  it('automatically retries a lost response with the same Idempotency-Key', async () => {
    answers = [
      new TypeError('Failed to fetch'),
      jsonResponse({ run_ref: 'run_replayed', state: 'running' }, 201),
    ]
    const created = await agentOpsApi.createRun(runBody('drop-once'), {
      tenant: 't1',
    })
    expect(created.run_ref).toBe('run_replayed')
    expect(sent).toHaveLength(2)
    expect(sent[0].key).toMatch(UUID)
    expect(sent[1].key).toBe(sent[0].key)
  })

  it('reuses the same Idempotency-Key on manual retry after an ambiguous 500 failure', async () => {
    answers = [
      jsonResponse(
        { error: { code: 'internal', message: 'response interrupted' } },
        500,
      ),
      jsonResponse({ run_ref: 'run_manual_retry', state: 'running' }, 201),
    ]
    await expect(
      agentOpsApi.createRun(runBody('manual-retry'), { tenant: 't1' }),
    ).rejects.toThrow('response interrupted')

    const retried = await agentOpsApi.createRun(runBody('manual-retry'), {
      tenant: 't1',
    })
    expect(retried.run_ref).toBe('run_manual_retry')
    expect(sent).toHaveLength(2)
    expect(sent[0].key).toMatch(UUID)
    expect(sent[1].key).toBe(sent[0].key)
  })

  it('mints a fresh Idempotency-Key after a definite 4xx refusal and after a succeeded launch', async () => {
    answers = [
      jsonResponse(
        { error: { code: 'bad_request', message: 'invalid option' } },
        400,
      ),
      jsonResponse({ run_ref: 'run_first', state: 'running' }, 201),
      jsonResponse({ run_ref: 'run_second', state: 'running' }, 201),
    ]
    await expect(
      agentOpsApi.createRun(runBody('fresh-after-4xx'), { tenant: 't1' }),
    ).rejects.toThrow('invalid option')

    await agentOpsApi.createRun(runBody('fresh-after-4xx'), { tenant: 't1' })
    await agentOpsApi.createRun(runBody('fresh-after-4xx'), { tenant: 't1' })

    expect(sent).toHaveLength(3)
    expect(new Set(sent.map((r) => r.key)).size).toBe(3)
  })

  it('never shares a retained key across different payloads or tenants', async () => {
    answers = [
      jsonResponse({ error: { code: 'internal', message: 'lost' } }, 500),
      jsonResponse({ run_ref: 'run_other_body', state: 'running' }, 201),
      jsonResponse({ run_ref: 'run_other_tenant', state: 'running' }, 201),
    ]
    await expect(
      agentOpsApi.createRun(runBody('intent-a'), { tenant: 't1' }),
    ).rejects.toThrow('lost')
    await agentOpsApi.createRun(runBody('intent-b'), { tenant: 't1' })
    configureApiClient({ getTenant: () => 't2' })
    await agentOpsApi.createRun(runBody('intent-a'), { tenant: 't2' })

    expect(sent).toHaveLength(3)
    expect(new Set(sent.map((r) => r.key)).size).toBe(3)
  })

  it('sends and retries with the same Idempotency-Key for delegated agent launches', async () => {
    answers = [
      new TypeError('Failed to fetch'),
      jsonResponse(
        { run_ref: 'run_agent', agent_ref: 'agent-1', state: 'running' },
        201,
      ),
    ]
    const created = await launchRunWithDelegatedBearer(
      runBody('delegated-drop'),
      'delegated-token',
      't1',
      { dispatchGuard: () => {}, actor: 'agent-1' },
    )
    expect(created.run_ref).toBe('run_agent')
    expect(sent).toHaveLength(2)
    expect(sent[0].key).toMatch(UUID)
    expect(sent[1].key).toBe(sent[0].key)
  })
})
