// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import { StateDot } from './session-state-dot'
import '@/features/agentops/i18n'

describe('session StateDot draws the shared shape and preserves the engine state word', () => {
  it.each([
    ['running', 'ring', 'working'],
    ['failed', 'cross', 'failed'],
    ['waiting_approval', 'hand', 'needs'],
    ['stopped', 'check', 'idle'],
  ] as const)('%s is a %s', (state, shape, tone) => {
    const run: RunDTO = {
      process_state: 'running',
      peers: [],
      reads_conversation: false,
      reads_agent_transcripts: false,
      run_ref: 'run-chip',
      transport: 'stream-json',
      permission_mode: 'default',
      isolation: 'native',
      state,
      last_event_seq: 0,
      pep_provisioned: true,
      record_io: false,
      critical: false,
    }
    const [session] = mergeSessions([], [run])
    render(<StateDot session={session} />)
    const image = screen.getByRole('img')
    expect(image.getAttribute('aria-label')?.trim()).not.toBe('')
    expect(image).toHaveAttribute('data-tone', tone)
    expect(image.querySelector('[data-shape]')).toHaveAttribute(
      'data-shape',
      shape,
    )
  })
})

// the regression: the rail reads no ledger, so a run whose row cannot say whether it finished
// or was stopped is Ended, true of both; a stop that recorded why is Stopped.
describe('StateDot words a run that ended', () => {
  const base: RunDTO = {
    process_state: 'stopped',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: 'run-ended',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'stopped',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    exit_code: 0,
  }
  it.each([
    ['exit 0', 'Ended'],
    ['idle_policy', 'Stopped'],
  ])('reason %s reads %s', (reason, word) => {
    const [session] = mergeSessions([], [{ ...base, reason }])
    render(<StateDot session={session!} />)
    expect(screen.getByRole('img')).toHaveAttribute('aria-label', word)
  })

  it('says Asleep, not Stopped, once the engine says it sleeps', () => {
    const [session] = mergeSessions(
      [],
      [{ ...base, reason: 'idle_policy', hibernated: true } as RunDTO],
    )
    render(<StateDot session={session!} />)
    expect(screen.getByRole('img')).toHaveAttribute('aria-label', 'Asleep')
  })
})

// Nothing moves all the time.
describe('StateDot stands still', () => {
  it.each(['running', 'waiting_approval', 'failed', 'stopped'] as const)(
    '%s never animates: no animate, transition or pulse class anywhere in it',
    (state) => {
      const run: RunDTO = {
        process_state: 'running',
        peers: [],
        reads_conversation: false,
        reads_agent_transcripts: false,
        run_ref: `run-${state}`,
        transport: 'stream-json',
        permission_mode: 'default',
        isolation: 'native',
        state,
        last_event_seq: 0,
        pep_provisioned: true,
        record_io: false,
        critical: false,
      }
      const [session] = mergeSessions([], [run])
      const { container } = render(<StateDot session={session!} />)
      for (const el of container.querySelectorAll('*')) {
        expect(String(el.getAttribute('class') ?? '')).not.toMatch(
          /animate-|transition|pulse|ping|spin/,
        )
      }
    },
  )
})
