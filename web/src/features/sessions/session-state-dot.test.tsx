// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { mergeSessions } from './provenance'
import { StateDot } from './session-state-dot'
import '@/features/agentops/i18n'

describe('session StateDot shares the chip system and preserves the engine state word', () => {
  it.each([
    ['running', 'bg-ok', 'working'],
    ['failed', 'bg-bad', 'failed'],
    ['waiting_approval', 'bg-warn', 'needs'],
    ['stopped', 'bg-text-3', 'idle'],
  ] as const)('%s', (state, color, tone) => {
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
    const { container } = render(<StateDot session={session} />)
    const image = screen.getByRole('img')
    expect(image.getAttribute('aria-label')?.trim()).not.toBe('')
    expect(image).toHaveAttribute('data-tone', tone)
    expect(container.querySelector('[data-slot="status-dot"]')).toHaveClass(
      color,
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
})

// V10: live work is a green dot with a STATIC ring; amber says it needs you; nothing
// moves all the time.
describe('StateDot draws live work as a green dot with a static ring', () => {
  const draw = (state: RunDTO['state']) => {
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
    return {
      wrapper: screen.getByRole('img'),
      dot: container.querySelector('[data-slot="status-dot"]') as HTMLElement,
      container,
    }
  }

  it('a working session has a ring around its green dot, drawn with a box shadow', () => {
    const { wrapper, dot } = draw('running')
    expect(wrapper).toHaveAttribute('data-ring', 'static')
    expect(dot).toHaveClass('bg-ok')
    expect(dot.className).toMatch(
      /shadow-\[0_0_0_3px_color-mix\(in_srgb,var\(--ok\)/,
    )
  })

  it.each(['waiting_approval', 'failed', 'stopped'] as const)(
    '%s has no ring: amber, red and grey are plain dots',
    (state) => {
      const { wrapper, dot } = draw(state)
      expect(wrapper).not.toHaveAttribute('data-ring')
      expect(dot.className).not.toMatch(/shadow-/)
    },
  )

  it.each(['running', 'waiting_approval', 'failed', 'stopped'] as const)(
    '%s never animates: no animate, transition or pulse class anywhere in the dot',
    (state) => {
      const { container } = draw(state)
      const all = [container, ...container.querySelectorAll('*')]
      for (const el of all) {
        expect(String(el.getAttribute('class') ?? '')).not.toMatch(
          /animate-|transition|pulse|ping|spin/,
        )
      }
    },
  )
})
