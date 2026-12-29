// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { DelegatedChildCard } from './delegated-inline'

const child = (over: Partial<RunDTO>): RunDTO => ({
  process_state: 'running',
  peers: [],
  reads_conversation: false,
  reads_agent_transcripts: false,
  run_ref: 'run_child',
  name: 'Audit SQL queries',
  provider_driver: 'codex',
  transport: 'stream-json',
  permission_mode: 'default',
  isolation: 'native',
  state: 'running',
  last_event_seq: 0,
  pep_provisioned: true,
  record_io: false,
  critical: false,
  ...over,
})

describe('DelegatedChildCard', () => {
  // The card said «Working» for every child whose process was up, also for one that had asked a
  // person and was waiting: its word now follows the state its shape draws.
  it.each<[string, Partial<RunDTO>, string, RegExp]>([
    ['working', { state: 'running' }, 'ring', /Working$/],
    ['not started yet', { state: 'pending' }, 'ring', /Pending$/],
    [
      'waiting for a person',
      { state: 'running', pending_approval_ref: 'apr_1' },
      'hand',
      /Needs you$/,
    ],
    [
      'cut by a limit',
      { state: 'stopped', last_turn: { state: 'cut' } as RunDTO['last_turn'] },
      'circled-pause',
      /Paused$/,
    ],
    ['asleep', { state: 'stopped', hibernated: true }, 'moon', /Asleep$/],
    ['finished', { state: 'stopped' }, 'check', /Finished$/],
    ['failed', { state: 'failed' }, 'cross', /Failed$/],
  ])('says a child is %s by one shape and its word', (_, over, shape, word) => {
    render(<DelegatedChildCard child={child(over)} />)
    const card = screen.getByRole('link', { name: word })
    const shapes = card.querySelectorAll('[data-shape]')
    expect(shapes).toHaveLength(1)
    expect(shapes[0]).toHaveAttribute('data-shape', shape)
    // The tool's mark is whole, in its tile.
    expect(within(card).getByTestId('tool-mark')).toHaveClass('bg-tile')
  })
})
