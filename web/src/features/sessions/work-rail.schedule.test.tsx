// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.
//
// A session a recurring schedule started for its owner says so on its row: the person reads
// which of their sessions they started and which a schedule started for them.
import { render, screen, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RunDTO } from '@/lib/api/sessions/types'
import { usePreferencesStore } from '@/stores/preferences'
import { mergeSessions } from './provenance'
import { WorkRail } from './work-rail'
import './i18n'
import '@/features/agentops/i18n'

vi.mock('./list-undo', () => ({ undoLatest: vi.fn() }))

function launched(ref: string, over: Partial<RunDTO> = {}): RunDTO {
  return {
    process_state: 'running',
    peers: [],
    reads_conversation: false,
    reads_agent_transcripts: false,
    run_ref: ref,
    name: ref === 'run-s' ? 'Nightly review 3' : 'My session',
    transport: 'stream-json',
    permission_mode: 'default',
    isolation: 'native',
    state: 'running',
    last_event_seq: 0,
    pep_provisioned: true,
    record_io: false,
    critical: false,
    last_activity_at: '2026-12-20T09:01:00Z',
    ...over,
  }
}

beforeEach(() => usePreferencesStore.setState({ finishedShown: true }))

describe('WorkRail — a session a schedule started', () => {
  it('names the schedule on its row, and only on its row', () => {
    const sessions = mergeSessions(
      [],
      [
        launched('run-s', {
          started_by_schedule: {
            schedule_id: 'sched-1',
            name: 'Nightly review',
          },
        }),
        launched('run-p'),
      ],
    )
    render(
      <WorkRail
        sessions={sessions}
        selected={null}
        onOpen={vi.fn()}
        pinned={new Set()}
        onTogglePin={vi.fn()}
      />,
    )
    const scheduled = screen
      .getByText('Nightly review 3')
      .closest('[role="option"]')
    const own = screen.getByText('My session').closest('[role="option"]')
    expect(scheduled).not.toBeNull()
    expect(own).not.toBeNull()
    expect(
      within(scheduled as HTMLElement).getByTestId('rail-row-schedule'),
    ).toHaveTextContent('Started by schedule Nightly review')
    expect(
      within(own as HTMLElement).queryByTestId('rail-row-schedule'),
    ).toBeNull()
  })
})
