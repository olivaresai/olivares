// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { RunStateBadge } from './run-state-badge'
import { runStateWord } from './run-state-word'
import type { RunEventDTO } from '@/lib/api/sessions/types'
import './i18n'

// A status is a mark and a word: a dot that keeps the color the word names, and the ring of live
// work for a run that works. Nothing pulses.
describe('RunStateBadge', () => {
  it('says a pending run with a plain amber dot', () => {
    const { container } = render(<RunStateBadge run={{ state: 'pending' }} />)
    expect(screen.getByText(/pending/i)).toBeInTheDocument()
    const dot = container.querySelector('[aria-hidden]')!
    expect(dot).toHaveClass('size-1.5', 'rounded-full', 'bg-warning')
    expect(container.querySelector('[data-shape="ring"]')).toBeNull()
  })

  it('says a running run with the still ring of live work', () => {
    const { container } = render(<RunStateBadge run={{ state: 'running' }} />)
    expect(screen.getByText(/working/i)).toBeInTheDocument()
    const ring = container.querySelector('[data-shape="ring"]')!
    expect(ring).toHaveAttribute('aria-hidden', 'true')
    expect(ring).toHaveClass('text-ok')
    expect(ring.getAttribute('class')).not.toMatch(/animate|pulse|spin/)
  })

  // the regression: Recent work called every finished run "Stopped", which reads as cancelled.
  // The engine writes the same row for a tool that ended on its own and for a person's
  // Stop the tool obeyed cleanly (r08b-rows.fixture.ts): the run's ledger tells them apart.
  const ended = { state: 'stopped', exit_code: 0, reason: 'exit 0' } as const
  const ev = (seq: number, event: string, to_state?: string): RunEventDTO => ({
    seq,
    event,
    at: '',
    payload_hash: '',
    audit_seq: seq,
    ...(to_state ? { to_state } : {}),
  })

  it('says Done when the ledger shows no stop was asked since the run last started', () => {
    const { container } = render(
      <RunStateBadge
        run={ended}
        ledger={[ev(1, 'launched', 'running'), ev(2, 'stopped', 'stopped')]}
      />,
    )
    expect(container).toHaveTextContent('Done')
    expect(container.querySelector('[aria-hidden]')).toHaveClass('bg-success')
  })

  it('says Stopped when someone asked for the stop, even when the tool exited 0', () => {
    expect(
      render(
        <RunStateBadge
          run={ended}
          ledger={[
            ev(1, 'launched', 'running'),
            ev(2, 'stopping'),
            ev(3, 'stopped', 'stopped'),
          ]}
        />,
      ).container,
    ).toHaveTextContent('Stopped')
  })

  it('reads a stop asked before a resume as history, not as this ending', () => {
    expect(
      runStateWord(ended, [
        ev(1, 'launched', 'running'),
        ev(2, 'stopping'),
        ev(3, 'stopped', 'stopped'),
        ev(4, 'resumed', 'running'),
        ev(5, 'stopped', 'stopped'),
      ]),
    ).toBe('done')
  })

  it('says Ended, true of both, while the ledger is not read', () => {
    expect(render(<RunStateBadge run={ended} />).container).toHaveTextContent(
      'Ended',
    )
  })

  it('says Stopped from the row alone for a stop that recorded why', () => {
    for (const reason of ['idle_policy', 'stopped to hand it off', 'exit 143'])
      expect(runStateWord({ ...ended, reason })).toBe('stopped')
    expect(runStateWord({ ...ended, exit_code: 143, reason: 'exit 143' })).toBe(
      'stopped',
    )
    expect(
      runStateWord({ state: 'failed', exit_code: 1, reason: 'exit 1' }),
    ).toBe('failed')
  })

  // The engine lets the process of a run at rest go to free memory and still calls it stopped.
  it('says Asleep, with the moon, for a run the next message wakes', () => {
    const asleep = { ...ended, reason: 'idle_policy', hibernated: true }
    expect(runStateWord(asleep)).toBe('asleep')
    const { container } = render(<RunStateBadge run={asleep} />)
    expect(container).toHaveTextContent(/^Asleep$/)
    expect(container.querySelector('[data-shape="moon"]')).toHaveAttribute(
      'aria-hidden',
      'true',
    )
    // What it waits for comes first, and a run that works does not sleep.
    expect(runStateWord({ ...asleep, resume_approval_ref: 'apr_1' })).toBe(
      'waiting_approval',
    )
    const resume_at = '2026-12-26T12:00:00Z'
    expect(runStateWord({ ...asleep, resume_at })).toBe('paused')
    expect(runStateWord({ state: 'running', hibernated: true })).toBe('running')
  })

  // A start that waits for its turn reads Queued; its place among its person's own waiting
  // starts and why are in its title, and as text a screen reader reads and a keyboard reaches.
  it('says a queued start is queued, with its own place, to pointer, keyboard and screen reader', () => {
    const run = {
      state: 'pending',
      start_queue: {
        position: 3,
        waiting_for: 'tool_home',
        since: '2026-12-11T00:00:00Z',
      },
    } as const
    expect(runStateWord(run)).toBe('queued')
    render(<RunStateBadge run={run} />)
    const sentence =
      /number 3 among the waiting sessions of the same person: another of them is starting in the same tool home/
    const said = screen.getByText(sentence)
    const badge = said.parentElement as HTMLElement
    expect(badge).toHaveTextContent(/queued/i)
    expect(badge).toHaveAttribute('title', expect.stringMatching(sentence))
    // Reachable by keyboard: the badge takes focus, and the sentence shows while it has it.
    expect(badge).toHaveAttribute('tabindex', '0')
    expect(said).toHaveClass('sr-only', 'group-focus-visible:not-sr-only')
  })

  it('says the server is busy without counting anyone else', () => {
    render(
      <RunStateBadge
        run={{
          state: 'pending',
          start_queue: {
            position: 1,
            waiting_for: 'server',
            since: '2026-12-11T00:00:00Z',
          },
        }}
      />,
    )
    expect(
      screen.getByText(
        /number 1 among the waiting sessions of the same person: the server is busy starting sessions/,
      ),
    ).toBeInTheDocument()
  })

  it('takes no focus when the session is not queued', () => {
    const { container } = render(<RunStateBadge run={{ state: 'running' }} />)
    expect(container.querySelector('[tabindex]')).toBeNull()
  })
})
