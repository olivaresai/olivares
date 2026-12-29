// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// What the engine answers to a message for a session that sleeps, and the one call that has a
// session ask again for the approval a restart closed.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { http } from '@/lib/api/client'
import type { RunDTO } from '@/lib/api/sessions/types'
import {
  canAskApprovalAgain,
  isAsleepRun,
  restartClosedApproval,
  wakesWithAMessage,
} from './provenance'
import { askApprovalAgain, messageOutcome } from './wake'

const answer = (over: Record<string, unknown>) =>
  over as unknown as { accepted: boolean }

describe('messageOutcome', () => {
  it.each([
    ['taken by a session that was awake', { accepted: true }, 'taken'],
    ['taken by one it woke', { accepted: true, woke: true }, 'woke'],
    [
      'kept until its wake is approved',
      {
        accepted: false,
        waking: true,
        stashed: true,
        resume_approval_ref: 'apr_1',
      },
      'waits',
    ],
    [
      'not kept although its wake waits',
      { accepted: false, waking: true, stashed: false },
      'lost',
    ],
    ['not accepted at all', { accepted: false }, 'lost'],
  ])('a message %s', (_what, said, outcome) => {
    expect(messageOutcome(answer(said))).toBe(outcome)
  })

  it('reads an answer that says nothing as taken', () => {
    expect(messageOutcome(undefined)).toBe('taken')
    expect(messageOutcome(answer({}))).toBe('taken')
  })
})

describe('askApprovalAgain', () => {
  beforeEach(() => vi.restoreAllMocks())

  it('resumes the session with the one instruction, in the tenant it was pressed in', async () => {
    const post = vi.spyOn(http, 'post').mockResolvedValue({})
    await askApprovalAgain('run/1', { tenant: 'tnt-a' })
    expect(post).toHaveBeenCalledWith(
      '/v1/m/sessions/runs/run%2F1/resume',
      { continue_cut_approval: true },
      { tenant: 'tnt-a' },
    )
  })
})

describe('what the engine says of a run at rest', () => {
  const run = (over: Record<string, unknown>) =>
    ({
      run_ref: 'run-1',
      state: 'stopped',
      transport: 'stream-json',
      ...over,
    }) as unknown as RunDTO

  it('is asleep only when the engine says so of a stopped run', () => {
    expect(isAsleepRun(run({ hibernated: true }))).toBe(true)
    expect(isAsleepRun(run({ reason: 'idle_policy' }))).toBe(false)
    expect(isAsleepRun(run({ state: 'running', hibernated: true }))).toBe(false)
  })

  it('wakes with a message only when the engine holds its input', () => {
    expect(wakesWithAMessage(run({ hibernated: true }))).toBe(true)
    expect(
      wakesWithAMessage(run({ hibernated: true, transport: 'remote-control' })),
    ).toBe(false)
  })

  it('can ask again for a closed approval whatever state the restart left it in', () => {
    for (const state of ['stopped', 'failed', 'running']) {
      const cut = run({ state, restart_cut_approval: true })
      expect(canAskApprovalAgain(cut)).toBe(true)
      expect(restartClosedApproval(cut)).toBe(true)
    }
    expect(canAskApprovalAgain(run({}))).toBe(false)
  })
})
